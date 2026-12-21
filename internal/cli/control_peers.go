package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/address"
	"github.com/dovholuknf/atrium/internal/base/seenhost"
	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/link"
	"github.com/dovholuknf/atrium/internal/link/ctl"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Working with the other agents on the board, as tools rather than as curl.
//
// Everything here already existed on the HTTP API and could be reached with a
// shell. That is not the same as being usable: an agent driving another agent
// through `curl` spends its attention on JSON quoting, on a shell that refuses
// redirection, and on remembering which port. What it should be spending
// attention on is what to say.
//
// THESE ARE ON THE CONTROL SERVER, not the daemon, and not because of the
// restart problem that once put a restart tool here. It is that a stdio MCP
// server is reachable from a session whether or not that session is on the
// board, whether or not it is supervised, and whether or not `atrium` is on
// the PATH. The last one is not hypothetical: the first time an agent was
// asked to answer a peer, it could not, because `atrium tell` was a command
// not found and nothing said so.
//
// WHAT THESE TOOLS ARE NOT. They are not a way to type into somebody else's
// terminal on a whim. `atrium_say` goes through the message endpoint, which
// types only where atrium owns the terminal and queues everywhere else, and
// a peer never gets to type.
// The tool inherits that and must keep inheriting it.

// peerTimeout bounds every call these tools make to the board.
//
// Short. All of them are local HTTP against a daemon on loopback, and the
// failure worth reporting quickly is "no daemon", not "a slow one".
const peerToolTimeout = 8 * time.Second

// addPeerTools registers the agent-to-agent surface on the control server.
func addPeerTools(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "atrium_peers",
		Description: "The other sessions on this board: what each is called, what it is doing, " +
			"where it is working, and how long it has been waiting.\n\n" +
			"Call this before saying anything to anybody. The handle is what `atrium_say` " +
			"takes, and a handle read off a card title rather than from here is usually wrong.\n\n" +
			"`rooms: true` adds the sessions on other rooms, asked of this room's hub. Their " +
			"handle is `name@room`, which `atrium_say` takes. A bare name always means this room.",
	}, peersHandler)

	mcp.AddTool(s, &mcp.Tool{
		Name: "atrium_say",
		Description: "Say something to another session on the board.\n\n" +
			"IMMEDIATE BY DEFAULT. Where atrium owns the terminal and the session is idle, the text is " +
			"typed in as soon as its input line is empty and no dialog is open, and the answer says " +
			"`terminal`. A session in the MIDDLE OF A TURN is not typed into if its runner queues a " +
			"line typed mid-turn (Claude Code does: it keeps the line in its own queued-message box " +
			"and reads it later). The message is QUEUED and the answer says `queued`: its hook hands " +
			"it to the model at the next tool call or at the end of its turn. A session inside ONE LONG " +
			"TOOL CALL makes no tool call, so it reads nothing until that call returns. Nothing is " +
			"interrupted, so a say is not how to stop a tool. `typed-queued` means a line was typed in " +
			"but sits unread in the runner's queued box. None of these is a reply: if you want one, ask " +
			"for it and then look, or wait to be told.\n\n" +
			"`when: \"done\"` waits for that session's turn to end instead, for something that " +
			"should not disturb it mid-thought.\n\n" +
			"Write one or two sentences. The receiver is told who you are and already knows how to " +
			"answer, so never add \"reply with atrium_say to X\". Ask outright if you want an answer.\n\n" +
			"Answer with an atrium tool if an answer is owed. Write nothing else: the human sees the tool call.\n\n" +
			"ANOTHER ROOM is `name@room` (or `alias@room`), carried by this room's hub. The " +
			"recipient sees you as `you@thisroom` and answers to that. `held` means the hub or " +
			"that room is not answering: it is kept here and sent when they are, for up to a " +
			"day. `unconfirmed` means it may or may not have arrived, so ask before sending it " +
			"again.\n\n" +
			"`kind` is `fyi` for news the receiver need not act on, or `needs` (the default) for " +
			"anything that wants an answer or an action. An `fyi` to a session that holds its notices, such as " +
			"the orchestrator, is typed when its turn ends, or at once if it is idle, and the answer says " +
			"`queued` with `when: \"done\"`. `queued` is not `held`: `held` is only for a hub or room that is not answering. " +
			"A launcher's fyi, such as 'stop, nothing else to do', asks for no reply and the worker owes none.\n\n" +
			"IF ANOTHER SESSION LAUNCHED YOU, END WITH `atrium_done` when the work is finished and " +
			"`atrium_blocked` when something stops you. That is the one message your launcher gets, so do " +
			"not say the same thing with this as well. A turn that ends without either is a silent stop: " +
			"nothing is typed into you, and your launcher is told you stopped without reporting.",
	}, sayHandler)

	link.AddEndTools(s, link.EndDoor{Report: endReport, Board: linkBoard})
	link.AddRoomGateTool(s, gateSet)
	link.AddRoomAskTool(s, askSet)
	link.AddRoomLinkTool(s, linkFor)

	mcp.AddTool(s, &mcp.Tool{
		Name: "atrium_ready",
		Description: "Say your handoff is written, when atrium's limit prompt asked for it and you have no shell to " +
			"write the file and run `atrium ready`.\n\n" +
			"Pass `handoff`: everything a fresh session needs to carry on, as markdown. Atrium writes it to the " +
			"handoff path the prompt named, stores it on your card, types /clear when this turn ends, then tells the " +
			"new session to read it. End your turn after the call.\n\n" +
			"Refused with a sentence when no context cycle is waiting on your card or the text is empty.",
	}, readyHandler)

	mcp.AddTool(s, &mcp.Tool{
		Name: "atrium_launch",
		Description: "Start a new agent in a directory, on its own card, supervised by atrium.\n\n" +
			"A REAL SESSION, not a subagent. It has its own conversation, its own permission " +
			"gate and its own card, it outlives the session that started it, and the human can " +
			"watch it, type into it or take it over. It is a colleague rather than a call.\n\n" +
			"LAUNCH WITH `repo` AND `branch`, NOT WITH A WORKTREE YOU MADE. Give `repo` (host/owner/repo, or an absolute path to a clone on the room) and optionally `branch` and `base`, and atrium makes the card's folder under the room's card root and adds the worktree there, so the room's work is in one place and its space is taken back when the card is culled. Leave out `repo` and `cwd` and the card still gets a folder of its own, only where it runs. `cwd` is for a directory that already exists and is not together with `repo`. A room can be set to refuse an agent launch whose `cwd` is outside its card root.\n\n" +
			"IT STARTS EMPTY. Unlike a subagent it inherits nothing of your conversation, " +
			"which is the point as often as it is the cost: hand it what it needs and it is " +
			"not carrying three hours of unrelated debugging. Use `brief` for that. It is " +
			"written to a file the session reads first and can re-read, so it survives " +
			"compaction and is still there when a human takes the card over. Put in it what " +
			"you would tell a colleague joining: what the job is, what has been tried, what " +
			"the constraints are, and what NOT to do.\n\n" +
			"Its permission requests go to the HUMAN, on their board, so an agent started here " +
			"and left alone stops at the first gated command. Say who asked for it and why, " +
			"because whoever finds the card later will want to know.\n\n" +
			"`lean_agents` and `lean_skills` start a LEAN claude worker (no user CLAUDE.md, memory or " +
			"other agents and skills). The worker gets no Agent tool, never a hidden subagent: each named " +
			"agent in ~/.claude/agents (no .md) is a definition it runs by launching a card with that text as " +
			"the brief, and it does short checks itself. Named skills in ~/.claude/skills keep the Skill tool. " +
			"A name with no file, or a runner that is not " +
			"claude, refuses the launch. The card keeps the lists.\n\n" +
			"`superlean: true` starts the worker below lean: only Read, Edit, Write, Grep, Glob, Bash, PowerShell and " +
			"ToolSearch, no mercurius, and a one paragraph worker prompt. For a bounded change. Claude only.\n\n" +
			"`room` launches on ANOTHER ROOM, through this room's hub: `cwd` is then a path on that " +
			"room's machine, `brief` is written there and not here, and the worker's reports and " +
			"notices still reach you. An unknown room is refused with the rooms the hub knows, and one " +
			"that is not answering is refused and not held, so launch again when it is. A launch that " +
			"may have started is `unconfirmed`: look at `atrium_peers` with `rooms` before launching " +
			"again. Needs a hub that knows launching on another room.\n\n" +
			"CLOSE WHEN DONE OR LEFT OPEN is the one choice to make. `close_when_done: true` is parallel work that ends in a merge or a report: atrium exits its runner once its branch merges or a few seconds after its final `atrium_done`, and `atrium_say` with `wake: true` resumes it for another round. For an investigation, a long conversation, or anything the human said to leave open, pass `stay_open: true` instead. A launch that says neither is refused: the end of a card's life is never left to a default. A worker whose branch merged into claude/main is closed by atrium on its own either way, unless it is held, tagged atrium:keep-open or atrium:investigation, or has uncommitted changes.\n\n" +
			"Returns the card id. Use it with `atrium task`, `atrium_say` and `atrium_exit`.",
	}, launchHandler)

	mcp.AddTool(s, &mcp.Tool{
		Name: "atrium_exit",
		Description: "Ask a session to finish and leave.\n\n" +
			"ASKED, not killed. Atrium sends the exit keys its harness is configured with, so " +
			"the runner shuts itself down and writes whatever it writes on the way out. Its " +
			"card and its whole history stay on the board.\n\n" +
			"Say something first if the work is not finished. A session asked to leave mid-task " +
			"leaves mid-task.\n\n" +
			"`mode: \"park\"` or `mode: \"pause\"` is for when you are asked to PARK or PAUSE a card: use it, not " +
			"exit, because an exited card ends done and cannot be parked after. Park puts it to sleep so it shows " +
			"dormant, and works on a card that already exited. Pause stops it until it is resumed. Same rule as " +
			"exit: yourself or a card you launched, `force` for another.\n\n" +
			"A card on ANOTHER ROOM is `name@room`, `alias@room` or `room~id`, as `atrium_say` " +
			"takes it, asked of this room's hub.",
	}, exitHandler)
}

