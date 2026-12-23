// Package client talks to a GoTeamWork host. The Wails app uses it in client
// mode; the web frontend never makes network calls itself.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/coder/websocket"

	"github.com/Rc121122/GoTeamWork/internal/httpapi"
	"github.com/Rc121122/GoTeamWork/internal/model"
)

// Client is safe for concurrent use.
type Client struct {
	base string
	hc   *http.Client

	mu    sync.RWMutex
	token string
}

// New returns a client for the host at baseURL ("https://192.168.1.5:8443").
// hc carries the transport, including TLS pinning; nil means a default
// client, which is only appropriate in tests.
func New(baseURL string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{}
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), hc: hc}
}

// BaseURL returns the host address the client talks to.
func (c *Client) BaseURL() string { return c.base }

// SetToken sets the bearer token used for authenticated calls.
func (c *Client) SetToken(t string) {
	c.mu.Lock()
	c.token = t
	c.mu.Unlock()
}

func (c *Client) bearer() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.token
}

// APIError is a non-2xx answer from the host. Message is written for users.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return e.Message }

// IsStatus reports whether err is an APIError with the given HTTP status.
func IsStatus(err error, status int) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == status
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if t := c.bearer(); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return err
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func checkStatus(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	var eb httpapi.ErrorBody
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&eb)
	if eb.Error == "" {
		eb.Error = fmt.Sprintf("host answered %s", resp.Status)
	}
	return &APIError{Status: resp.StatusCode, Message: eb.Error}
}

// --- calls ---------------------------------------------------------------

// Info fetches the host's public description.
func (c *Client) Info(ctx context.Context) (model.ServerInfo, error) {
	var info model.ServerInfo
	err := c.do(ctx, http.MethodGet, "/api/info", nil, &info)
	return info, err
}

// Register creates a user on the host and stores the returned token.
func (c *Client) Register(ctx context.Context, name, joinSecret string) (model.Session, error) {
	var s model.Session
	err := c.do(ctx, http.MethodPost, "/api/session", httpapi.SessionRequest{Name: name, JoinSecret: joinSecret}, &s)
	if err == nil {
		c.SetToken(s.Token)
	}
	return s, err
}

func (c *Client) Me(ctx context.Context) (model.User, error) {
	var u model.User
	return u, c.do(ctx, http.MethodGet, "/api/me", nil, &u)
}

func (c *Client) Users(ctx context.Context) ([]model.User, error) {
	var us []model.User
	return us, c.do(ctx, http.MethodGet, "/api/users", nil, &us)
}

func (c *Client) Rooms(ctx context.Context) ([]model.Room, error) {
	var rs []model.Room
	return rs, c.do(ctx, http.MethodGet, "/api/rooms", nil, &rs)
}

func (c *Client) CreateRoom(ctx context.Context, name string) (model.Room, error) {
	var r model.Room
	return r, c.do(ctx, http.MethodPost, "/api/rooms", httpapi.NameRequest{Name: name}, &r)
}

func (c *Client) JoinRoom(ctx context.Context, roomID string) (model.Room, error) {
	var r model.Room
	return r, c.do(ctx, http.MethodPost, "/api/rooms/"+url.PathEscape(roomID)+"/join", nil, &r)
}

func (c *Client) RequestJoin(ctx context.Context, roomID string) error {
	return c.do(ctx, http.MethodPost, "/api/rooms/"+url.PathEscape(roomID)+"/requests", nil, nil)
}

func (c *Client) ApproveJoin(ctx context.Context, roomID, userID string) (model.Room, error) {
	var r model.Room
	return r, c.do(ctx, http.MethodPost, "/api/rooms/"+url.PathEscape(roomID)+"/requests/"+url.PathEscape(userID)+"/approve", nil, &r)
}

func (c *Client) RejectJoin(ctx context.Context, roomID, userID string) error {
	return c.do(ctx, http.MethodPost, "/api/rooms/"+url.PathEscape(roomID)+"/requests/"+url.PathEscape(userID)+"/reject", nil, nil)
}

func (c *Client) Leave(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/api/leave", nil, nil)
}

func (c *Client) Invite(ctx context.Context, userID, message string) (model.Invite, error) {
	var inv model.Invite
	return inv, c.do(ctx, http.MethodPost, "/api/invites", httpapi.InviteRequest{UserID: userID, Message: message}, &inv)
}

func (c *Client) AcceptInvite(ctx context.Context, inviteID string) (model.Room, error) {
	var r model.Room
	return r, c.do(ctx, http.MethodPost, "/api/invites/"+url.PathEscape(inviteID)+"/accept", nil, &r)
}

