package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/dovholuknf/atrium/internal/link"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// atrium_report on the stdio server, for a room whose sessions have no hub
// control MCP to call. The same shape as the hub's, and the same endpoint on
// the room: it validates the report and tells the launcher, on this room or
// another. See internal/daemon/finish.go and docs/fabric/cross-room-say-design.md.

type ReportInput struct {
	Status   string `json:"status" jsonschema:"done, blocked, question or progress"`
	Summary  string `json:"summary" jsonschema:"what happened, in your words. your launcher reads it verbatim"`
	SHA      string `json:"sha,omitempty" jsonschema:"for done: the commit the work landed as"`
	NoCommit string `json:"no_commit,omitempty" jsonschema:"for done with no commit: why there is none"`
	Ask      string `json:"ask,omitempty" jsonschema:"for blocked or question: what you need, and from whom"`
	Kind     string `json:"kind,omitempty" jsonschema:"needs (the default): wants an answer or an action. fyi: news your launcher need not act on, which it reads when it next asks instead of being interrupted"`
}

type ReportOutput struct {
	Recorded     bool   `json:"recorded"`
	Status       string `json:"status"`
	Unverified   bool   `json:"unverified,omitempty"`
	LauncherTold any    `json:"launcher_told"`
	Note         string `json:"note,omitempty"`
}

func reportHandler(ctx context.Context, _ *mcp.CallToolRequest, in ReportInput) (
	*mcp.CallToolResult, ReportOutput, error) {

	out := ReportOutput{}
	me := strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))
	if me == "" {
		return nil, out, fmt.Errorf("atrium_report is for a session atrium launched. this one has no " +
			"ATRIUM_AGENT_NAME, so there is no card to report on")
	}
	id, _, err := resolvePeer(ctx, me)
	if err != nil {
		return nil, out, err
	}
	var res struct {
		Recorded     bool      `json:"recorded"`
		Status       string    `json:"status"`
		Unverified   bool      `json:"unverified"`
		LauncherTold link.Told `json:"launcher_told"`
	}
	if err := ask(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/report", map[string]string{
		"status": strings.TrimSpace(in.Status), "recap": in.Summary, "sha": strings.TrimSpace(in.SHA),
		"no_commit": in.NoCommit, "ask": in.Ask,
		"kind": strings.TrimSpace(in.Kind),
	}, &res); err != nil {
		return nil, out, err
	}
	out.Recorded, out.Status, out.Unverified, out.LauncherTold = res.Recorded, res.Status, res.Unverified, res.LauncherTold.Value()
	switch {
	case res.Unverified:
		out.Note = "recorded, but that commit is not in your worktree, so the card is flagged. if it " +
			"landed somewhere else, say where in REPORT.md."
	case res.LauncherTold == link.ToldHeld:
		out.Note = link.HeldNote
	case !res.LauncherTold.Any():
		out.Note = "recorded on your card. nobody launched you, so there was nobody else to tell."
	}
	return nil, out, nil
}

// endReport is atrium_done and atrium_blocked on the stdio server: the same report endpoint, with the ending flagged.
// The room checks the commit and the reason, so nothing is recorded for one it refuses.
func endReport(ctx context.Context, _ *mcp.CallToolRequest, body map[string]any) (link.EndOutput, error) {
	out := link.EndOutput{}
	me := strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))
	if me == "" {
		return out, fmt.Errorf("this is for a session atrium launched. this one has no ATRIUM_AGENT_NAME, " +
			"so there is no card to end")
	}
	id, _, err := resolvePeer(ctx, me)
	if err != nil {
		return out, err
	}
	var res struct {
		Recorded     bool      `json:"recorded"`
		Status       string    `json:"status"`
		LauncherTold link.Told `json:"launcher_told"`
	}
	if err := ask(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/report", body, &res); err != nil {
		return out, err
	}
	out.Recorded, out.Status, out.LauncherTold = res.Recorded, res.Status, res.LauncherTold.Value()
	if res.LauncherTold == link.ToldHeld {
		out.Note = link.HeldNote
	} else if !res.LauncherTold.Any() {
		out.Note = "recorded on your card. nobody launched you, so there was nobody else to tell."
	}
	return out, nil
}

// gateSet is atrium_gate on the stdio server: the room's gate endpoint for this session's card.
func gateSet(ctx context.Context, body map[string]string) (string, bool, error) {
	me := strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))
	if me == "" {
		return "", false, fmt.Errorf("atrium_gate is for a session atrium knows. this one has no ATRIUM_AGENT_NAME")
	}
	id, _, err := resolvePeer(ctx, me)
	if err != nil {
		return "", false, err
	}
	var res struct {
		Recorded bool `json:"recorded"`
	}
	if err := ask(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/gate", body, &res); err != nil {
		return "", false, err
	}
	return id, res.Recorded, nil
}

// linkFor is atrium_link on the stdio server: the room's link endpoint for this session's card.
func linkFor(ctx context.Context, p string) (string, error) {
	me := strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))
	if me == "" {
		return "", fmt.Errorf("atrium_link is for a session atrium knows. this one has no ATRIUM_AGENT_NAME")
	}
	id, _, err := resolvePeer(ctx, me)
	if err != nil {
		return "", err
	}
	var res struct {
		URL string `json:"url"`
	}
	if err := ask(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id)+"/link?path="+url.QueryEscape(p), nil, &res); err != nil {
		return "", err
	}
	return res.URL, nil
}

// peersRoomsPath is the room's list of sessions on other rooms.
func peersRoomsPath(all bool) string {
	if all {
		return "/v1/peers/rooms?all=1"
	}
	return "/v1/peers/rooms"
}