// ── talking to the board ────────────────────────────────────────────────────

// board finds the running daemon, or says why it cannot.
//
// The address comes from the file the daemon writes rather than from a
// constant, because a daemon on another port is a real arrangement and the
// tools should follow it rather than guess the default and fail obscurely.
func board() (string, error) {
	loc, err := readLocation()
	if err != nil || strings.TrimSpace(loc.Board) == "" {
		return "", fmt.Errorf("no daemon is running, or none has recorded an address. " +
			"run atrium status")
	}
	return strings.TrimRight(loc.Board, "/"), nil
}

// ask does one request against the board and decodes the answer.
//
// The BODY of a failure is returned, not just the status. Every refusal in
// this API is a sentence written to be read by whoever caused it, and
// flattening those into "400 Bad Request" throws away the only useful part.
func ask(ctx context.Context, method, path string, body any, out any) error {
	return askFor(ctx, peerToolTimeout, method, path, body, out)
}

// askFor is ask with its own bound, for a call that waits on more than this room.
func askFor(ctx context.Context, wait time.Duration, method, path string, body any, out any) error {
	base, err := board()
	if err != nil {
		return err
	}
	var rdr *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	res, err := (&http.Client{Timeout: wait}).Do(req)
	if err != nil {
		return fmt.Errorf("could not reach the board at %s: %w", base, err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(res.Body).Decode(&e)
		if strings.TrimSpace(e.Error) != "" {
			return &peerToolErr{code: res.StatusCode, msg: e.Error}
		}
		return &peerToolErr{code: res.StatusCode, msg: "the board answered " + res.Status, bare: true}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// peerToolErr is a refusal from the board with its status kept. `bare` is an
// answer with no sentence, which is how a room older than an endpoint says it
// does not have one.
type peerToolErr struct {
	code int
	msg  string
	bare bool
}

func (e *peerToolErr) Error() string { return e.msg }

// HTTPStatus is what the room answered, for a caller that reads a 404 as "no such thing".
func (e *peerToolErr) HTTPStatus() int { return e.code }

// Bare is whether the answer carried no sentence: a route that is not there rather than a thing that is not.
func (e *peerToolErr) Bare() bool { return e.bare }

// olderRoom is whether an error is the room not having the endpoint at all.
func olderRoom(err error) bool {
	var pe *peerToolErr
	return errors.As(err, &pe) && pe.code == http.StatusNotFound && pe.bare
}

// card is the part of a task these tools report. The board's own shape is much
// larger and most of it is for drawing.
type card struct {
	ID       string `json:"id"`
	Title    string `json:"display_title"`
	Wire     string `json:"wire_name"`
	Alias    string `json:"alias"`
	Created  string `json:"created_at"`
	Status   string `json:"status"`
	Worktree string `json:"worktree"`
	Runner   string `json:"runner"`
	Why      string `json:"why"`
	Idle     int    `json:"idle_seconds"`
	Wait     int    `json:"wait_seconds"`
	Superv   bool   `json:"supervised"`
	// LaunchReplay: the room answered a launch with the card an earlier attempt filed under the same key.
	LaunchReplay bool `json:"launch_replay"`
	// What the room says the launch applied. Empty from a room older than
	// launch options, which is how launchHandler notices.
	Model         string   `json:"model"`
	Effort        string   `json:"effort"`
	LaunchArgs    []string `json:"launch_args"`
	LaunchEnvKeys []string `json:"launch_env_keys"`
	Tags          []string `json:"tags"`
	Activity      struct {
		What string `json:"what"`
	} `json:"activity"`
	Seen *ctl.Seen `json:"seen,omitempty"`
}

// ── peers ───────────────────────────────────────────────────────────────────

type PeersInput struct {
	// All includes cards with no session on them. Off by default: the question
	// this tool answers is who can be spoken to.
	All bool `json:"all,omitempty" jsonschema:"include cards that have no running session"`
	// Rooms adds the sessions on other rooms, through this room's hub.
	Rooms bool `json:"rooms,omitempty" jsonschema:"also list sessions on other rooms. their handles are name@room, which atrium_say takes"`
}

type Peer struct {
	Handle string `json:"handle"`
	// Room is set on a peer from another room, whose handle is `name@room`.
	Room string `json:"room,omitempty"`
	// Alias is the short name the operator gave it, accepted in place of the
	// handle.
	Alias  string `json:"alias,omitempty"`
	Card   string `json:"card"`
	Title  string `json:"title,omitempty"`
	Status string `json:"status"`
	Doing  string `json:"doing,omitempty"`
	Where  string `json:"where,omitempty"`
	// Waiting is how long it has wanted somebody, in seconds. The one number
	// worth acting on: a peer that has been waiting an hour is a peer nobody
	// answered.
	Waiting int `json:"waiting_seconds,omitempty"`
	// Owned is whether atrium holds this session's terminal, which decides
	// whether a message is typed or queued.
	Owned bool `json:"atrium_owns_terminal"`
	// Everywhere marks a card that is listed because it carries atrium:everywhere.
	Everywhere bool `json:"everywhere,omitempty"`
}

type PeersOutput struct {
	// Me is this session's own handle, when it has one. It is what a peer has
	// to be told in order to answer, and an agent has no other way to learn it.
	Me    string `json:"me,omitempty"`
	Peers []Peer `json:"peers"`
	Note  string `json:"note,omitempty"`
}

func peersHandler(ctx context.Context, _ *mcp.CallToolRequest, in PeersInput) (
	*mcp.CallToolResult, PeersOutput, error) {

	out := PeersOutput{Peers: []Peer{}}
	// The environment names this session, which is how a runner learns its own
	// handle. Absent when the caller is not one of atrium's runners, which is a
	// perfectly ordinary way to use these tools and not an error.
	out.Me = strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))

	var body struct {
		Tasks []card `json:"tasks"`
	}
	if err := ask(ctx, http.MethodGet, "/v1/tasks", nil, &body); err != nil {
		return nil, out, err
	}
	for _, t := range body.Tasks {
		if t.Wire == out.Me && out.Me != "" {
			continue
		}
		// A card with no session is a place, not somebody to talk to. Kept out
		// unless asked for, because the list is long and the useful part of it
		// is short.
		live := t.Status != "done" && t.Status != "dead" && t.Status != "paused"
		if !in.All && !live {
			continue
		}
		out.Peers = append(out.Peers, Peer{
			Handle: t.Wire, Alias: t.Alias, Card: t.ID, Title: t.Title, Status: t.Status,
			Doing: t.Activity.What, Where: t.Worktree,
			Waiting: t.Wait, Owned: t.Superv,
		})
	}
	if in.Rooms {
		var more struct {
			Peers []Peer `json:"peers"`
			Note  string `json:"note"`
		}
		switch err := ask(ctx, http.MethodGet, peersRoomsPath(in.All), nil, &more); {
		case olderRoom(err):
			out.Note = "this room is older than cross-room say, so it cannot list other rooms."
		case err != nil:
			out.Note = "other rooms could not be listed: " + err.Error()
		default:
			out.Peers = append(out.Peers, more.Peers...)
			if more.Note != "" {
				out.Note = more.Note
			}
		}
	}
	if !in.Rooms {
		// THE CARDS TAGGED atrium:everywhere on other rooms, after this room's own.
		// A room or a hub that predates them leaves the list as it is, and a hub
		// that is not answering says so.
		var more struct {
			Peers []Peer `json:"peers"`
		}
		switch err := ask(ctx, http.MethodGet, "/v1/peers/rooms?everywhere=1", nil, &more); {
		case olderRoom(err):
		case err != nil:
			out.Note = "cards on other rooms were not listed: " + err.Error()
		default:
			out.Peers = append(out.Peers, more.Peers...)
		}
	}
	if out.Me == "" {
		out.Note = "this session is not on the board, so it has no handle. a peer cannot " +
			"answer you: ask it to leave its reply somewhere you can read instead."
	}
	return nil, out, nil
}

// ── say ─────────────────────────────────────────────────────────────────────

type SayInput struct {
	// To is a handle from atrium_peers, or a card id. Both are accepted
	// because both are things the caller has in hand, and refusing the one it
	// happens to be holding is a puzzle rather than a rule.
	To string `json:"to" jsonschema:"the handle, alias or card id to say it to"`
	// Text is what to say, as one agent to another.
	Text string `json:"text" jsonschema:"what to say, as one agent to another. the recipient is told who you are automatically, so do not announce yourself"`
	// When is `immediate` (the default) or `done`. See internal/daemon/saywhen.go.
	When string `json:"when,omitempty" jsonschema:"immediate (the default): typed as soon as the line is empty, or carried by a hook at its next tool call when it is mid-turn. done: wait for that session's turn to end"`
	// Reply marks the say as needing an answer, so it shows as owed on the receiving card.
	Reply bool `json:"reply,omitempty" jsonschema:"true when you need an answer, not just a delivery. it shows as owed on that session until it says something back"`
	// Wake resumes a parked card so this reaches it. Without it a say to a parked card is refused.
	Wake bool `json:"wake,omitempty" jsonschema:"true to resume a PARKED session (idle, no process) and deliver this. it costs a cold start, so leave it off unless the message is worth it. a launcher need not pass it for its own worker, parked or finished, unless kind is fyi. without it a say to a parked session is refused and nothing is queued. a card on another room, named as name@room or reached by a bare name on every room, is resumed there too. a room that is not attached refuses it, and nothing is held"`
	// Kind is `fyi` or `needs`. See internal/daemon/fyi.go.
	Kind string `json:"kind,omitempty" jsonschema:"needs (the default): wants an answer or an action. fyi: news the receiver need not act on, which a receiver that holds its notices is typed at the end of its turn instead of mid-turn"`
	// Force types now when the typing gate cannot read the line. See internal/daemon/forcesay.go.
	Force bool `json:"force,omitempty" jsonschema:"true to type it NOW when the gate holds it only because it cannot READ that session's line, as after a room restart. allowed to the operator and to the target's launcher, on this room or another, refused for any other session. never typed past a line atrium knows is part written, or a key pressed in the last two seconds, and refused with the reason (never queued) while a dialog or a new-context cycle owns the terminal"`
}

type SayOutput struct {
	// Say is this say's id, for looking it up afterwards through `atrium task --says`.
	Say string `json:"say,omitempty"`
	// Via is how the name resolved: handle, alias or card.
	Via string `json:"via,omitempty"`
	// Delivered is `terminal`, `queued` or `typed-queued`. Different promises, and the
	// caller has to know which one was made: typed into an idle runner has landed, queued
	// has not and will not until that session next reaches a hook, and typed-queued is in
	// the runner's own queued box and not read yet.
	Delivered string `json:"delivered"`
	To        string `json:"to"`
	// ToCard is the RECIPIENT's card id, never yours. It was `card`. See the
	// hub's sayOutput.
	ToCard string `json:"to_card"`
	When   string `json:"when,omitempty"`
	Note   string `json:"note,omitempty"`
}

func sayHandler(ctx context.Context, _ *mcp.CallToolRequest, in SayInput) (
	*mcp.CallToolResult, SayOutput, error) {

	out := SayOutput{}
	if strings.TrimSpace(in.Text) == "" {
		return nil, out, fmt.Errorf("nothing to say")
	}
	// WHO IS SAYING IT, from the environment the room launched this session
	// with. It used to send nobody, which the room reads as the operator, so a
	// peer's words were typed as though the human had typed them.
	me := strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))
	body := map[string]any{"text": in.Text, "from": me, "to": in.To}
	if w := strings.TrimSpace(in.When); w != "" {
		body["when"] = w
	}
	if in.Reply {
		body["reply"] = true
	}
	if in.Wake {
		body["wake"] = true
	}
	if in.Force {
		body["force"] = true
	}
	if k := strings.TrimSpace(in.Kind); k != "" {
		body["kind"] = k
	}

	// BY ADDRESS, so `name@room` reaches another room through this room's link
	// to its hub. See internal/daemon/relay.go.
	var res struct {
		Delivered string `json:"delivered"`
		To        string `json:"to"`
		Card      string `json:"card"`
		When      string `json:"when"`
		Warning   string `json:"warning"`
		Note      string `json:"note"`
		Say       string `json:"say"`
		Via       string `json:"via"`
	}
	err := ask(ctx, http.MethodPost, "/v1/say", body, &res)
	if olderRoom(err) {
		// A ROOM OLDER THAN THIS BINARY. A bare name takes the old way, now
		// with the sender. Another room cannot be reached from it at all.
		name, room, perr := address.SplitAddress(in.To)
		if perr != nil {
			return nil, out, perr
		}
		if room != "" && !strings.EqualFold(room, strings.TrimSpace(cardEnv(ctx, "ATRIUM_ROOM"))) {
			return nil, out, fmt.Errorf("this room is older than cross-room say, so it cannot reach %s", in.To)
		}
		return sayByCard(ctx, name, me, in.Text, in.When)
	}
	if err != nil {
		return nil, out, err
	}
	out.Delivered, out.To, out.ToCard, out.When = res.Delivered, res.To, res.Card, res.When
	out.Say, out.Via = res.Say, res.Via
	if res.Note != "" {
		out.Note = res.Note
	}
	if res.Warning != "" {
		out.Note = res.Warning
	}
	if out.Note != "" {
		return nil, out, nil
	}
	return nil, sayNote(out), nil
}

