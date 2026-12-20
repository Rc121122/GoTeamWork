package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/client"
	"github.com/Rc121122/GoTeamWork/internal/discovery"
	"github.com/Rc121122/GoTeamWork/internal/model"
	"github.com/Rc121122/GoTeamWork/internal/remote"
	"github.com/Rc121122/GoTeamWork/internal/secure"
)

// session is a live connection to a host.
type session struct {
	c       *client.Client
	user    model.User
	server  model.ServerInfo
	address string
	fp      secure.Fingerprint
	local   bool
	tunnel  *remote.Dialer // set when connected over the internet
	cancel  context.CancelFunc
	done    chan struct{}
}

// where names the host in error messages.
func (s *session) where() string {
	if s.tunnel != nil {
		return "the host over the internet"
	}
	return "the host at " + s.address
}

func (s *session) close() {
	s.cancel()
	<-s.done
	if s.tunnel != nil {
		s.tunnel.Close()
	}
}

// SessionInfo describes the current connection.
type SessionInfo struct {
	User        model.User `json:"user"`
	ServerName  string     `json:"serverName"`
	Address     string     `json:"address"`
	Fingerprint string     `json:"fingerprint"`
	IsHost      bool       `json:"isHost"`
	Internet    bool       `json:"internet"` // connected through the internet tunnel
}

// ConnectionState is sent as gtw:connection.
type ConnectionState struct {
	State   string `json:"state"` // "online", "reconnecting", "offline"
	Message string `json:"message,omitempty"`
}

// ConnectRequest is what the join screen sends.
type ConnectRequest struct {
	Address     string `json:"address"`     // "192.168.1.5", "192.168.1.5:47821" or an internet invite
	JoinCode    string `json:"joinCode"`    // required for a host not trusted yet
	Fingerprint string `json:"fingerprint"` // from discovery, to find a trusted host
	Name        string `json:"name"`
}

type connectParams struct {
	address string // "host:port", or a tailcat address when remote
	pin     secure.Pin
	secret  string
	name    string
	local   bool
	remote  bool
}

// inviteSep joins the tailcat address and the join code in an internet
// invite: "tc...#ABCD-EFGH-JKMN-PQRS". The address is URL-safe base64, so
// it never contains '#'.
const inviteSep = "#"

// splitInvite separates an internet invite into its address and join code.
// Anything else comes back unchanged with an empty code.
func splitInvite(s string) (addr, code string) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, inviteSep); i > 0 && strings.HasPrefix(s, remote.Prefix) {
		return s[:i], strings.TrimSpace(s[i+1:])
	}
	return s, ""
}

// Connect joins a host. The first time, the join code proves the host is the
// real one (and lets us in); afterwards the host's full key is remembered and
// checked on every connection.
func (a *App) Connect(req ConnectRequest) (SessionInfo, error) {
	rawAddr, inviteCode := splitInvite(req.Address)
	if strings.TrimSpace(req.JoinCode) == "" {
		req.JoinCode = inviteCode
	}
	var addr string
	isRemote := remote.IsAddress(rawAddr)
	if isRemote {
		addr = rawAddr
	} else {
		var err error
		if addr, err = normalizeAddress(rawAddr); err != nil {
			return SessionInfo{}, err
		}
	}
	p := connectParams{address: addr, name: req.Name, secret: strings.TrimSpace(req.JoinCode), remote: isRemote}
	switch {
	case p.secret != "":
		code, err := secure.ParseJoinCode(p.secret)
		if err != nil {
			return SessionInfo{}, err
		}
		p.pin = code.Pin()
	default:
		// No code typed: only possible for a host we joined before. We use
		// the full remembered key and the code saved with it.
		var kh knownHost
		var ok bool
		if fp, err := secure.ParseFingerprint(req.Fingerprint); err == nil {
			kh, ok = a.known.lookup(func(h knownHost) bool { return h.Fingerprint == fp.Hex() })
		} else {
			kh, ok = a.known.lookup(func(h knownHost) bool { return h.Address == addr })
		}
		if !ok && !p.remote {
			// The host may have moved to another port or address. Ask it for
			// its key; we only trust it if that key is one we already know,
			// and the connection below pins the whole key again.
			ctx, cancel := context.WithTimeout(a.baseCtx(), 4*time.Second)
			h, found := a.probeHost(ctx, addr)
			cancel()
			if found {
				kh, ok = a.known.lookup(func(k knownHost) bool { return k.Fingerprint == h.Fingerprint })
			}
		}
		if !ok {
			return SessionInfo{}, errors.New("enter the join code shown on the host")
		}
		fp, err := secure.ParseFingerprint(kh.Fingerprint)
		if err != nil {
			return SessionInfo{}, errors.New("enter the join code shown on the host")
		}
		p.pin, p.secret = secure.ExactPin(fp), kh.Code
	}
	return a.connect(p)
}