func (c *Client) DeclineInvite(ctx context.Context, inviteID string) error {
	return c.do(ctx, http.MethodPost, "/api/invites/"+url.PathEscape(inviteID)+"/decline", nil, nil)
}

// Timeline returns a room's entries after afterHash (all when empty).
func (c *Client) Timeline(ctx context.Context, roomID, afterHash string) ([]model.Entry, error) {
	var es []model.Entry
	path := "/api/rooms/" + url.PathEscape(roomID) + "/entries"
	if afterHash != "" {
		path += "?after=" + url.QueryEscape(afterHash)
	}
	return es, c.do(ctx, http.MethodGet, path, nil, &es)
}

// Post adds a chat message or shared item to a room.
func (c *Client) Post(ctx context.Context, roomID string, body model.Body) (model.Entry, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return model.Entry{}, err
	}
	var e model.Entry
	err = c.do(ctx, http.MethodPost, "/api/rooms/"+url.PathEscape(roomID)+"/entries",
		httpapi.PostRequest{Kind: body.Kind(), Body: raw}, &e)
	return e, err
}

// Upload streams the content of a Files entry. r is read until EOF.
func (c *Client) Upload(ctx context.Context, entryID, encoding string, r io.Reader) (model.Entry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.base+"/api/entries/"+url.PathEscape(entryID)+"/content", r)
	if err != nil {
		return model.Entry{}, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set(httpapi.HeaderEncoding, encoding)
	req.Header.Set("Authorization", "Bearer "+c.bearer())
	resp, err := c.hc.Do(req)
	if err != nil {
		return model.Entry{}, err
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return model.Entry{}, err
	}
	var e model.Entry
	return e, json.NewDecoder(resp.Body).Decode(&e)
}

// MarkFailed tells the host a share could not be uploaded.
func (c *Client) MarkFailed(ctx context.Context, entryID, reason string) error {
	return c.do(ctx, http.MethodPost, "/api/entries/"+url.PathEscape(entryID)+"/failed", httpapi.FailRequest{Reason: reason}, nil)
}

// Retract takes back an item the user shared.
func (c *Client) Retract(ctx context.Context, entryID string) (model.Entry, error) {
	var e model.Entry
	return e, c.do(ctx, http.MethodDelete, "/api/entries/"+url.PathEscape(entryID), nil, &e)
}

// Download opens the content stream of a Files entry. The caller must close
// the reader.
type Download struct {
	io.ReadCloser
	Encoding string
	Size     int64 // bytes on the wire; -1 when streaming a live upload
	RawSize  int64 // total size of the shared files, for progress
	Live     bool  // following an upload that is still in progress
}

func (c *Client) Download(ctx context.Context, entryID string) (*Download, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/entries/"+url.PathEscape(entryID)+"/content", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.bearer())
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if err := checkStatus(resp); err != nil {
		resp.Body.Close()
		return nil, err
	}
	raw, _ := strconv.ParseInt(resp.Header.Get(httpapi.HeaderRawSize), 10, 64)
	return &Download{
		ReadCloser: resp.Body,
		Encoding:   resp.Header.Get(httpapi.HeaderEncoding),
		Size:       resp.ContentLength,
		RawSize:    raw,
		Live:       resp.Header.Get(httpapi.HeaderLive) == "1",
	}, nil
}

// --- events --------------------------------------------------------------

// RawEvent is an event whose Data is still JSON, so it can be forwarded to
// the frontend without decoding and re-encoding.
type RawEvent struct {
	Type      model.EventType `json:"type"`
	Data      json.RawMessage `json:"data"`
	Timestamp int64           `json:"timestamp"`
}

// Decode unmarshals the event data into v.
func (e RawEvent) Decode(v any) error { return json.Unmarshal(e.Data, v) }

// maxEventSize bounds one WebSocket message from the host. Entries with
// images are the largest.
const maxEventSize = 2*model.MaxImageBytes + 1<<20

// Events opens the event stream and calls fn for each event until ctx ends
// or the connection drops. It returns the reason the stream ended.
func (c *Client) Events(ctx context.Context, fn func(RawEvent)) error {
	u := "ws" + strings.TrimPrefix(c.base, "http") + "/api/events"
	ws, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{
		HTTPClient: c.hc,
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + c.bearer()}},
	})
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			return &APIError{Status: resp.StatusCode, Message: fmt.Sprintf("host refused the event stream (%s)", resp.Status)}
		}
		return err
	}
	defer ws.CloseNow()
	ws.SetReadLimit(maxEventSize)
	for {
		_, b, err := ws.Read(ctx)
		if err != nil {
			return err
		}
		var ev RawEvent
		if err := json.Unmarshal(b, &ev); err != nil {
			continue // ignore what we do not understand
		}
		fn(ev)
	}
}