// sayByCard is the old way: the card's own message endpoint.
func sayByCard(ctx context.Context, to, from, text, when string) (*mcp.CallToolResult, SayOutput, error) {
	out := SayOutput{}
	id, handle, err := resolvePeer(ctx, to)
	if err != nil {
		return nil, out, err
	}
	out.To, out.ToCard = handle, id
	var res struct {
		Delivered string `json:"delivered"`
		When      string `json:"when"`
	}
	body := map[string]string{"text": text, "from": from}
	if w := strings.TrimSpace(when); w != "" {
		body["when"] = w
	}
	if err := ask(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/message",
		body, &res); err != nil {
		return nil, out, err
	}
	out.Delivered, out.When = res.Delivered, res.When
	return nil, sayNote(out), nil
}

// sayNote is what a sender reads next, by what was promised.
func sayNote(out SayOutput) SayOutput {
	res := out
	switch {
	case res.Delivered == "held":
		out.Note = "the hub or that room is not answering. held on this room and sent when it answers, " +
			"for up to 24 hours."
	case res.Delivered == "unconfirmed":
		out.Note = "it may or may not have arrived. ask before sending it again."
	case res.Delivered == "queued" && res.When == "done":
		out.Note = "queued until that session's turn ends. it is typed in then, or carried by " +
			"its Stop hook."
	case res.Delivered == "typed-queued":
		out.Note = "typed in, and not read yet: it is in that session's queued-message box. it reads the " +
			"box at its next step, which for a long tool call is when the call returns."
	case res.Delivered == "queued":
		out.Note = "queued, not typed. it arrives at that session's next tool call or the end of its " +
			"turn, or is typed in when it is idle and its line is clear. a long tool call delays it."
	}
	return out
}

