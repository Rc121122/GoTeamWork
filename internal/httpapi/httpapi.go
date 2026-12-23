// Package httpapi exposes the host's server.Service over HTTP and WebSocket.
//
// Only the Go client in the GoTeamWork app talks to this API; the web
// frontend never does. That is why there is no CORS: a web page in a browser
// on the same network has no business calling it.
//
// Every route except /api/info and /api/session needs a bearer token, and the
// handlers take the acting user from the token, never from the request body,
// so a client cannot act as someone else.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/auth"
	"github.com/Rc121122/GoTeamWork/internal/model"
	"github.com/Rc121122/GoTeamWork/internal/realtime"
	"github.com/Rc121122/GoTeamWork/internal/server"
)

// Header names used by the content endpoints.
const (
	HeaderEncoding = "Gtw-Encoding" // "frames" or empty
	HeaderRawSize  = "Gtw-Raw-Size" // total size of the shared files, for progress
	HeaderLive     = "Gtw-Live"     // "1" when the download follows an upload in progress
)

// DefaultLiveStartWait is how long a download waits for an upload that has
// been posted but not started yet.
const DefaultLiveStartWait = 10 * time.Second

// Limits on request sizes.
const (
	maxJSONBody      = 1 << 20                       // ordinary requests
	maxEntryBody     = 2*model.MaxImageBytes + 1<<20 // images travel base64-encoded in JSON
	DefaultMaxUpload = 100 << 30                     // 100 GiB per share
)

// Config wires the handler to the host's components.
type Config struct {
	Service    *server.Service
	Tokens     *auth.Tokens
	Hub        *realtime.Hub
	Info       model.ServerInfo
	StorageDir string // where uploaded file content is kept
	MaxUpload  int64  // 0 means DefaultMaxUpload

	// LiveStartWait is how long a download of a share that has not started
	// uploading waits for it; 0 means DefaultLiveStartWait.
	LiveStartWait time.Duration

	// Admit checks the join secret a new user presents. nil admits anyone
	// who can reach the host.
	Admit func(secret string) error

	Log *slog.Logger
}

type api struct {
	Config
	live *liveRegistry
}

// New returns the API handler.
func New(cfg Config) http.Handler {
	if cfg.MaxUpload <= 0 {
		cfg.MaxUpload = DefaultMaxUpload
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.LiveStartWait <= 0 {
		cfg.LiveStartWait = DefaultLiveStartWait
	}
	a := &api{Config: cfg, live: newLiveRegistry()}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/info", a.info)
	mux.HandleFunc("POST /api/session", a.createSession)

	mux.HandleFunc("GET /api/me", a.authed(a.me))
	mux.HandleFunc("GET /api/users", a.authed(a.users))
	mux.HandleFunc("GET /api/rooms", a.authed(a.rooms))
	mux.HandleFunc("POST /api/rooms", a.authed(a.createRoom))
	mux.HandleFunc("POST /api/rooms/{room}/join", a.authed(a.joinRoom))
	mux.HandleFunc("POST /api/rooms/{room}/requests", a.authed(a.requestJoin))
	mux.HandleFunc("POST /api/rooms/{room}/requests/{user}/approve", a.authed(a.approveJoin))
	mux.HandleFunc("POST /api/rooms/{room}/requests/{user}/reject", a.authed(a.rejectJoin))
	mux.HandleFunc("POST /api/leave", a.authed(a.leave))
	mux.HandleFunc("POST /api/invites", a.authed(a.invite))
	mux.HandleFunc("POST /api/invites/{invite}/accept", a.authed(a.acceptInvite))
	mux.HandleFunc("POST /api/invites/{invite}/decline", a.authed(a.declineInvite))
	mux.HandleFunc("GET /api/rooms/{room}/entries", a.authed(a.timeline))
	mux.HandleFunc("POST /api/rooms/{room}/entries", a.authed(a.post))
	mux.HandleFunc("PUT /api/entries/{entry}/content", a.authed(a.upload))
	mux.HandleFunc("POST /api/entries/{entry}/failed", a.authed(a.failed))
	mux.HandleFunc("DELETE /api/entries/{entry}", a.authed(a.retract))
	mux.HandleFunc("GET /api/entries/{entry}/content", a.authed(a.download))
	mux.HandleFunc("GET /api/events", a.authed(a.events))

	return mux
}

// --- plumbing ------------------------------------------------------------

type authedHandler func(w http.ResponseWriter, r *http.Request, userID string)

func (a *api) authed(h authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, err := auth.BearerToken(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "sign in first")
			return
		}
		userID, err := a.Tokens.Verify(tok)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "your session expired; connect again")
			return
		}
		if _, err := a.Service.User(userID); err != nil {
			// Valid token for a user this host no longer knows (restart).
			writeError(w, http.StatusUnauthorized, "the host restarted; connect again")
			return
		}
		h(w, r, userID)
	}
}

// ErrorBody is the JSON shape of every error response.
type ErrorBody struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, ErrorBody{Error: msg})
}

