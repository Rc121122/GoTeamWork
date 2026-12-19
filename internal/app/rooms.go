package app

import (
	"context"

	"github.com/Rc121122/GoTeamWork/internal/client"
	"github.com/Rc121122/GoTeamWork/internal/model"
)

// with runs fn with the current session's client and a call timeout.
func with[T any](a *App, fn func(ctx context.Context, c *client.Client) (T, error)) (T, error) {
	var zero T
	s, err := a.session()
	if err != nil {
		return zero, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	v, err := fn(ctx, s.c)
	if err != nil {
		return zero, friendly(err, s.address)
	}
	return v, nil
}

func do(a *App, fn func(ctx context.Context, c *client.Client) error) error {
	_, err := with(a, func(ctx context.Context, c *client.Client) (struct{}, error) {
		return struct{}{}, fn(ctx, c)
	})
	return err
}

// Me returns the current user as the host sees them (including their room).
func (a *App) Me() (model.User, error) {
	return with(a, func(ctx context.Context, c *client.Client) (model.User, error) { return c.Me(ctx) })
}

// Users lists everyone on the host.
func (a *App) Users() ([]model.User, error) {
	return with(a, func(ctx context.Context, c *client.Client) ([]model.User, error) { return c.Users(ctx) })
}

// Rooms lists the host's rooms.
func (a *App) Rooms() ([]model.Room, error) {
	return with(a, func(ctx context.Context, c *client.Client) ([]model.Room, error) { return c.Rooms(ctx) })
}

// CreateRoom creates a room and puts you in it.
func (a *App) CreateRoom(name string) (model.Room, error) {
	return with(a, func(ctx context.Context, c *client.Client) (model.Room, error) { return c.CreateRoom(ctx, name) })
}

// JoinRoom enters a room you own or were approved for.
func (a *App) JoinRoom(roomID string) (model.Room, error) {
	return with(a, func(ctx context.Context, c *client.Client) (model.Room, error) { return c.JoinRoom(ctx, roomID) })
}

// RequestJoin asks a room's owner to let you in.
func (a *App) RequestJoin(roomID string) error {
	return do(a, func(ctx context.Context, c *client.Client) error { return c.RequestJoin(ctx, roomID) })
}

// ApproveJoin lets someone into your room.
func (a *App) ApproveJoin(roomID, userID string) (model.Room, error) {
	return with(a, func(ctx context.Context, c *client.Client) (model.Room, error) {
		return c.ApproveJoin(ctx, roomID, userID)
	})
}

// RejectJoin turns a join request down.
func (a *App) RejectJoin(roomID, userID string) error {
	return do(a, func(ctx context.Context, c *client.Client) error { return c.RejectJoin(ctx, roomID, userID) })
}

// LeaveRoom leaves your current room.
func (a *App) LeaveRoom() error {
	return do(a, func(ctx context.Context, c *client.Client) error { return c.Leave(ctx) })
}

// Invite asks another user to join you.
func (a *App) Invite(userID, message string) (model.Invite, error) {
	return with(a, func(ctx context.Context, c *client.Client) (model.Invite, error) {
		return c.Invite(ctx, userID, message)
	})
}

// AcceptInvite joins the room an invite is for.
func (a *App) AcceptInvite(inviteID string) (model.Room, error) {
	return with(a, func(ctx context.Context, c *client.Client) (model.Room, error) { return c.AcceptInvite(ctx, inviteID) })
}

// DeclineInvite turns an invite down.
func (a *App) DeclineInvite(inviteID string) error {
	return do(a, func(ctx context.Context, c *client.Client) error { return c.DeclineInvite(ctx, inviteID) })
}

// Timeline returns a room's entries after afterHash (all when empty).
func (a *App) Timeline(roomID, afterHash string) ([]model.Entry, error) {
	return with(a, func(ctx context.Context, c *client.Client) ([]model.Entry, error) {
		return c.Timeline(ctx, roomID, afterHash)
	})
}

// SendChat posts a chat message.
func (a *App) SendChat(roomID, text string) (model.Entry, error) {
	return with(a, func(ctx context.Context, c *client.Client) (model.Entry, error) {
		return c.Post(ctx, roomID, &model.Chat{Text: text})
	})
}

// ShareText shares a piece of text in your current room.
func (a *App) ShareText(text string) (model.Entry, error) {
	return a.post(&model.Text{Text: text})
}

// post adds body to the user's current room.
func (a *App) post(body model.Body) (model.Entry, error) {
	return with(a, func(ctx context.Context, c *client.Client) (model.Entry, error) {
		me, err := c.Me(ctx)
		if err != nil {
			return model.Entry{}, err
		}
		if me.RoomID == nil {
			return model.Entry{}, errNoRoom
		}
		return c.Post(ctx, *me.RoomID, body)
	})
}