// resolvePeer turns a handle or a card id into both.
//
// Handles are matched first and exactly. A card id is a ULID and a handle is a
// name somebody chose, so the two cannot collide, and trying the name first
// means a caller that pasted a handle never gets an obscure 404 from an
// endpoint that wanted an id.
func resolvePeer(ctx context.Context, who string) (id, handle string, err error) {
	who = strings.TrimSpace(who)
	if who == "" {
		return "", "", fmt.Errorf("say who to")
	}
	var body struct {
		Tasks []card `json:"tasks"`
	}
	if err := ask(ctx, http.MethodGet, "/v1/tasks", nil, &body); err != nil {
		return "", "", err
	}
	for _, t := range body.Tasks {
		if t.Wire == who || t.ID == who {
			return t.ID, t.Wire, nil
		}
	}
	// Then an alias, a live card before a done one and the newest first, the way
	// the room resolves one. A dead card no longer answers. See
	// internal/store/alias.go.
	if a := strings.ToLower(strings.TrimPrefix(who, "@")); a != "" {
		var best *card
		for i := range body.Tasks {
			t := &body.Tasks[i]
			if t.Alias != a || t.Status == "dead" {
				continue
			}
			// Live before done, then newest: the room's own order.
			if best == nil || aliasBeats(t.Status, t.Created, best.Status, best.Created) {
				best = t
			}
		}
		if best != nil {
			return best.ID, best.Wire, nil
		}
	}
	// The list of ones that would have worked, which is the whole of the fix
	// for a wrong handle and is otherwise another tool call away.
	names := make([]string, 0, len(body.Tasks))
	for _, t := range body.Tasks {
		if t.Status == "done" || t.Status == "dead" {
			continue
		}
		if t.Alias != "" {
			names = append(names, t.Wire+" (@"+t.Alias+")")
			continue
		}
		names = append(names, t.Wire)
	}
	if len(names) == 0 {
		return "", "", fmt.Errorf("no session called %q, and nothing else is running either", who)
	}
	return "", "", fmt.Errorf("no session called %q. these would have worked: %s",
		who, strings.Join(names, ", "))
}

// ── launch ──────────────────────────────────────────────────────────────────

