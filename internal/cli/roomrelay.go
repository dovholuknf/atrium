package cli

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/link/conn"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// linkRelay is the daemon's Relay over a room's link to its hub. Here because
// internal/daemon and internal/link do not import each other, and this is the
// one place that holds both. See docs/fabric/cross-room-say-design.md.
type linkRelay struct{ room *conn.Room }

func (l linkRelay) Say(ctx context.Context, s daemon.RelaySay) (daemon.RelayResult, error) {
	ans, err := l.room.Relay(ctx, wire.RelayRequest{
		Op: conn.RelaySay, From: s.From, Room: s.Room, To: s.To, Text: s.Text, When: s.When, Kind: s.Kind, Wake: s.Wake, Force: s.Force,
	})
	if err != nil {
		return daemon.RelayResult{}, relayErr(err)
	}
	return daemon.RelayResult{
		OK: ans.OK, Code: ans.Code, Error: ans.Error, Unreachable: ans.Unreachable, Unconfirmed: ans.Unconfirmed,
		Delivered: ans.Delivered, When: ans.When, Warning: ans.Warning, To: ans.To, Card: ans.Card,
	}, nil
}

func (l linkRelay) Peers(ctx context.Context, all, everywhere bool) ([]daemon.RemotePeer, string, error) {
	ans, err := l.room.Relay(ctx, wire.RelayRequest{Op: conn.RelayPeers, All: all, Everywhere: everywhere})
	if err != nil {
		return nil, "", relayErr(err)
	}
	if !ans.OK {
		return nil, "", errors.New(ans.Error)
	}
	out := make([]daemon.RemotePeer, 0, len(ans.Peers))
	for _, p := range ans.Peers {
		out = append(out, daemon.RemotePeer{
			Handle: p.Handle, Alias: p.Alias, Card: p.Card, Room: p.Room, Title: p.Title, Status: p.Status,
			Doing: p.Doing, Where: p.Where, Waiting: p.Waiting, Owned: p.Owned, Everywhere: p.Everywhere,
		})
	}
	return out, ans.Warning, nil
}

func (l linkRelay) Find(ctx context.Context, name string) (daemon.RelayResult, error) {
	return l.reach(ctx, wire.RelayRequest{Op: conn.RelayFind, To: name})
}

func (l linkRelay) Card(ctx context.Context, room, to string, events bool) (daemon.RelayResult, error) {
	return l.reach(ctx, wire.RelayRequest{Op: conn.RelayCard, Room: room, To: to, Events: events})
}

func (l linkRelay) Exit(ctx context.Context, room, to, from string, force bool) (daemon.RelayResult, error) {
	return l.reach(ctx, wire.RelayRequest{Op: conn.RelayExit, Room: room, To: to, From: from, Force: force})
}

func (l linkRelay) Launch(ctx context.Context, r daemon.RelayLaunch) (daemon.RelayResult, error) {
	ans, err := l.room.Relay(ctx, wire.RelayRequest{Op: conn.RelayLaunch, From: r.From, Room: r.Room,
		Launch: &wire.RelayLaunchSpec{
			Cwd: r.Cwd, Title: r.Title, Why: r.Why, Prompt: r.Prompt, Brief: r.Brief, Runner: r.Runner, Tags: r.Tags,
			Model: r.Model, Effort: r.Effort, Args: r.Args, Env: r.Env, LeanAgents: r.LeanAgents,
			LeanSkills: r.LeanSkills, Superlean: r.Superlean, Lifetime: r.Lifetime, Item: r.Item,
			Repo: r.Repo, Branch: r.Branch, Base: r.Base, Home: r.Home, Resident: r.Resident, Scratch: r.Scratch,
			Lean: r.Lean, MCP: r.MCP, Theme: r.Theme, Chat: r.Chat, ItemOwner: r.ItemOwner, Needs: r.Needs,
		}})
	if err != nil {
		return daemon.RelayResult{}, relayErr(err)
	}
	res := daemon.RelayResult{
		OK: ans.OK, Code: ans.Code, Error: ans.Error, Unreachable: ans.Unreachable, Unconfirmed: ans.Unconfirmed,
		To: ans.To, Card: ans.Card, Warning: ans.Warning, Watch: ans.Watch, Brief: ans.Brief, Model: ans.Model,
		Effort: ans.Effort, Carried: ans.Carried,
	}
	if t := ans.Task; t != nil {
		res.Task = &daemon.RemoteTask{Card: t.Card, Handle: t.Handle, Title: t.Title, Status: t.Status}
	}
	return res, nil
}