// fail maps service errors to HTTP statuses. The text after the error kind is
// written for users, so it is passed through.
func (a *api) fail(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, server.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, server.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, server.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, server.ErrInvalid):
		status = http.StatusBadRequest
	}
	msg := err.Error()
	if status == http.StatusInternalServerError {
		a.Log.Error("httpapi: internal error", "err", err)
		msg = "something went wrong on the host"
	} else if _, after, ok := strings.Cut(msg, ": "); ok {
		msg = after
	}
	writeError(w, status, msg)
}

func decode(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request is too large")
		} else {
			writeError(w, http.StatusBadRequest, "malformed request")
		}
		return false
	}
	return true
}

// --- handlers ------------------------------------------------------------

func (a *api) info(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.Info)
}

// SessionRequest registers a user name with the host.
type SessionRequest struct {
	Name       string `json:"name"`
	JoinSecret string `json:"joinSecret,omitempty"`
}

func (a *api) createSession(w http.ResponseWriter, r *http.Request) {
	var req SessionRequest
	if !decode(w, r, maxJSONBody, &req) {
		return
	}
	if a.Admit != nil {
		if err := a.Admit(req.JoinSecret); err != nil {
			// Slow down guessing without holding a lock.
			time.Sleep(250 * time.Millisecond)
			writeError(w, http.StatusForbidden, "the join code is wrong")
			return
		}
	}
	u, err := a.Service.CreateUser(req.Name)
	if err != nil {
		a.fail(w, err)
		return
	}
	tok, err := a.Tokens.Issue(u.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, model.Session{User: u, Token: tok})
}

func (a *api) me(w http.ResponseWriter, _ *http.Request, uid string) {
	u, err := a.Service.User(uid)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (a *api) users(w http.ResponseWriter, _ *http.Request, _ string) {
	writeJSON(w, http.StatusOK, a.Service.Users())
}

func (a *api) rooms(w http.ResponseWriter, _ *http.Request, _ string) {
	writeJSON(w, http.StatusOK, a.Service.Rooms())
}

// NameRequest carries a single name.
type NameRequest struct {
	Name string `json:"name"`
}

func (a *api) createRoom(w http.ResponseWriter, r *http.Request, uid string) {
	var req NameRequest
	if !decode(w, r, maxJSONBody, &req) {
		return
	}
	room, err := a.Service.CreateRoom(uid, req.Name)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, room)
}