type LaunchInput struct {
	// Lifetime is not a parameter: close_when_done sets it to `work`.
	Lifetime string `json:"-"`
	Cwd      string `json:"cwd,omitempty" jsonschema:"a directory you made to run in. it has to exist already. leave it out and atrium makes the card's own folder under the room's card root (with a worktree when you name repo). not together with repo"`
	Repo     string `json:"repo,omitempty" jsonschema:"the repository to work in, as host/owner/repo (cloned from the hub when the room has no clone yet) or an absolute path to a clone on the room. atrium makes the card's home under its card root and adds a git worktree there as the card's directory. use this instead of making a worktree yourself. not together with cwd"`
	Branch   string `json:"branch,omitempty" jsonschema:"the branch for the worktree that repo makes. made from base when it does not exist. default claude/<title>"`
	Base     string `json:"base,omitempty" jsonschema:"where a new branch starts. default the clone's claude/main, else its default branch"`
	Home     bool   `json:"-"`
	Title    string `json:"title,omitempty" jsonschema:"what to call the card"`
	Why      string `json:"why,omitempty" jsonschema:"what this is for, read back later"`
	// Prompt is the first thing the new session is told.
	Prompt string `json:"prompt,omitempty" jsonschema:"the first instruction it gets"`
	// Brief is everything the new session needs to know before that.
	//
	// WRITTEN TO A FILE, not passed on the command line, and that is the whole
	// difference between this and a long prompt. A prompt is said once: it is
	// at the top of a conversation, it is the first thing to fall out of a
	// compaction, and it cannot be consulted afterwards. A file in the working
	// directory can be re-read at any point, survives compaction, is there when
	// somebody takes the session over, and is still there tomorrow when the
	// card is picked back up.
	//
	// It goes into `BRIEF.md` and the runner is told to read it. Not
	// `CLAUDE.md`, deliberately: that file is loaded into every session in that
	// directory forever, including ones nobody meant to brief, and writing one
	// on somebody's behalf is a decision with no expiry.
	Brief string `json:"brief,omitempty" jsonschema:"context to hand the new session. written to BRIEF.md in its directory and read before it starts, so it survives compaction and can be re-read"`
	// Runner names a configured harness. Empty means the room's default.
	Runner string   `json:"runner,omitempty" jsonschema:"which configured runner to start. default is claude when the room has it, else the first runner it finds"`
	Tags   []string `json:"tags,omitempty" jsonschema:"a pile or topic shared by many cards, like pr, zendesk or a repo name such as ziti-sdk-c. not an item id (pass item), not a ticket number, not a role"`
	// Resident marks a long-lived card. See link.ResidentTag.
	Resident      bool `json:"resident,omitempty" jsonschema:"a long-lived card: atrium_done and atrium_blocked report a task and leave it open, and it is never exited or culled for a done"`
	CloseWhenDone bool `json:"close_when_done,omitempty" jsonschema:"PARALLEL WORK that ends when its branch merges: once the branch is merged to claude/main atrium exits the runner, and also a few seconds after the worker's own final atrium_done, so a finished worker never holds a launch slot. a blocked worker keeps running, and the card and worktree stay. a card with no repo closes when it reports done. leave it out for an investigation, a long conversation or anything the human said to leave open"`
	StayOpen      bool `json:"stay_open,omitempty" jsonschema:"the other answer to what happens when the work ends: it STAYS OPEN, an investigation or a long conversation the human will end. atrium never closes it, even when its branch merges. a launch from an agent must say this or close_when_done: true, or it is refused"`
	TopLevel      bool `json:"top_level,omitempty" jsonschema:"show the card on the board as its own top-level row instead of nested under you. its reports and notices still reach you"`
	// Item names the backlog item the worker works on. See link.WorkTagPrefix.
	Item string `json:"item,omitempty" jsonschema:"a strong suggestion: pass an item, leave it out only for a one-off. the backlog item this worker works on, by id (like f-new-thing), or new:<title> to file one under your department (general when you have none) as you launch, or rerun:<id> to launch again on an item that already has a result. work is named in the backlog, so find the id with atrium_backlog list. a launch with no item proceeds, and the reply says none was attached"`
	// Isolated starts the worker as an isolated item. See link.ItemTag.
	ItemOwner string `json:"item_owner,omitempty" jsonschema:"with isolated: who owns the item and hears when it is blocked or finished. empty is you, the creating session. orchestrator or director is whoever holds that role when it ends. human is the person at the board, and no session is told. tester is refused, it has several holders"`
	Isolated  bool   `json:"isolated,omitempty" jsonschema:"start the worker ISOLATED: a task whose only routing is to tell whoever wanted it when it is done. its ending lines never mention a launcher, its opening prompt comes from atrium, it has no atrium_say or atrium_peers, and atrium refuses any say from it. leave it out for an ordinary worker, which is unchanged"`
	// The launch options, as the hub's atrium_launch takes them. See
	// docs/runtime/launch-options-design.md.
	Model  string            `json:"model,omitempty" jsonschema:"which model the runner starts on, in the shape its runner row declares. not checked against any list. empty is the runner's default"`
	Effort string            `json:"effort,omitempty" jsonschema:"thinking effort, in the shape its runner row declares. not checked. empty is the runner's default"`
	Args   []string          `json:"args,omitempty" jsonschema:"extra command-line arguments for the runner, used as given. shown on the card, so keep secrets out"`
	Env    map[string]string `json:"env,omitempty" jsonschema:"extra environment for the runner, used as given. the card shows the names only"`
	// LeanAgents, as the hub's atrium_launch takes it. The stdio server has no
	// `lean` field, so this is the only way to a lean launch from here.
	LeanAgents []string `json:"lean_agents,omitempty" jsonschema:"agents a lean claude worker may run, by name: the files in the operator's ~/.claude/agents on the room, without .md. it gets NO Agent tool, never a hidden subagent. it gets each definition's path and runs one by launching a card with that text as the brief, so it shows on the board and in history. a name with no file refuses the launch. implies lean. claude only. the card keeps the list"`
	LeanSkills []string `json:"lean_skills,omitempty" jsonschema:"skills a lean claude worker can use, by name: the directories in the operator's ~/.claude/skills on the room. it keeps the Skill tool and ONLY these. a name with no directory refuses the launch. implies lean. claude only. the card keeps the list"`
	// Superlean, as the hub's atrium_launch takes it. Passed as the kit is.
	Superlean bool `json:"superlean,omitempty" jsonschema:"start a claude worker SUPERLEAN: lean, and also only the tools Read, Edit, Write, Grep, Glob, Bash, PowerShell and ToolSearch, no mercurius, and a one paragraph worker prompt. for a bounded change: edit files, run a command, commit, report. claude only, never an interview. default false"`
	Chat      bool `json:"chat,omitempty" jsonschema:"start a claude CHAT: lean, with no tools at all and only atrium_need from atrium-control, and a one paragraph prompt that says so. it asks you for a tool when it needs one, and atrium_need adds it and restarts it on the same conversation. implies superlean. claude only, never an interview. default false"`
	// Room launches on another room, as the hub's atrium_launch does.
	Room string `json:"room,omitempty" jsonschema:"launch on this room instead of your own. cwd is then a path on that room's machine and brief is written there. its reports and notices still reach you, as your-handle@your-room"`
	// Scratch, Lean, MCP and Theme are the hub's atrium_launch fields of the same name, for a launch on this room.
	Scratch bool     `json:"scratch,omitempty" jsonschema:"start in a directory that is not a git checkout on a claude/* branch. without this such a launch is refused, because what an agent writes there is not kept in git. say it only for throwaway work"`
	Lean    *bool    `json:"lean,omitempty" jsonschema:"start a claude worker lean: no user CLAUDE.md, memory, skills or agents, only its brief, the repo, atrium's hooks and the atrium-control and mercurius MCP servers. false starts it with the operator's whole setup"`
	MCP     []string `json:"mcp,omitempty" jsonschema:"extra MCP servers a lean worker keeps beside atrium-control and mercurius, by name from the runner's MCP config"`
	Theme   string   `json:"theme,omitempty" jsonschema:"the terminal palette to come up in. empty lets the board colour it from the repo"`
	Needs   []string `json:"needs,omitempty" jsonschema:"capability ids the room must pass, like ssh:agentwsl, or hardware: gpu, gpu:cuda, gpu:rocm, gpu:metal, vram>=12g, ram>=32g, disk>=100g (free), cores>=8. the launch goes only to a room where every one passes, newer than 24h, and is refused with each room's reason when none does. see atrium capabilities"`
}

type LaunchOutput struct {
	Card   string `json:"card"`
	Handle string `json:"handle"`
	Title  string `json:"title,omitempty"`
	Status string `json:"status"`
	Watch  string `json:"watch,omitempty"`
	// Brief is where the briefing was written, when there was one. Returned so
	// the caller can add to it later, which is the ordinary case: a peer that
	// turns out to need one more fact should be given it in the file it
	// already reads rather than only in a message it will forget.
	Brief string `json:"brief,omitempty"`
	Note  string `json:"note,omitempty"`
	// What the room ran it with, so a caller sees that the model it asked for took.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// briefFile is what a briefing is called in the new session's directory.
//
// One fixed name so that a second launch into the same directory replaces the
// briefing rather than littering it with dated copies nobody reads. A stale
// brief is worse than a missing one: the session believes it.
const briefFile = "BRIEF.md"

// writeBrief puts the briefing where the new session will find it.
//
// Overwrites. See `briefFile`. The path is returned rather than assumed by the
// caller, because the directory is the caller's and this is the only thing
// that knows what was written into it.
func writeBrief(cwd, brief string) (string, error) {
	dir := strings.TrimSpace(cwd)
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("%s is not there. atrium does not create the directory: "+
			"make it first, then launch into it", dir)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is a file, not a directory", dir)
	}
	path := filepath.Join(dir, briefFile)
	body := brief
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		return "", fmt.Errorf("could not write the briefing to %s: %w", path, err)
	}
	return filepath.ToSlash(path), nil
}

// briefPrompt puts the instruction to read the briefing ahead of the task.
//
// AHEAD, because the order is what makes it work: a session that reads the
// task first starts answering it, and the briefing arrives as correction. The
// task still has to be in the prompt rather than only in the file, or the
// session reads a briefing and sits there waiting to be told what to do with
// it.
func briefPrompt(prompt string) string { return daemon.BriefPrompt(briefFile, prompt) }

