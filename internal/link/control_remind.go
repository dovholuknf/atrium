package link

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/link/ctl"
)

const remindToolDesc = "Ask atrium to bring something back to you, or to another card on this room, later. When it is " +
	"due the hub raises an alert on the board and the phone with your text, which the operator can snooze. It is kept " +
	"on the hub, so it survives restarts and a parked card. At most 90 days out.\n\n" +
	"- `set`: `in` (such as `3d`, `4h`, `90m`) or `at` (RFC3339), and `text`. For a repeating one give `every` (such as " +
	"`30m`, at least 1m) or `cron` (5 fields, such as `30 7 * * *` for daily 07:30 in the hub machine's time zone) " +
	"instead: it fires at each due time until you `cancel` it, and a run missed while the hub was down fires once. Optional `card` (a card id on this " +
	"room, default yours). `wake` also types the text into the card when it is due, resuming it if parked.\n" +
	"- `list`: the pending reminders on the card, each with its next `due_at` and its `every_seconds` or `cron`.\n" +
	"- `cancel`: the `id` of one, or every pending one on the card when `id` is left out.\n\n" +
	"`when: restart` is for a restart that takes you down: `set` with `text` queues one prompt on your own card, typed " +
	"in once your runner is back and its line is empty. A second set replaces it, and `cancel` clears it."

type remindInput struct {
	Action string `json:"action,omitempty" jsonschema:"set, list or cancel. default set when text is given, else list"`
	In     string `json:"in,omitempty" jsonschema:"set: how long from now, such as 3d, 4h or 90m"`
	At     string `json:"at,omitempty" jsonschema:"set: an RFC3339 time, instead of in"`
	Every  string `json:"every,omitempty" jsonschema:"set: repeat on this interval, such as 30m or 1d"`
	Cron   string `json:"cron,omitempty" jsonschema:"set: repeat on a 5-field cron expression in the hub's time zone, such as 30 7 * * *"`
	Text   string `json:"text,omitempty" jsonschema:"set: what to remind about"`
	Card   string `json:"card,omitempty" jsonschema:"a card id on this room. default your own card"`
	Wake   bool   `json:"wake,omitempty" jsonschema:"set: type the text into the card when due, resuming it if parked"`
	ID     string `json:"id,omitempty" jsonschema:"cancel: the id of one reminder, from list"`
	When   string `json:"when,omitempty" jsonschema:"restart: typed into your own card once a restart brings it back, instead of at a time"`
}

// remindHandler forwards to the calling card's room, which names the card and asks the hub. See api.cardRemind.
func (c *controlMCP) remindHandler(ctx context.Context, req *mcp.CallToolRequest, in remindInput) (
	*mcp.CallToolResult, map[string]any, error) {

	out := map[string]any{}
	room, me := ctl.RoomOf(req), ctl.AgentOf(req)
	if me == "" {
		return nil, out, fmt.Errorf("there is no session calling this to remind")
	}
	switch strings.TrimSpace(in.Action) {
	case "":
		in.Action = "list"
		if strings.TrimSpace(in.Text) != "" {
			in.Action = "set"
		}
	case "set", "list", "cancel":
	default:
		return nil, out, fmt.Errorf("action is set, list or cancel")
	}
	switch strings.TrimSpace(in.When) {
	case "":
	case "restart":
		return c.remindAtRestart(ctx, req, in)
	default:
		return nil, out, fmt.Errorf("when is restart, or left out for a timed reminder")
	}
	scope, id, _, err := c.resolveCardStrict(ctx, room, me)
	if err != nil {
		return nil, out, err
	}
	err = c.Ask(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/remind", scope, in, &out)
	return nil, out, err
}

// remindAtRestart is atrium_remind when=restart: the after-restart wake, on the caller's own card only.
func (c *controlMCP) remindAtRestart(ctx context.Context, req *mcp.CallToolRequest, in remindInput) (
	*mcp.CallToolResult, map[string]any, error) {

	out := map[string]any{}
	if in.Card != "" || in.In != "" || in.At != "" || in.Every != "" || in.Cron != "" || in.ID != "" || in.Wake {
		return nil, out, fmt.Errorf("when=restart is for your own card and takes only text, or action cancel")
	}
	if in.Action == "list" {
		room := ctl.RoomOf(req)
		id, _, err := c.ResolvePeer(ctx, room, ctl.AgentOf(req))
		if err != nil {
			return nil, out, err
		}
		err = c.Ask(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id)+"/restart-wake", room, nil, &out)
		return nil, out, err
	}
	_, w, err := audited(c, "ctl-wake", describeWake, c.wakeHandler)(ctx, req,
		wakeInput{Text: in.Text, Clear: in.Action == "cancel"})
	if err != nil {
		return nil, out, err
	}
	out["card"], out["queued"] = w.Card, w.Queued
	if w.Cleared {
		out["cleared"] = true
	}
	if w.Replaced != "" {
		out["replaced"] = w.Replaced
	}
	if w.Note != "" {
		out["note"] = w.Note
	}
	return nil, out, nil
}