func (a *App) connect(p connectParams) (SessionInfo, error) {
	var (
		seenMu sync.Mutex
		seen   secure.Fingerprint
	)
	tlsCfg := secure.ClientConfig(p.pin, func(fp secure.Fingerprint) {
		seenMu.Lock()
		seen = fp
		seenMu.Unlock()
	})
	tr := &http.Transport{
		TLSClientConfig:     tlsCfg,
		ForceAttemptHTTP2:   true,
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
		IdleConnTimeout:     90 * time.Second,
	}
	base := "https://" + p.address
	where := "the host at " + p.address
	var tunnel *remote.Dialer
	if p.remote {
		var err error
		tunnel, err = remote.NewDialer(p.address, func(f string, args ...any) { a.opts.Log.Debug(fmt.Sprintf("tailcat: "+f, args...)) })
		if err != nil {
			return SessionInfo{}, err
		}
		// The first contact goes through the relay, which can take a few
		// seconds before a direct path is found.
		tr.DialContext, tr.TLSHandshakeTimeout = tunnel.DialContext, 20*time.Second
		base, where = "https://goteamwork.internet", "the host over the internet"
	}
	ok := false
	defer func() {
		if !ok && tunnel != nil {
			tunnel.Close()
		}
	}()
	hc := &http.Client{Transport: tr}
	c := client.New(base, hc)

	ctx, cancel := a.callCtx()
	defer cancel()
	info, err := c.Info(ctx)
	if err != nil {
		return SessionInfo{}, friendly(err, where)
	}
	if info.App != model.AppName {
		return SessionInfo{}, errors.New("that address is not a GoTeamWork host")
	}
	if info.Protocol != model.ProtocolVersion {
		return SessionInfo{}, fmt.Errorf("the host runs a different version of GoTeamWork (%s); update both apps", info.Version)
	}
	s, err := c.Register(ctx, p.name, p.secret)
	if err != nil {
		return SessionInfo{}, friendly(err, where)
	}
	seenMu.Lock()
	fp := seen
	seenMu.Unlock()
	if !p.local {
		a.known.remember(fp, info.Name, p.address, p.secret)
	}

	a.mu.Lock()
	old := a.sess
	sctx, scancel := context.WithCancel(a.ctx)
	sess := &session{c: c, user: s.User, server: info, address: p.address, fp: fp, local: p.local, tunnel: tunnel, cancel: scancel, done: make(chan struct{})}
	ok = true
	a.sess = sess
	a.mu.Unlock()
	if old != nil {
		old.close()
	}
	go a.runEvents(sctx, sess)

	return a.sessionInfo(sess), nil
}

func (a *App) sessionInfo(s *session) SessionInfo {
	return SessionInfo{User: s.user, ServerName: s.server.Name, Address: s.address, Fingerprint: s.fp.Short(), IsHost: s.local, Internet: s.tunnel != nil}
}

// Session returns the current connection, or an error when not connected.
func (a *App) Session() (SessionInfo, error) {
	s, err := a.session()
	if err != nil {
		return SessionInfo{}, err
	}
	return a.sessionInfo(s), nil
}

// Disconnect leaves the host. The host keeps the user listed as offline.
func (a *App) Disconnect() {
	a.mu.Lock()
	s := a.sess
	a.sess = nil
	a.mu.Unlock()
	if s != nil {
		s.close()
		a.emit(EventConnection, ConnectionState{State: "offline"})
	}
}

// runEvents keeps the event stream open, reconnecting with backoff, and
// forwards every event to the frontend.
func (a *App) runEvents(ctx context.Context, s *session) {
	defer close(s.done)
	backoff := time.Second
	for {
		connected := false
		err := s.c.Events(ctx, func(ev client.RawEvent) {
			if !connected {
				connected = true
				backoff = time.Second
				a.emit(EventConnection, ConnectionState{State: "online"})
			}
			a.emit(EventHost, ev)
		})
		if ctx.Err() != nil {
			return
		}
		switch {
		case client.IsStatus(err, http.StatusUnauthorized):
			a.dropSession(s, "The host restarted or forgot you. Join again.")
			return
		case secure.IsPinMismatch(err):
			a.dropSession(s, "Security check failed: the host's key changed. Ask the host for a new join code.")
			return
		}
		a.emit(EventConnection, ConnectionState{State: "reconnecting", Message: "Connection lost. Reconnecting…"})
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 15*time.Second)
	}
}

func (a *App) dropSession(s *session, msg string) {
	a.mu.Lock()
	if a.sess == s {
		a.sess = nil
	}
	a.mu.Unlock()
	a.emit(EventConnection, ConnectionState{State: "offline", Message: msg})
}

// friendly turns transport errors into messages for users.
// friendly turns network errors into a sentence; where names the host,
// as in "the host at 192.168.1.5:47821".
func friendly(err error, where string) error {
	var ae *client.APIError
	switch {
	case errors.As(err, &ae):
		return ae
	case secure.IsPinMismatch(err):
		return errors.New("security check failed: this is not the host the join code belongs to")
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s did not answer", where)
	default:
		var nerr net.Error
		var operr *net.OpError
		if errors.As(err, &operr) || errors.As(err, &nerr) {
			return fmt.Errorf("could not reach %s", where)
		}
		return err
	}
}