func launchHandler(ctx context.Context, _ *mcp.CallToolRequest, in LaunchInput) (
	*mcp.CallToolResult, LaunchOutput, error) {

	out := LaunchOutput{}
	if why := ctl.EndOfLifeRefusal(cardEnv(ctx, "ATRIUM_AGENT_NAME"), in.CloseWhenDone, in.StayOpen, in.Resident, in.Tags); why != "" {
		return nil, out, &ctl.RefusedError{Msg: why}
	}
	if in.CloseWhenDone {
		in.Lifetime = link.LifetimeWork
	}
	if in.StayOpen {
		in.Tags = append(append([]string{}, in.Tags...), "atrium:keep-open")
	}
	atriumHome := strings.TrimSpace(in.Cwd) == ""
	in.Home = atriumHome && strings.TrimSpace(in.Repo) == ""
	if !atriumHome && strings.TrimSpace(in.Repo) != "" {
		return nil, out, fmt.Errorf("pass cwd for a directory you made, or repo for one atrium makes, not both")
	}
	harness := strings.TrimSpace(in.Runner)
	// A LAUNCH SHOULD NAME AN ITEM but need not, resolved before a briefing is written or anything is posted. The attachment is the tag
	// `atrium:item:<id>`, which the room and the hub both read, so the cross-room road needs no new field.
	workID, filedNote, err := resolveLaunchItem(ctx, in.Item, in.Tags)
	if err != nil {
		return nil, out, err
	}
	in.Tags = link.WithWorkTag(in.Tags, workID)
	if in.TopLevel {
		in.Tags = append(in.Tags, link.TopLevelTag)
	}
	if s, _ := link.ParseItemSpec(in.Item); s.Rerun {
		in.Tags = append(in.Tags, link.RerunTag)
	}
	if len(in.Needs) > 0 {
		placed, err := placeByNeeds(ctx, in)
		if err != nil {
			return nil, out, err
		}
		in.Room = placed
	}
	// ANOTHER ROOM goes through this room's hub and touches nothing on this disk: no
	// briefing written here and no directory looked at. This room's own name is the
	// path below, untouched.
	if r := strings.TrimSpace(in.Room); r != "" {
		if done, o, err := launchAcrossRoom(ctx, in, harness, r); done {
			return nil, o, err
		}
	}

	// The briefing lands BEFORE the runner starts, or it is not a briefing.
	// A session told to read a file that is not there yet reads nothing and
	// reports that it read nothing, which is worse than no briefing at all
	// because it looks like the file was empty.
	prompt := strings.TrimSpace(in.Prompt)
	homeBrief := ""
	if brief := strings.TrimSpace(in.Brief); brief != "" || workID != "" {
		// THE ITEM'S STEP LINES AND FOLDER GO FIRST (item lifecycle L8). A hub that cannot answer costs the header only.
		if workID != "" {
			brief = link.WithItemBrief(brief, link.ItemBrief(ctx, roomHubCall(strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))), workID))
		}
		if atriumHome {
			homeBrief = brief
		} else {
			path, err := writeBrief(in.Cwd, brief)
			if err != nil {
				return nil, out, err
			}
			if in.Isolated && in.Superlean {
				prompt = daemon.SuperleanItemBriefPrompt(briefFile, prompt)
			} else if in.Isolated {
				prompt = daemon.ItemBriefPrompt(briefFile, prompt)
			} else if in.Resident {
				prompt = daemon.ResidentBriefPrompt(briefFile, prompt)
			} else {
				prompt = briefPrompt(prompt)
			}
			out.Brief = path
		}
	}
	// THE SAME LINEAGE THE HUB'S atrium_launch RECORDS, for the parts that are this room's: who
	// launched it, the origin marker, the worker marker and the report line. Without them the room
	// filed every stdio launch as the board's own dialog (`@human`), so the worker had no launcher
	// and its reports and notices reached nobody. The hub's launch cap stays the hub's.
	me := strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))
	callerTags := in.Tags
	if in.Resident {
		callerTags = append(append([]string{}, in.Tags...), link.ResidentTag)
	}
	tags := link.WithWorkTag(link.WithLauncherDept(link.AgentLaunchTags(callerTags), myTags(ctx, me)), workID)
	req := map[string]any{
		"harness": harness, "cwd": in.Cwd, "title": in.Title,
		"why": in.Why, "prompt": link.WithReportLine(prompt, in.Resident),
		"tags":  tags,
		"model": in.Model, "effort": in.Effort, "args": in.Args, "env": in.Env,
		"lean_agents": in.LeanAgents, "lean_skills": in.LeanSkills, "lifetime": in.Lifetime,
	}
	if in.Superlean {
		req["superlean"] = true
	}
	if in.Chat {
		req["chat"] = true
	}
	if in.Scratch {
		req["scratch"] = true
	}
	if in.Lean != nil {
		req["lean"] = *in.Lean
	}
	if len(in.MCP) > 0 {
		req["mcp"] = in.MCP
	}
	if t := strings.TrimSpace(in.Theme); t != "" {
		req["theme"] = t
	}
	if atriumHome {
		delete(req, "cwd")
		for k, v := range map[string]string{"repo": in.Repo, "branch": in.Branch, "base": in.Base} {
			if v = strings.TrimSpace(v); v != "" {
				req[k] = v
			}
		}
		if in.Home {
			req["home"] = true
		}
		if homeBrief != "" {
			req["brief"] = homeBrief
		}
	}
	if in.Isolated {
		req["tags"] = append(tags, link.ItemTag)
		if o := strings.TrimSpace(in.ItemOwner); o != "" {
			req["tags"] = append(req["tags"].([]string), link.ItemOwnerTag+o)
		}
		req["prompt"] = link.WithItemReportLine(prompt)
		if in.Superlean {
			req["prompt"] = link.WithSuperleanItemReportLine(prompt)
		}
		req["item"] = true
	}
	// A hand-run session has no name to attribute a launch to, and is left unattributed rather
	// than filed under a blank one.
	if me != "" {
		req["spawned_by"] = me
	}
	var t card
	keyDir := in.Cwd
	if atriumHome {
		keyDir = in.Repo + "|" + in.Branch + "|" + in.Title
	}
	recovered, err := postLaunch(ctx, keyDir, req, &t)
	if err != nil {
		return nil, out, err
	}
	out.Card, out.Handle, out.Title, out.Status = t.ID, t.Wire, t.Title, t.Status
	if base, err := board(); err == nil {
		// Where the human looks. Worth returning rather than leaving them to
		// assemble it, because the fragment form is not guessable.
		var seen struct {
			Base string `json:"base"`
		}
		if ask(ctx, http.MethodGet, "/v1/human-base", nil, &seen) == nil && seen.Base != "" {
			base = seen.Base
		}
		out.Watch = link.TerminalURL(seenhost.Loopback(base), strings.TrimSpace(cardEnv(ctx, "ATRIUM_ROOM")), t.Wire, t.ID)
	}
	out.Note = "started. its permission requests go to the human on their board, so it will " +
		"stop at the first gated command unless somebody is watching."
	if recovered {
		out.Note = link.LaunchRecoveredNote
	}
	out.Model, out.Effort = t.Model, t.Effort
	// A room older than launch options drops the fields without a word.
	missed := link.LaunchOptionsDropped(in.Model, in.Effort, in.Args, in.Env,
		t.Model, t.Effort, t.LaunchArgs, t.LaunchEnvKeys)
	missed = append(missed, link.LeanAgentsDropped(in.LeanAgents, in.LeanSkills, t.Tags)...)
	if link.SuperleanDropped(in.Superlean, t.Tags) {
		missed = append(missed, "superlean")
	}
	if strings.Contains(out.Note, link.NoItemNote) {
		filedNote = strings.ReplaceAll(filedNote, link.NoItemNote, "")
	}
	out.Note = filedNote + link.LaunchDroppedWarning(missed) + out.Note
	return nil, out, nil
}

// myTags is the tags of this session's own card on this room, for passing its department on to
// a worker. Nil for a hand-run session or a card that cannot be read: no dept is stamped then.
func myTags(ctx context.Context, me string) []string {
	if me == "" {
		return nil
	}
	var body struct {
		Tasks []card `json:"tasks"`
	}
	// The room resolves a handle, bare name or alias to the one card; a room that predates ?name=
	// answers the whole list, and then only an exact handle matches.
	if err := ask(ctx, http.MethodGet, "/v1/tasks?name="+url.QueryEscape(me), nil, &body); err != nil {
		return nil
	}
	// A room that predates ?name= answers the whole list, which can hold exactly one card that is
	// not this one, so a single row is trusted only when it is named `me` by handle, bare name or alias.
	for _, t := range body.Tasks {
		if t.Wire == me || t.Alias == me || strings.HasSuffix(t.Wire, "/"+me) || t.ID == me {
			return t.Tags
		}
	}
	return nil
}

