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

// askSet is atrium_ask on the stdio server: the room's ask endpoint for this session's card.
func askSet(ctx context.Context, body map[string]any) (string, bool, error) {
	me := strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))
	if me == "" {
		return "", false, fmt.Errorf("atrium_ask is for a session atrium knows. this one has no ATRIUM_AGENT_NAME")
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

// linkFor is atrium_link on the stdio server: the room's link endpoint for this session's card, or for the card named.
func linkFor(ctx context.Context, p, cardName string) (string, error) {
	me := strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))
	if me == "" {
		return "", fmt.Errorf("atrium_link is for a session atrium knows. this one has no ATRIUM_AGENT_NAME")
	}
	query := "path=" + url.QueryEscape(p)
	if cardName != "" {
		if i := strings.LastIndex(cardName, "@"); i > 0 {
			if r := cardName[i+1:]; !strings.EqualFold(r, strings.TrimSpace(cardEnv(ctx, "ATRIUM_ROOM"))) {
				return "", fmt.Errorf("%s is on room %s, and this session links only its own room's cards. "+
					"ask your launcher for that link", cardName, r)
			}
			cardName = cardName[:i]
		}
		me, query = cardName, "card=1"
	}
	id, _, err := resolvePeer(ctx, me)
	if err != nil {
		return "", err
	}
	var res struct {
		URL string `json:"url"`
	}
	if err := ask(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id)+"/link?"+query, nil, &res); err != nil {
		return "", err
	}
	return res.URL, nil
}

// linkBoard is the base the room's atrium_link answers, or "" when it gives none.
func linkBoard(ctx context.Context) string {
	u, err := linkFor(ctx, "x", "")
	if err != nil {
		return ""
	}
	b, _, _ := strings.Cut(u, "/room/")
	return b
}

// peersRoomsPath is the room's list of sessions on other rooms.
func peersRoomsPath(all bool) string {
	if all {
		return "/v1/peers/rooms?all=1"
	}
	return "/v1/peers/rooms"
}
