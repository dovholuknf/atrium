package link

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/base/cardurl"
	"github.com/dovholuknf/atrium/internal/base/seenhost"
	"github.com/dovholuknf/atrium/internal/link/ctl"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

const linkToolDesc = "The link the human opens for a file in YOUR OWN card, such as a mock at " +
	"`.uncommitted/preview/<name>.html`. Give `path`, relative to your card. Answers `{url}`: send exactly that, and " +
	"never build a link by hand. For more than a few files give `paths`, a list, in ONE call instead of one call " +
	"each: it answers `links`, one `{path, url}` or `{path, error}` per path in the order given. A link for the " +
	"human is that url as it is, never one made by hand with localhost, another port or file://. " +
	"atrium_done, atrium_blocked and atrium_say refuse those. Before you report it, render the url headless and read " +
	"the PNG: styled, no 4xx, no page error.\n\n" +
	"To link a CARD, give `card` instead: its id, handle or `handle@room`. Answers `{url}`, the card's readable " +
	"link `<board>/<room>/terminal/<handle>`. Never hand the human `#card=<id>`, which the turn hook refuses."

type linkInput struct {
	Card  string   `json:"card,omitempty" jsonschema:"a card to link instead of a file: its id, handle or handle@room"`
	Path  string   `json:"path,omitempty" jsonschema:"a file in your own card, relative, no .. segments"`
	Paths []string `json:"paths,omitempty" jsonschema:"many files in your own card, one link each in this order, in one call"`
}

type linkOutput struct {
	URL   string     `json:"url,omitempty"`
	Links []linkLine `json:"links,omitempty"`
}

type linkLine struct {
	Path  string `json:"path"`
	URL   string `json:"url,omitempty"`
	Error string `json:"error,omitempty"`
}

func (c *controlMCP) linkHandler(ctx context.Context, req *mcp.CallToolRequest, in linkInput) (
	*mcp.CallToolResult, linkOutput, error) {

	if strings.TrimSpace(in.Card) != "" {
		u, err := c.cardLink(ctx, ctl.RoomOf(req), in.Card)
		return nil, linkOutput{URL: u}, err
	}
	if len(in.Paths) == 0 {
		if _, err := cardPath(in.Path); err != nil {
			return nil, linkOutput{}, err
		}
	}
	agent, room := ctl.AgentOf(req), ctl.RoomOf(req)
	if agent == "" || room == "" {
		return nil, linkOutput{}, &ctl.RefusedError{Msg: "this call carries no card or room, so the hub cannot say whose file this is"}
	}
	card, err := ctl.CallerCard(ctx, c, room, agent)
	if err != nil {
		return nil, linkOutput{}, err
	}
	name := c.linkName(ctx, room, card.ID, card.Wire, card.Alias)
	base := fmt.Sprintf("%s/room/%s/%s/files/", seenhost.Base(c.board), url.PathEscape(room), url.PathEscape(name))
	if len(in.Paths) == 0 {
		p, _ := cardPath(in.Path)
		return nil, linkOutput{URL: base + escapeSegs(p)}, nil
	}
	var out linkOutput
	for _, raw := range in.Paths {
		p, err := cardPath(raw)
		if err != nil {
			out.Links = append(out.Links, linkLine{Path: raw, Error: err.Error()})
			continue
		}
		out.Links = append(out.Links, linkLine{Path: raw, URL: base + escapeSegs(p)})
	}
	return nil, out, nil
}

// cardLink is a card's readable link, found the way atrium_say finds a card.
func (c *controlMCP) cardLink(ctx context.Context, room, who string) (string, error) {
	scope, id, handle, err := c.ResolveCard(ctx, room, strings.TrimSpace(who))
	if err != nil {
		return "", err
	}
	if r, bare := wire.SplitTag(id); r != "" {
		scope, id = r, bare
	}
	return TerminalURL(seenhost.Base(c.board), scope, handle, id), nil
}

// linkName is what a card is linked by: its handle or alias when the room has name_links on, else its id.
func (c *controlMCP) linkName(ctx context.Context, room, id, wire, alias string) string {
	n := cardurl.Name(wire, alias)
	if n == "" {
		return id
	}
	var set struct {
		NameLinks bool `json:"name_links"`
	}
	if c.Ask(ctx, http.MethodGet, "/v1/settings", room, nil, &set) != nil || !set.NameLinks {
		return id
	}
	return n
}

func cardPath(raw string) (string, error) {
	p := path.Clean(strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"), "./"))
	if p == "." || strings.HasPrefix(p, "/") || p == ".." || strings.HasPrefix(p, "../") {
		return "", &ctl.RefusedError{Msg: "give path as a file inside your own card, relative, no .. segments"}
	}
	return p, nil
}

func escapeSegs(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}