// ── one card ────────────────────────────────────────────────────────────────

type TaskInput struct {
	Card string `json:"card,omitempty" jsonschema:"a card id, handle or alias. name@room or room~id for a card on another room. empty with dismiss"`
	// Dismiss closes the owed item a worker left on YOUR card. See internal/daemon/owed.go.
	Dismiss string `json:"dismiss,omitempty" jsonschema:"a worker whose owed item on your card you are closing, by handle. an item also closes when you message, exit or relaunch the worker"`
	// Events includes the recent history, which is what a card DID rather than
	// where it is now.
	Events bool `json:"events,omitempty" jsonschema:"include recent events"`
	// Says includes the says this card sent and received, and what became of each.
	Says bool `json:"says,omitempty" jsonschema:"include the says this card sent and received, with their state, channel and whether a reply is owed"`
	// Notices is what a card that holds its notices reads instead of having them typed. Reading your own marks them read.
	Notices bool `json:"notices,omitempty"`
}

// TaskSay is one say on a card, from its own side.
type TaskSay struct {
	ID          string `json:"id"`
	Direction   string `json:"direction"`
	Other       string `json:"other"`
	Via         string `json:"via,omitempty"`
	State       string `json:"state"`
	Channel     string `json:"channel,omitempty"`
	SentAt      string `json:"sent_at"`
	DeliveredAt string `json:"delivered_at,omitempty"`
	Preview     string `json:"preview,omitempty"`
	ReplyWanted bool   `json:"reply_wanted,omitempty"`
	RepliedAt   string `json:"replied_at,omitempty"`
	ResetKind   string `json:"reset_kind,omitempty"`
}

type TaskEvent struct {
	At   string `json:"at"`
	Kind string `json:"kind"`
}

type TaskOutput struct {
	Card    string      `json:"card"`
	Handle  string      `json:"handle,omitempty"`
	Title   string      `json:"title,omitempty"`
	Status  string      `json:"status"`
	Doing   string      `json:"doing,omitempty"`
	Where   string      `json:"where,omitempty"`
	Why     string      `json:"why,omitempty"`
	Idle    int         `json:"idle_seconds,omitempty"`
	Waiting int         `json:"waiting_seconds,omitempty"`
	Owned   bool        `json:"atrium_owns_terminal"`
	Events  []TaskEvent `json:"events,omitempty"`
	Says    []TaskSay   `json:"says,omitempty"`
	// Notices are the automatic notices and fyi says held on the card, the last 20.
	Notices []TaskNotice `json:"notices,omitempty"`
	Seen    *ctl.Seen    `json:"seen,omitempty"`
	Note    string       `json:"note,omitempty"`
}

// TaskNotice is one notice atrium kept on a card that holds its notices instead of typing it.
type TaskNotice struct {
	At     string `json:"at"`
	Source string `json:"source"`
	Kind   string `json:"kind,omitempty"`
	About  string `json:"about,omitempty"`
	Card   string `json:"about_card,omitempty"`
	Text   string `json:"text"`
}

func taskHandler(ctx context.Context, _ *mcp.CallToolRequest, in TaskInput) (
	*mcp.CallToolResult, TaskOutput, error) {

	out := TaskOutput{}
	who := strings.TrimSpace(in.Card)
	own := who == ""
	if own && strings.TrimSpace(in.Dismiss) == "" {
		if who = meID(ctx); who == "" {
			if who = strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME")); who == "" {
				return nil, out, fmt.Errorf("say which card. this session is not on the board, " +
					"so it has no card of its own to default to")
			}
		}
	}
	if dismiss := strings.TrimSpace(in.Dismiss); dismiss != "" {
		me := strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))
		if me == "" {
			return nil, out, fmt.Errorf("dismiss closes an item on your own card, and this session has no " +
				"ATRIUM_AGENT_NAME to mean itself by")
		}
		myID, _, err := resolvePeer(ctx, me)
		if err != nil {
			return nil, out, err
		}
		workerID, _, err := resolvePeer(ctx, dismiss)
		if err != nil {
			return nil, out, err
		}
		if err := ask(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(myID)+"/owed-dismiss",
			map[string]string{"worker": workerID}, nil); err != nil {
			return nil, out, err
		}
		if who == "" {
			out.Note = "dismissed, if " + dismiss + " had an item open on your card."
			return nil, out, nil
		}
	}
	if isAcross(who) {
		path := "/v1/peers/card?to=" + url.QueryEscape(who)
		if in.Events {
			path += "&events=1"
		}
		var res struct {
			Local string      `json:"local"`
			Task  *TaskOutput `json:"task"`
		}
		err := ask(ctx, http.MethodGet, path, nil, &res)
		if who, err = localAfterAll(ctx, who, res.Local, err); err != nil {
			return nil, out, err
		}
		if who == "" && res.Task != nil {
			out = *res.Task
			out.Note = taskNote
			return nil, out, nil
		}
	}
	id, _, err := resolvePeer(ctx, who)
	if err != nil {
		if own || isAcross(who) {
			return nil, out, err
		}
		across, ferr := everywhereNamed(ctx, who, err)
		if ferr != nil {
			return nil, out, ferr
		}
		return taskHandler(ctx, nil, TaskInput{Card: across, Events: in.Events})
	}
	var t card
	if err := ask(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id), nil, &t); err != nil {
		return nil, out, err
	}
	out.Card, out.Handle, out.Title = t.ID, t.Wire, t.Title
	out.Status, out.Doing, out.Where, out.Why = t.Status, t.Activity.What, t.Worktree, t.Why
	out.Idle, out.Waiting, out.Owned = t.Idle, t.Wait, t.Superv
	out.Seen = t.Seen
	if in.Notices {
		out.Notices = heldNotices(ctx, id)
		if own && len(out.Notices) > 0 {
			// Stamped with the newest notice handed back and never with now, so one held after the read stays unread.
			_ = ask(ctx, http.MethodPost, "/v1/tasks/"+url.PathEscape(id)+"/notices-read",
				map[string]string{"through": out.Notices[len(out.Notices)-1].At}, nil)
		}
	}

	if in.Events {
		var body struct {
			Events []struct {
				At   string `json:"at"`
				Kind string `json:"kind"`
			} `json:"events"`
		}
		if err := ask(ctx, http.MethodGet,
			"/v1/tasks/"+url.PathEscape(id)+"/events", nil, &body); err == nil {
			// The tail: a card up for days has hundreds.
			from := 0
			if len(body.Events) > 20 {
				from = len(body.Events) - 20
			}
			for _, e := range body.Events[from:] {
				out.Events = append(out.Events, TaskEvent{At: e.At, Kind: e.Kind})
			}
		}
	}
	if in.Says {
		var body struct {
			Says []struct {
				ID          string `json:"id"`
				FromTask    string `json:"from_task"`
				FromWire    string `json:"from"`
				ToWire      string `json:"to"`
				ToInput     string `json:"to_input"`
				Via         string `json:"via"`
				State       string `json:"state"`
				Channel     string `json:"channel"`
				SentAt      string `json:"sent_at"`
				DeliveredAt string `json:"delivered_at"`
				Preview     string `json:"preview"`
				ReplyWant   bool   `json:"reply_wanted"`
				RepliedAt   string `json:"replied_at"`
				ResetKind   string `json:"reset_kind"`
			} `json:"says"`
		}
		if err := ask(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id)+"/says", nil, &body); err == nil {
			for _, s := range body.Says {
				ts := TaskSay{ID: s.ID, Via: s.Via, State: s.State, Channel: s.Channel, SentAt: s.SentAt,
					DeliveredAt: s.DeliveredAt, Preview: s.Preview, ReplyWanted: s.ReplyWant,
					RepliedAt: s.RepliedAt, ResetKind: s.ResetKind}
				if s.FromTask == id {
					ts.Direction, ts.Other = "sent", s.ToWire
					if ts.Other == "" {
						ts.Other = s.ToInput
					}
				} else {
					ts.Direction, ts.Other = "received", s.FromWire
				}
				out.Says = append(out.Says, ts)
			}
		}
	}
	out.Note = taskNote
	return nil, out, nil
}

