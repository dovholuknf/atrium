package link

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dovholuknf/atrium/internal/link/ctl"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// Which control tools a caller is shown.
//
// THIS IS NOT A BOUNDARY. The class comes from `X-Atrium-Agent`, a header anything
// on loopback can set, and a lookup that fails serves the FULL set. Every handler
// keeps every check it has, so a worker that reached a director tool by lying about
// who it is meets the same refusals it always did. What this buys is tidiness and
// context: a worker no longer carries five long tool descriptions it must not use.
//
// A tool the caller's server lacks answers with the SDK's unknown-tool error. That
// is the whole enforcement, and nothing else checks the class.
//
// FIXED AT THE FIRST REQUEST. MCP clients read `tools/list` once, at initialize, so
// the class that counts is the one the session had when it first connected. A retag
// lands at the next session start, and nothing sends `list_changed`.

var (
	workerTools = ctl.WorkerTools
)

// inClass reports whether a tool is served to a class.
func inClass(name string, class ctl.Class) bool { return ctl.InClass(name, class) }

// residentClass is whether a class hears the resident words for atrium_done and atrium_blocked.
func residentClass(c ctl.Class) bool {
	c = c.Base()
	return c == ctl.ClassWorkerResident || c == ctl.ClassFullResident
}

// addTool is `mcp.AddTool` for the class being built: it registers the tool when
// the class includes it and does nothing otherwise.
func addTool[In, Out any](s *mcp.Server, class ctl.Class, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	ctl.AddTool(s, class, t, h)
}

const (
	// classTTL is how long a lookup is remembered, so a session's tools/list and
	// its calls do not each cost a trip to the board.
	classTTL = time.Minute
	// classCacheMax bounds the cache. Past it the oldest entries are dropped, and
	// dropping one only costs a lookup.
	classCacheMax = 512
)

// classEntry is one remembered answer.
type classEntry struct {
	class   ctl.Class
	expires time.Time
}

// classOf is the class of the session that sent a request.
func (c *controlMCP) classOf(r *http.Request) ctl.Class {
	agent := strings.TrimSpace(r.Header.Get(ctl.AgentHeader))
	room := strings.TrimSpace(r.Header.Get(wire.RoomHeader))
	if agent == "" {
		// Not one of atrium's sessions, so nothing to look up.
		return ctl.ClassFull
	}
	key := strings.ToLower(room) + "\x00" + agent
	now := c.classNow()

	c.classMu.Lock()
	e, ok := c.classes[key]
	c.classMu.Unlock()
	if ok && now.Before(e.expires) {
		return e.class
	}

	class, found := c.lookupClass(r.Context(), room, agent)
	if !found {
		// FAIL OPEN, and do not remember it: a card not on the board yet at the
		// session's first connect must not keep the full set for a minute once it is.
		return ctl.ClassFull
	}

	c.classMu.Lock()
	defer c.classMu.Unlock()
	if c.classes == nil {
		c.classes = map[string]classEntry{}
	}
	for k, v := range c.classes {
		if !now.Before(v.expires) {
			delete(c.classes, k)
		}
	}
	for len(c.classes) >= classCacheMax {
		// Every entry lives the same TTL, so the soonest to expire is the oldest.
		oldest, at := "", time.Time{}
		for k, v := range c.classes {
			if oldest == "" || v.expires.Before(at) {
				oldest, at = k, v.expires
			}
		}
		delete(c.classes, oldest)
	}
	c.classes[key] = classEntry{class: class, expires: now.Add(classTTL)}
	return class
}

// classNow is the clock, injectable so a test can pass the TTL.
func (c *controlMCP) classNow() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// lookupClass finds the calling card on its room and reads its tags. found is
// false when the board could not be asked or no card answers to that name.
func (c *controlMCP) lookupClass(ctx context.Context, room, agent string) (class ctl.Class, found bool) {
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	var body struct {
		Tasks []ctlCard `json:"tasks"`
	}
	if err := c.Ask(ctx, http.MethodGet, "/v1/tasks", room, nil, &body); err != nil {
		return ctl.ClassFull, false
	}
	best := pickCard(body.Tasks, agent)
	if best == nil {
		return ctl.ClassFull, false
	}
	return ClassOfTags(best.Tags), true
}

// ClassOfTags is the class a card's tags give it, on the hub and in a room's `atrium control` alike.
//
// A WORKER is tagged SubagentTag and not DirectorTag. Everything else is full:
// directors, the resident merger, and a session a human started, which carries no
// tags at all.
// A worker tagged ElevatedTag also gets the launch tools. See atrium_need.
func ClassOfTags(tags []string) (class ctl.Class) {
	if hasTag(tags, ElevatedTag) {
		defer func() {
			if class != ctl.ClassFull && class != ctl.ClassFullResident {
				class |= ctl.Elevated
			}
		}()
	}
	if hasTag(tags, ChatTag) {
		return ctl.ClassChat
	}
	if hasTag(tags, ItemTag) && hasTag(tags, SubagentTag) && !hasTag(tags, DirectorTag) {
		return ctl.ClassWorkerItem
	}
	if hasTag(tags, ReviewTag) && !hasTag(tags, DirectorTag) {
		return ctl.ClassWorkerReview
	}
	resident := hasTag(tags, ResidentTag) || hasTag(tags, DirectorTag) || hasTag(tags, "atrium:orchestrator")
	if hasTag(tags, SubagentTag) && !hasTag(tags, DirectorTag) {
		if resident {
			return ctl.ClassWorkerResident
		}
		return ctl.ClassWorker
	}
	if resident {
		return ctl.ClassFullResident
	}
	return ctl.ClassFull
}