// Hub makes linkRelay a daemon.HubAsker: one call to the hub's backlog or reports endpoint, over the link.
func (l linkRelay) Hub(ctx context.Context, from, method, path string, body json.RawMessage) (daemon.RelayResult, error) {
	ans, err := l.room.Relay(ctx, wire.RelayRequest{Op: conn.RelayHub, From: from, Method: method, Path: path, Body: body})
	if err != nil {
		return daemon.RelayResult{}, relayErr(err)
	}
	return daemon.RelayResult{OK: ans.OK, Code: ans.Code, Error: ans.Error, Unreachable: ans.Unreachable,
		Unconfirmed: ans.Unconfirmed, Data: ans.Data}, nil
}

// Hand makes linkRelay a hublink.HandAsker: one hook of a session started by hand, carried to the room holding its card.
func (l linkRelay) Hand(ctx context.Context, room, card, path string, body json.RawMessage) (daemon.RelayResult, error) {
	ans, err := l.room.Relay(ctx, wire.RelayRequest{Op: conn.RelayHand, Room: room, To: card, Path: path, Body: body})
	if err != nil {
		return daemon.RelayResult{}, relayErr(err)
	}
	return daemon.RelayResult{OK: ans.OK, Code: ans.Code, Error: ans.Error, Unreachable: ans.Unreachable,
		Unconfirmed: ans.Unconfirmed, Data: ans.Data}, nil
}

// reach relays one card or exit request, and carries the card back.
func (l linkRelay) reach(ctx context.Context, req wire.RelayRequest) (daemon.RelayResult, error) {
	ans, err := l.room.Relay(ctx, req)
	if err != nil {
		return daemon.RelayResult{}, relayErr(err)
	}
	res := daemon.RelayResult{
		OK: ans.OK, Code: ans.Code, Error: ans.Error, Unreachable: ans.Unreachable, Unconfirmed: ans.Unconfirmed,
		To: ans.To, Card: ans.Card,
	}
	if t := ans.Task; t != nil {
		res.Task = &daemon.RemoteTask{
			Card: t.Card, Handle: t.Handle, Title: t.Title, Status: t.Status, Doing: t.Doing, Where: t.Where,
			Why: t.Why, Idle: t.Idle, Waiting: t.Waiting, Owned: t.Owned, Seen: t.Seen,
		}
		for _, e := range t.Events {
			res.Task.Events = append(res.Task.Events, daemon.RemoteEvent{At: e.At, Kind: e.Kind})
		}
	}
	return res, nil
}

// relayErr maps the link's three failures onto the daemon's, keeping the
// link's sentence.
func relayErr(err error) error {
	switch {
	case errors.Is(err, conn.ErrRelayOld):
		return daemon.ErrRelayOld
	case errors.Is(err, conn.ErrRelayUnconfirmed):
		return relayFailure{msg: err.Error(), is: daemon.ErrRelayUnconfirmed}
	default:
		return relayFailure{msg: err.Error(), is: daemon.ErrRelayDown}
	}
}

// relayFailure reads as the link's sentence and is the daemon's sentinel.
type relayFailure struct {
	msg string
	is  error
}

func (f relayFailure) Error() string { return f.msg }
func (f relayFailure) Unwrap() error { return f.is }

// Dictate makes linkRelay a daemon hubDictator: one push-to-talk clip, sent up the link to the hub's whisper.
func (l linkRelay) Dictate(ctx context.Context, wav []byte, words []string) (string, error) {
	text, err := l.room.Dictate(ctx, wav, words)
	return text, dictateErr(err)
}

// DictateReady asks the hub whether it would take a clip, without sending one.
func (l linkRelay) DictateReady(ctx context.Context) error {
	return dictateErr(l.room.DictateReady(ctx))
}

// dictateErr marks the hub being down, old or off as the daemon's sentinel, keeping the link's sentence.
func dictateErr(err error) error {
	if errors.Is(err, conn.ErrDictateOff) || errors.Is(err, conn.ErrDictateDown) || errors.Is(err, conn.ErrDictateOld) {
		return relayFailure{msg: err.Error(), is: daemon.ErrHubDictateUnavailable}
	}
	return err
}