const taskNote = "status and events only. atrium does not record what a session printed, so this " +
	"cannot tell you what it said or thinks."

// heldNotices reads the notices held on a card from its events, the last 20. A failed read is none.
func heldNotices(ctx context.Context, id string) []TaskNotice {
	var body struct {
		Events []struct {
			At      string          `json:"at"`
			Kind    string          `json:"kind"`
			Payload json.RawMessage `json:"payload"`
		} `json:"events"`
	}
	if ask(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id)+"/events", nil, &body) != nil {
		return nil
	}
	var out []TaskNotice
	for _, e := range body.Events {
		if e.Kind != "notified" {
			continue
		}
		var p struct {
			Held   bool   `json:"held"`
			Source string `json:"source"`
			About  string `json:"about"`
			Card   string `json:"about_card"`
			Text   string `json:"text"`
		}
		if json.Unmarshal(e.Payload, &p) != nil || !p.Held {
			continue
		}
		n := TaskNotice{At: e.At, Source: p.Source, About: p.About, Card: p.Card, Text: p.Text}
		if p.Source == "fyi" {
			n.Kind, n.Text = "fyi", "fyi from "+p.About+": "+p.Text
		}
		out = append(out, n)
	}
	if len(out) > 20 {
		out = out[len(out)-20:]
	}
	return out
}

// everywhereNamed is the one card tagged atrium:everywhere on another room that a bare name missed on this room
// means, as `name@room`. A read falls through like a say does. None answers the miss, two or more name both.
func everywhereNamed(ctx context.Context, who string, miss error) (string, error) {
	var more struct {
		Peers []Peer `json:"peers"`
	}
	if ask(ctx, http.MethodGet, "/v1/peers/rooms?everywhere=1", nil, &more) != nil {
		return "", miss
	}
	bare := strings.TrimPrefix(who, "@")
	var hits []string
	for _, p := range more.Peers {
		name, _, _ := strings.Cut(p.Handle, "@")
		if name == who || (p.Alias != "" && strings.EqualFold(p.Alias, bare)) {
			hits = append(hits, p.Handle)
		}
	}
	switch len(hits) {
	case 0:
		return "", miss
	case 1:
		return hits[0], nil
	}
	return "", fmt.Errorf("%q is on more than one room: %s", who, strings.Join(hits, ", "))
}

// isAcross is whether an address names a room at all, `name@room` or
// `room~id`. The room decides whether that room is itself.
func isAcross(who string) bool {
	_, room, err := address.SplitAddress(who)
	return err == nil && room != ""
}

// localAfterAll reads the room's answer to an address that named a room. It
// answers the name to find on this room when the address named this room
// after all, and empty when the room reached the card elsewhere.
//
// A room older than this has no such endpoint. Its own room name is still
// this room, and any other it cannot reach.
func localAfterAll(ctx context.Context, who, local string, err error) (string, error) {
	if olderRoom(err) {
		name, room, perr := address.SplitAddress(who)
		if perr != nil {
			return "", perr
		}
		if strings.EqualFold(room, strings.TrimSpace(cardEnv(ctx, "ATRIUM_ROOM"))) {
			return name, nil
		}
		return "", fmt.Errorf("this room is older than reaching a card on another room, so it cannot reach %s", who)
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(local), nil
}

// ── exit ────────────────────────────────────────────────────────────────────

type ExitInput struct {
	Card  string `json:"card,omitempty" jsonschema:"the card to exit: an id, handle or alias, name@room or room~id on another room. LEAVE IT OUT TO EXIT YOURSELF. never copy it from an atrium_say reply: that names who you spoke to"`
	Force bool   `json:"force,omitempty" jsonschema:"exit a card that is neither you nor one you launched. recorded on that card. a director cannot be exited by an agent at all"`
	Mode  string `json:"mode,omitempty" jsonschema:"exit (the default), park or pause. park puts the card to sleep so it shows dormant and a say with wake resumes it. pause stops it until resumed. use park or pause, never exit, when asked to park or pause a card"`
}

type ExitOutput struct {
	Card   string `json:"card"`
	Handle string `json:"handle,omitempty"`
	Asked  bool   `json:"asked"`
	Note   string `json:"note,omitempty"`
}

func exitHandler(ctx context.Context, _ *mcp.CallToolRequest, in ExitInput) (
	*mcp.CallToolResult, ExitOutput, error) {

	out := ExitOutput{}
	verb, err := leaveVerb(in.Mode)
	if err != nil {
		return nil, out, err
	}
	// NO CARD IS YOU. See the hub's exitHandler.
	me := strings.TrimSpace(cardEnv(ctx, "ATRIUM_AGENT_NAME"))
	who := strings.TrimSpace(in.Card)
	if who == "" {
		if me == "" {
			return nil, out, fmt.Errorf("say which card to exit. this session has no ATRIUM_AGENT_NAME to mean itself by")
		}
		who = me
	}
	if isAcross(who) && verb != "exit" {
		return nil, out, fmt.Errorf("%s of a card on another room goes through the hub's atrium_exit, or `atrium %s %s` in a shell",
			verb, verb, who)
	}
	if isAcross(who) {
		// ANOTHER ROOM, by way of this room's hub. See item 68 in
		// docs/backlog-2.md.
		var res struct {
			Local  string `json:"local"`
			Card   string `json:"card"`
			Handle string `json:"handle"`
			Asked  bool   `json:"asked"`
		}
		err := ask(ctx, http.MethodPost, "/v1/peers/exit", map[string]any{"to": who, "from": me, "force": in.Force}, &res)
		if who, err = localAfterAll(ctx, who, res.Local, err); err != nil {
			return nil, out, err
		}
		if who == "" {
			out.Card, out.Handle, out.Asked = res.Card, res.Handle, res.Asked
			out.Note = exitNote
			return nil, out, nil
		}
	}
	id, handle, err := resolvePeer(ctx, who)
	if err != nil {
		return nil, out, err
	}
	out.Card, out.Handle = id, handle
	var body map[string]any
	if me != "" {
		body = map[string]any{"from": me, "force": in.Force}
	}
	if err := ask(ctx, http.MethodPost,
		"/v1/tasks/"+url.PathEscape(id)+"/"+verb, body, nil); err != nil {
		return nil, out, err
	}
	out.Asked = true
	out.Note = leaveNote(verb)
	return nil, out, nil
}

// aliasBeats says whether a card of status `s` created at `c` is the better
// answer for an alias than the one already chosen (`bs`, `bc`): a live card
// before a done one, then the newest.
func aliasBeats(s, c, bs, bc string) bool {
	if (s == "done") != (bs == "done") {
		return s != "done"
	}
	return c > bc
}

const exitNote = "asked to leave with its harness's exit keys. the card and its history stay."

// leaveVerb is the route verb for atrium_exit's mode.
func leaveVerb(mode string) (string, error) {
	switch m := strings.ToLower(strings.TrimSpace(mode)); m {
	case "", "exit":
		return "exit", nil
	case "park", "pause":
		return m, nil
	default:
		return "", fmt.Errorf("mode is exit, park or pause, not %q", mode)
	}
}

func leaveNote(verb string) string {
	switch verb {
	case "park":
		return "parked: no process, the card shows dormant and a say with wake resumes it."
	case "pause":
		return "paused: no process until it is resumed."
	}
	return exitNote
}