func (a *api) joinRoom(w http.ResponseWriter, r *http.Request, uid string) {
	room, err := a.Service.JoinRoom(uid, r.PathValue("room"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func (a *api) requestJoin(w http.ResponseWriter, r *http.Request, uid string) {
	if err := a.Service.RequestJoin(uid, r.PathValue("room")); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *api) approveJoin(w http.ResponseWriter, r *http.Request, uid string) {
	room, err := a.Service.ApproveJoin(uid, r.PathValue("user"), r.PathValue("room"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func (a *api) rejectJoin(w http.ResponseWriter, r *http.Request, uid string) {
	if err := a.Service.RejectJoin(uid, r.PathValue("user"), r.PathValue("room")); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) leave(w http.ResponseWriter, _ *http.Request, uid string) {
	if err := a.Service.LeaveRoom(uid); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// InviteRequest invites another user.
type InviteRequest struct {
	UserID  string `json:"userId"`
	Message string `json:"message,omitempty"`
}

func (a *api) invite(w http.ResponseWriter, r *http.Request, uid string) {
	var req InviteRequest
	if !decode(w, r, maxJSONBody, &req) {
		return
	}
	inv, err := a.Service.Invite(uid, req.UserID, req.Message)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, inv)
}

func (a *api) acceptInvite(w http.ResponseWriter, r *http.Request, uid string) {
	room, err := a.Service.AcceptInvite(r.PathValue("invite"), uid)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func (a *api) declineInvite(w http.ResponseWriter, r *http.Request, uid string) {
	if err := a.Service.DeclineInvite(r.PathValue("invite"), uid); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) timeline(w http.ResponseWriter, r *http.Request, uid string) {
	entries, err := a.Service.Timeline(uid, r.PathValue("room"), r.URL.Query().Get("after"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

// PostRequest adds an entry: {"kind": "chat", "body": {"text": "hi"}}.
type PostRequest struct {
	Kind model.Kind      `json:"kind"`
	Body json.RawMessage `json:"body"`
}

func (a *api) post(w http.ResponseWriter, r *http.Request, uid string) {
	var req PostRequest
	if !decode(w, r, maxEntryBody, &req) {
		return
	}
	body, err := model.DecodeBody(req.Kind, req.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), model.ErrInvalidBody.Error()+": "))
		return
	}
	e, err := a.Service.Post(uid, r.PathValue("room"), body)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, e)
}

// upload stores the content stream of a Files entry. The stream is written
// to disk as it arrives, and receivers may follow it live (see live.go);
// the entry becomes ready only when the whole stream is in.
func (a *api) upload(w http.ResponseWriter, r *http.Request, uid string) {
	entryID := r.PathValue("entry")
	enc := r.Header.Get(HeaderEncoding)
	if enc != "" && enc != "frames" {
		writeError(w, http.StatusBadRequest, "unsupported encoding")
		return
	}
	// Check ownership before accepting any bytes, so nobody can fill the
	// host's disk by uploading to someone else's share.
	if err := a.Service.CheckUploader(uid, entryID); err != nil {
		a.fail(w, err)
		return
	}
	if err := os.MkdirAll(a.StorageDir, 0o700); err != nil {
		a.fail(w, err)
		return
	}
	// A new name per upload: the service deletes the previous upload's file
	// when a share is uploaded again.
	f, err := os.CreateTemp(a.StorageDir, "content-"+safeID(entryID)+"-*")
	if err != nil {
		a.fail(w, err)
		return
	}
	l, ok := a.live.start(entryID, f.Name(), enc)
	if !ok {
		f.Close()
		os.Remove(f.Name())
		writeError(w, http.StatusConflict, "this share is already uploading")
		return
	}
	defer a.live.remove(entryID, l)
	broken := func() {
		l.update(func() { l.failed = true })
		go removeSoon(f.Name())
	}

	buf := make([]byte, 1<<20)
	n, err := io.CopyBuffer(liveFileWriter{f, l}, onlyReader{http.MaxBytesReader(w, r.Body, a.MaxUpload)}, buf)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		broken()
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("share is larger than %d GB", a.MaxUpload>>30))
			return
		}
		writeError(w, http.StatusBadRequest, "upload was interrupted")
		return
	}

	e, err := a.Service.AttachContent(uid, entryID, server.Content{Path: f.Name(), Encoding: enc, Size: n})
	if err != nil {
		broken()
		a.fail(w, err)
		return
	}
	l.update(func() { l.done = true })
	writeJSON(w, http.StatusOK, e)
}

// onlyReader hides WriteTo so io.CopyBuffer uses the given buffer.
type onlyReader struct{ io.Reader }

// removeSoon deletes a file that live readers may still have open. On
// Windows an open file cannot be deleted, so it retries for a while.
func removeSoon(path string) {
	for range 20 {
		if err := os.Remove(path); err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// FailRequest reports that a share could not be uploaded.
type FailRequest struct {
	Reason string `json:"reason"`
}

// retract removes an item its sharer took back.
func (a *api) retract(w http.ResponseWriter, r *http.Request, uid string) {
	e, err := a.Service.Retract(uid, r.PathValue("entry"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (a *api) failed(w http.ResponseWriter, r *http.Request, uid string) {
	var req FailRequest
	if !decode(w, r, maxJSONBody, &req) {
		return
	}
	e, err := a.Service.FailContent(uid, r.PathValue("entry"), req.Reason)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (a *api) download(w http.ResponseWriter, r *http.Request, uid string) {
	entryID := r.PathValue("entry")
	c, e, err := a.Service.ContentFor(uid, entryID)
	if err != nil && errors.Is(err, server.ErrConflict) && isPending(e) {
		if l := a.live.wait(r.Context(), entryID, a.LiveStartWait); l != nil {
			a.downloadLive(w, r, l, e)
			return
		}
		// It may have finished while we looked.
		c, e, err = a.Service.ContentFor(uid, entryID)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	f, err := os.Open(c.Path)
	if err != nil {
		a.fail(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set(HeaderEncoding, c.Encoding)
	w.Header().Set(HeaderRawSize, strconv.FormatInt(rawSize(e), 10))
	w.Header().Set("Content-Length", strconv.FormatInt(c.Size, 10))
	_, _ = io.CopyBuffer(w, onlyReader{f}, make([]byte, 1<<20))
}

func (a *api) downloadLive(w http.ResponseWriter, r *http.Request, l *liveUpload, e model.Entry) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set(HeaderEncoding, l.encoding)
	w.Header().Set(HeaderRawSize, strconv.FormatInt(rawSize(e), 10))
	w.Header().Set(HeaderLive, "1")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	if err := l.follow(r.Context(), w, func() { _ = rc.Flush() }); err != nil {
		// Break the connection so the receiver sees an incomplete stream
		// rather than a short one that looks finished.
		panic(http.ErrAbortHandler)
	}
}

func isPending(e model.Entry) bool {
	f, ok := e.Body.(*model.Files)
	return ok && f.Status == model.FilePending
}

func rawSize(e model.Entry) int64 {
	if f, ok := e.Body.(*model.Files); ok {
		return f.TotalSize
	}
	return 0
}

func (a *api) events(w http.ResponseWriter, r *http.Request, uid string) {
	hello := model.Event{
		Type:      model.EventConnected,
		Data:      model.ConnectedPayload{UserID: uid, Server: a.Info},
		Timestamp: time.Now().Unix(),
	}
	if err := a.Hub.Serve(w, r, uid, hello); err != nil && !errors.Is(err, realtime.ErrClosed) {
		a.Log.Debug("httpapi: websocket ended", "user", uid, "err", err)
	}
}

// safeID keeps only characters that are safe in a file name.
func safeID(id string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, id)
}
