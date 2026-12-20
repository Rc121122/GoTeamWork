package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/auth"
	"github.com/Rc121122/GoTeamWork/internal/discovery"
	"github.com/Rc121122/GoTeamWork/internal/httpapi"
	"github.com/Rc121122/GoTeamWork/internal/model"
	"github.com/Rc121122/GoTeamWork/internal/realtime"
	"github.com/Rc121122/GoTeamWork/internal/remote"
	"github.com/Rc121122/GoTeamWork/internal/secure"
	"github.com/Rc121122/GoTeamWork/internal/server"
)

// hostNode is a running GoTeamWork host inside this app.
type hostNode struct {
	name     string
	port     int
	svc      *server.Service
	hub      *realtime.Hub
	srv      *http.Server
	id       *secure.Identity
	gate     *secure.Gate
	adv      *discovery.Advertiser
	remote   *remote.Host // nil unless sharing over the internet
	remoteMu sync.Mutex
	storage  string
	cancel   context.CancelFunc
}

// HostInfo is what the host screen shows.
type HostInfo struct {
	Name         string   `json:"name"`
	Port         int      `json:"port"`
	Addresses    []string `json:"addresses"`   // "ip:port" for manual entry
	JoinCode     string   `json:"joinCode"`    // what joining users type
	Fingerprint  string   `json:"fingerprint"` // short form, for comparing
	Discoverable bool     `json:"discoverable"`

	// Internet is true while the host also accepts guests over the
	// internet; InternetInvite is what such a guest pastes to join. It
	// holds the tunnel address and the join code, so it is a secret.
	Internet       bool   `json:"internet"`
	InternetInvite string `json:"internetInvite,omitempty"`
	// InternetAvailable is false in LAN-only builds (-tags nointernet).
	InternetAvailable bool `json:"internetAvailable"`
}

// HostOverview is the host dashboard: who is connected and which rooms exist.
type HostOverview struct {
	Info  HostInfo     `json:"info"`
	Users []model.User `json:"users"`
	Rooms []model.Room `json:"rooms"`
}

// hostPublisher sends events to clients and tells the local dashboard that
// something changed.
type hostPublisher struct {
	hub  *realtime.Hub
	ping func()
}

func (p hostPublisher) Publish(to []string, ev model.Event) { p.hub.Publish(to, ev); p.ping() }
func (p hostPublisher) Broadcast(ev model.Event)            { p.hub.Broadcast(ev); p.ping() }

// StartHost turns this app into a host that others on the network can join.
// name is how the host appears in other people's host lists.
func (a *App) StartHost(name string) (HostInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.host != nil {
		return a.host.info(), nil
	}
	name = model.CleanRoomName(name)
	if name == "" {
		if hn, err := os.Hostname(); err == nil {
			name = model.CleanRoomName(hn)
		}
	}
	if name == "" {
		name = "GoTeamWork host"
	}

	id, err := secure.LoadOrCreateIdentity(a.opts.ConfigDir)
	if err != nil {
		return HostInfo{}, fmt.Errorf("could not create the host's security key: %w", err)
	}
	gate, err := secure.LoadOrCreateGate(a.opts.ConfigDir, id.Fingerprint)
	if err != nil {
		return HostInfo{}, err
	}
	tokens, err := auth.NewRandom()
	if err != nil {
		return HostInfo{}, err
	}
	ln, port, err := listen(a.opts.Port)
	if err != nil {
		return HostInfo{}, err
	}

	storage := filepath.Join(a.opts.DataDir, "host-storage")
	_ = os.RemoveAll(storage) // shares do not survive a restart
	hub := realtime.NewHub()
	hub.Log = a.opts.Log
	pub := hostPublisher{hub: hub, ping: func() { a.emit(EventHostChange, nil) }}
	svc := server.New(pub)
	hub.OnConnect = func(uid string) { svc.SetOnline(uid, true) }
	hub.OnDisconnect = func(uid string) { svc.SetOnline(uid, false) }

	info := model.ServerInfo{App: model.AppName, Name: name, Version: a.opts.Version, Protocol: model.ProtocolVersion}
	handler := httpapi.New(httpapi.Config{
		Service: svc, Tokens: tokens, Hub: hub, Info: info,
		StorageDir: storage, Admit: gate.Admit, Log: a.opts.Log,
	})
	srv := &http.Server{
		Handler:           handler,
		TLSConfig:         secure.ServerConfig(id),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          nil,
	}
	ctx, cancel := context.WithCancel(a.ctx)
	h := &hostNode{name: name, port: port, svc: svc, hub: hub, srv: srv, id: id, gate: gate, storage: storage, cancel: cancel}

	go func() {
		if err := srv.Serve(tls.NewListener(ln, srv.TLSConfig)); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.opts.Log.Error("host: server stopped", "err", err)
		}
	}()
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				svc.Cleanup()
			}
		}
	}()

	// The full fingerprint is public (every client sees the certificate);
	// announcing it lets clients recognise hosts they already trust.
	adv, err := discovery.Advertise(name, port, []string{
		"v=" + strconv.Itoa(model.ProtocolVersion), "name=" + name, "fp=" + id.Fingerprint.Hex(),
	})
	if err != nil {
		a.opts.Log.Warn("host: mDNS announcement failed; clients must type the address", "err", err)
	} else {
		h.adv = adv
	}

	a.host = h
	return h.info(), nil
}