// normalizeAddress accepts "ip", "ip:port", "host:port" or a URL.
func normalizeAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	s = strings.TrimSuffix(s, "/")
	if s == "" {
		return "", errors.New("enter the host's address")
	}
	if _, _, err := net.SplitHostPort(s); err != nil {
		if strings.Count(s, ":") > 1 && !strings.HasPrefix(s, "[") {
			s = "[" + s + "]" // bare IPv6
		}
		s = net.JoinHostPort(strings.Trim(s, "[]"), strconv.Itoa(DefaultPort))
	}
	host, port, err := net.SplitHostPort(s)
	if err != nil || host == "" {
		return "", errors.New("that address does not look right")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", errors.New("the port must be a number from 1 to 65535")
	}
	return s, nil
}

// --- discovery -------------------------------------------------------------

// FoundHost is a host in the join screen's list.
type FoundHost struct {
	discovery.Host
	Trusted bool `json:"trusted"` // we have connected before; no code needed
}

// DiscoverHosts lists hosts on the network: mDNS first, and a subnet scan if
// mDNS finds nothing (some Wi-Fi networks block multicast).
func (a *App) DiscoverHosts() ([]FoundHost, error) {
	ctx, cancel := a.callCtx()
	defer cancel()
	hosts, err := discovery.Browse(ctx, 2*time.Second)
	if err != nil || len(hosts) == 0 {
		hosts = discovery.Probe(ctx, DefaultPort, 600*time.Millisecond, a.probeHost)
	}
	out := make([]FoundHost, 0, len(hosts))
	for _, h := range hosts {
		fh := FoundHost{Host: h}
		if fp, err := secure.ParseFingerprint(h.Fingerprint); err == nil {
			fh.Trusted = a.known.trusted(fp)
			fh.Fingerprint = fp.Short()
			fh.Host.Fingerprint = fp.Hex()
		}
		out = append(out, fh)
	}
	return out, nil
}

// probeHost asks one address for /api/info. The certificate is not checked
// here: the result is only a list entry, and connecting still requires the
// join code or a remembered key.
func (a *App) probeHost(ctx context.Context, addr string) (discovery.Host, bool) {
	var fp secure.Fingerprint
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: secure.ClientConfig(anyPin{}, func(f secure.Fingerprint) { fp = f })}}
	defer hc.CloseIdleConnections()
	info, err := client.New("https://"+addr, hc).Info(ctx)
	if err != nil || info.App != model.AppName {
		return discovery.Host{}, false
	}
	return discovery.Host{Name: info.Name, Address: addr, Addresses: []string{addr}, Fingerprint: fp.Hex()}, true
}

type anyPin struct{}

func (anyPin) Check(secure.Fingerprint) error { return nil }

// --- known hosts -----------------------------------------------------------

// knownHosts remembers the keys of hosts we joined with a valid code, like
// SSH's known_hosts, so later connections need no code and are checked
// against the full key.
type knownHosts struct {
	path  string
	mu    sync.Mutex
	Hosts []knownHost `json:"hosts"`
}

type knownHost struct {
	Fingerprint string    `json:"fingerprint"`
	Name        string    `json:"name"`
	Address     string    `json:"address"`
	Code        string    `json:"code"` // join code, so rejoining needs no typing
	LastSeen    time.Time `json:"lastSeen"`
}

func loadKnownHosts(path string) *knownHosts {
	k := &knownHosts{path: path}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, k)
	}
	return k
}

func (k *knownHosts) remember(fp secure.Fingerprint, name, addr, code string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	h := knownHost{Fingerprint: fp.Hex(), Name: name, Address: addr, Code: code, LastSeen: time.Now()}
	for i := range k.Hosts {
		if k.Hosts[i].Fingerprint == h.Fingerprint {
			k.Hosts[i] = h
			k.saveLocked()
			return
		}
	}
	k.Hosts = append(k.Hosts, h)
	k.saveLocked()
}

func (k *knownHosts) lookup(match func(knownHost) bool) (knownHost, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, h := range k.Hosts {
		if match(h) {
			return h, true
		}
	}
	return knownHost{}, false
}

func (k *knownHosts) trusted(fp secure.Fingerprint) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, h := range k.Hosts {
		if h.Fingerprint == fp.Hex() {
			return true
		}
	}
	return false
}

func (k *knownHosts) saveLocked() {
	b, err := json.MarshalIndent(k, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(k.path), 0o700)
	_ = os.WriteFile(k.path, b, 0o600)
}

// ForgetHosts removes every remembered host key.
func (a *App) ForgetHosts() {
	a.known.mu.Lock()
	a.known.Hosts = nil
	a.known.saveLocked()
	a.known.mu.Unlock()
}