// listen tries the preferred port and falls back to any free one.
func listen(preferred int) (net.Listener, int, error) {
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(preferred))
	if err != nil {
		ln, err = net.Listen("tcp", ":0")
		if err != nil {
			return nil, 0, fmt.Errorf("could not open a network port: %w", err)
		}
	}
	return ln, ln.Addr().(*net.TCPAddr).Port, nil
}

func (h *hostNode) info() HostInfo {
	info := HostInfo{
		Name:         h.name,
		Port:         h.port,
		Addresses:    lanAddresses(h.port),
		JoinCode:     h.gate.Code().String(),
		Fingerprint:  h.id.Fingerprint.Short(),
		Discoverable: h.adv != nil,

		InternetAvailable: remote.Available,
	}
	if rh := h.remoteHost(); rh != nil {
		info.Internet = true
		info.InternetInvite = rh.Address() + inviteSep + info.JoinCode
	}
	return info
}

func (h *hostNode) close() {
	h.cancel()
	_ = h.setRemote(nil, false)
	h.adv.Close()
	h.hub.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = h.srv.Shutdown(ctx)
	_ = os.RemoveAll(h.storage)
}

// lanAddresses lists this machine's private IPv4 addresses with port.
func lanAddresses(port int) []string {
	var out []string
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, ad := range addrs {
			ipn, ok := ad.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil || !ipn.IP.IsPrivate() {
				continue
			}
			out = append(out, net.JoinHostPort(ipn.IP.String(), strconv.Itoa(port)))
		}
	}
	return out
}

func (a *App) hostNode() (*hostNode, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.host == nil {
		return nil, errors.New("this app is not hosting")
	}
	return a.host, nil
}

// HostOverview returns the host dashboard data.
func (a *App) HostOverview() (HostOverview, error) {
	h, err := a.hostNode()
	if err != nil {
		return HostOverview{}, err
	}
	return HostOverview{Info: h.info(), Users: h.svc.Users(), Rooms: h.svc.Rooms()}, nil
}

// NewJoinCode replaces the join code. People already connected stay
// connected; new people need the new code.
func (a *App) NewJoinCode() (HostInfo, error) {
	h, err := a.hostNode()
	if err != nil {
		return HostInfo{}, err
	}
	if err := h.gate.Rotate(); err != nil {
		return HostInfo{}, err
	}
	return h.info(), nil
}

// SetInternetSharing lets guests join over the internet (on) or only on
// the local network (off). Turning it on needs the internet for a moment
// to reach the relay; the invite it returns stays the same across restarts.
func (a *App) SetInternetSharing(on bool) (HostInfo, error) {
	h, err := a.hostNode()
	if err != nil {
		return HostInfo{}, err
	}
	err = h.setRemote(a, on)
	return h.info(), err
}

func (h *hostNode) setRemote(a *App, on bool) error {
	h.remoteMu.Lock()
	defer h.remoteMu.Unlock()
	switch {
	case on && h.remote == nil:
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		rh, err := remote.StartHost(ctx, remote.Config{
			Dir:    a.opts.ConfigDir,
			Region: a.opts.RemoteRegion,
			Logf:   func(f string, args ...any) { a.opts.Log.Debug(fmt.Sprintf("tailcat: "+f, args...)) },
		})
		if err != nil {
			return err
		}
		go func() {
			if err := h.srv.Serve(tls.NewListener(rh.Listener(), h.srv.TLSConfig)); err != nil && !errors.Is(err, http.ErrServerClosed) {
				a.opts.Log.Debug("host: internet listener stopped", "err", err)
			}
		}()
		h.remote = rh
	case !on && h.remote != nil:
		h.remote.Close()
		h.remote = nil
	}
	return nil
}

func (h *hostNode) remoteHost() *remote.Host {
	h.remoteMu.Lock()
	defer h.remoteMu.Unlock()
	return h.remote
}

// NewInternetInvite replaces the internet address, so old invites stop
// working. Guests connected over the internet are dropped and need the new
// invite; guests on the local network are not affected.
func (a *App) NewInternetInvite() (HostInfo, error) {
	h, err := a.hostNode()
	if err != nil {
		return HostInfo{}, err
	}
	wasOn := h.remoteHost() != nil
	if err := h.setRemote(a, false); err != nil {
		return h.info(), err
	}
	if err := remote.ResetKeys(a.opts.ConfigDir); err != nil {
		return h.info(), err
	}
	if wasOn {
		err = h.setRemote(a, true)
	}
	return h.info(), err
}

// StopHost shuts the hosted server down and disconnects everyone.
func (a *App) StopHost() {
	a.mu.Lock()
	h := a.host
	a.host = nil
	sess := a.sess
	if sess != nil && h != nil && sess.local {
		a.sess = nil
	} else {
		sess = nil
	}
	a.mu.Unlock()
	if sess != nil {
		sess.close()
	}
	if h != nil {
		h.close()
	}
}

// JoinOwnHost connects this app to the host it runs, as user name, so the
// host can chat and share like everyone else.
func (a *App) JoinOwnHost(name string) (SessionInfo, error) {
	h, err := a.hostNode()
	if err != nil {
		return SessionInfo{}, err
	}
	return a.connect(connectParams{
		address: net.JoinHostPort("127.0.0.1", strconv.Itoa(h.port)),
		pin:     secure.ExactPin(h.id.Fingerprint),
		secret:  h.gate.Code().String(),
		name:    name,
		local:   true,
	})
}
