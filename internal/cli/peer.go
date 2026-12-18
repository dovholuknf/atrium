package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/store"
	"github.com/spf13/cobra"
)

// Sessions that can address each other.
//
// Commands rather than tools, for the reason `atrium finish` is a command:
// it is the one channel every runner already has. An agent that can run `ls`
// can run these, with no MCP server and no cooperation from the harness, which
// matters because the sessions worth introducing to each other are not all
// claude.
//
// The cost of that choice, stated plainly because the Charon read names it:
// their version makes listing MANDATORY before sending, enforced by the tool
// description. A bare subcommand enforces nothing. So `tell` re-derives it: a
// handle that does not resolve comes back with the list of ones that would
// have worked, which turns the failure into the discovery.

const peerTimeout = 5 * time.Second

func newPeers() *cobra.Command {
	var name, hubURL, since string
	var fleet bool
	c := &cobra.Command{
		Use:   "peers",
		Short: "List the other sessions, most wanting a human first.",
		Long: "Every session atrium knows about that is still going, grouped by what it wants " +
			"from you: stopped and asking, held at the permission gate, asking while it " +
			"carries on, or gone quiet with nothing recorded.\n\n" +
			"Use the handle with `atrium tell`, with `atrium ask --peer` to put a question " +
			"to it, or with `atrium answer` if the row says it is asking one. A peer with " +
			"things already waiting is one to leave alone.\n\n" +
			"`--fleet` answers the dispatcher's question instead of the addressing one. It " +
			"adds the sessions that have FINISHED, which are not addressable and are the " +
			"ones you would otherwise find out about by asking them one at a time.\n\n" +
			"A session that FINISHED counts for twelve hours, which is about a shift. " +
			"`--since 3h` narrows it to what has ended since you last looked, and everything " +
			"that ever ran here is a different question the board's history answers.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return listPeers(cmd.OutOrStdout(), hubURL, name, fleet, since)
		},
	}
	c.Flags().StringVar(&name, "name", "",
		"what this session calls itself, so it is left out of its own list")
	c.Flags().StringVar(&hubURL, "url", "", "atrium agent address")
	c.Flags().BoolVar(&fleet, "fleet", false,
		"which of these want me: include the sessions that have finished")
	c.Flags().StringVar(&since, "since", "",
		"how far back a finished session still counts, as a duration. default 12h")
	return c
}

func newTell() *cobra.Command {
	var name, hubURL, when, kind string
	var wake bool
	c := &cobra.Command{
		Use:   "tell <handle or @alias> <message>",
		Short: "Say something to another session.",
		Long: "Says something to another session. It is typed into that session's terminal as " +
			"soon as its input line is empty and no dialog is open, when it is idle. A session " +
			"mid-turn whose runner queues a line typed then (Claude Code) is not typed into: the " +
			"message is queued and lands on its next tool call or at the end of its turn, and a " +
			"long tool call delays it. Otherwise it is queued until the line clears. This is not a " +
			"conversation and there is no reply to wait for.\n\n" +
			"`--when done` waits for that session's turn to end instead, for something that " +
			"should not disturb it mid-thought. `--kind fyi` is news that asks for no answer.\n\n" +
			"The message is labeled with who sent it, and the receiving session is told it " +
			"came from a peer rather than from the human. Run `atrium peers` first if you do " +
			"not know the handle. A card's alias, `sa89` or `@dotfiles`, works in its place.",
		Args: cobra.MinimumNArgs(1),
		RunE: speaksForItself(func(cmd *cobra.Command, args []string) error {
			to := args[0]
			text := strings.Join(args[1:], " ")
			if strings.TrimSpace(text) == "" {
				text = pipedRecap()
			}
			return tellPeer(cmd.OutOrStdout(), hubURL, name, to, text, when, kind, wake)
		}),
	}
	c.Flags().StringVar(&name, "name", "", "what this session calls itself")
	c.Flags().StringVar(&hubURL, "url", "", "atrium agent address")
	c.Flags().StringVar(&when, "when", "",
		"immediate (the default): typed as soon as the line is empty, or carried by a hook mid-turn. done: wait for the turn to end")
	c.Flags().StringVar(&kind, "kind", "",
		"needs (the default): wants an answer or an action. fyi: news, which a session holding its notices reads at the end of its turn")
	c.Flags().BoolVar(&wake, "wake", false,
		"resume the target if it is parked (idle, no process) and deliver this. a cold start, so use it on purpose")
	return c
}

func newAnswer() *cobra.Command {
	var name, hubURL string
	c := &cobra.Command{
		Use:   "answer <handle> <answer>",
		Short: "Answer a question another session asked you.",
		Long: "The return leg of `atrium ask --peer`. Sends your answer to the session that " +
			"asked, and takes the question off its card, which is the only thing telling " +
			"anybody the ask is settled.\n\n" +
			"It is delivered the way `atrium tell` is, with the question quoted back: a " +
			"session that asked an hour ago may not remember asking.\n\n" +
			"Use this even when the answer is that you cannot help. A question left on a card " +
			"reads as one nobody has looked at, and the session that asked is waiting.",
		Args: cobra.MinimumNArgs(1),
		RunE: speaksForItself(func(cmd *cobra.Command, args []string) error {
			to := args[0]
			text := strings.Join(args[1:], " ")
			if strings.TrimSpace(text) == "" {
				text = pipedRecap()
			}
			return answerPeer(cmd.OutOrStdout(), hubURL, name, to, text)
		}),
	}
	c.Flags().StringVar(&name, "name", "", "what this session calls itself")
	c.Flags().StringVar(&hubURL, "url", "", "atrium agent address")
	return c
}

// whoAmI works out this session's handle the same way every hook does, so a
// session is one name everywhere.
func whoAmI(name string) string {
	if name != "" {
		return name
	}
	if n := os.Getenv("ATRIUM_AGENT_NAME"); n != "" {
		return n
	}
	if cwd, err := os.Getwd(); err == nil {
		return filepath.Base(cwd)
	}
	return ""
}

type peerRow struct {
	Handle string `json:"handle"`
	// Alias is the short name the operator gave it, printed beside the handle
	// and accepted by `atrium tell` in its place.
	Alias    string `json:"alias"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Worktree string `json:"worktree"`
	Why      string `json:"why"`
	Waiting  int    `json:"waiting"`
	// Ask is the question this session has outstanding, and AskPeer is who it
	// asked. Empty for a session that is not stopped on anything.
	Ask     string `json:"ask"`
	AskPeer string `json:"ask_peer"`
	// What this card wants from a human, and the same thing in a sentence.
	Want string `json:"want"`
	Note string `json:"note"`
	// Recap is what a finished session said it did.
	Recap string `json:"recap"`
	// Seconds is how long it has wanted that.
	Seconds int64 `json:"seconds"`
}

// The buckets, in the order the daemon ranks them, with a heading each.
//
// Held here as well as in the daemon rather than printed from the wire, because
// the heading is what makes the four confusable states read differently and it
// is a sentence, not a field. An unknown bucket from a newer daemon still
// prints, under its own name, at the end.
var peerBuckets = []struct{ want, heading string }{
	{"blocked", "STOPPED AND ASKING. These cannot go on until you answer."},
	{"permission", "HELD AT THE GATE. A decision each, and they are stopped too."},
	{"question", "ASKED WHILE STILL WORKING. Worth an answer, not an interruption."},
	{"finished", "FINISHED. These want reading, not answering."},
	{"quiet", "NOTHING RECORDED. No recap, no question, no word. Go and look."},
	{"working", "WORKING. Nothing to do about these."},
}

func listPeers(out io.Writer, hubURL, name string, fleet bool, since string) error {
	addr, err := typedHubAddress(hubURL, "--url")
	if err != nil {
		return err
	}
	url := addr + "/peers?me=" + neturl.QueryEscape(whoAmI(name))
	if fleet {
		url += "&fleet=1"
	}
	if strings.TrimSpace(since) != "" {
		// Checked here so a typo is a refusal rather than a list that quietly
		// used the default window and looks like the answer.
		if _, err := time.ParseDuration(since); err != nil {
			return fmt.Errorf("--since %q is not a duration. try 3h, 90m, 45s", since)
		}
		url += "&since=" + neturl.QueryEscape(since)
	}
	client := &http.Client{Timeout: peerTimeout}
	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("no daemon answered at %s: %w", url, err)
	}
	defer resp.Body.Close()

	var body struct {
		Peers []peerRow `json:"peers"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return err
	}
	if len(body.Peers) == 0 {
		fmt.Fprintln(out, "no other sessions are running.")
		return nil
	}
	printPeers(out, body.Peers)
	return nil
}

// printPeers draws the list grouped by what each card wants.
//
// GROUPED RATHER THAN SORTED, because a sorted list of sixteen still has to be
// read from the top to find out where the part that wants you stops. A heading
// says how many there are and what answering one of them means, and the
// dispatcher reads the first group and stops.
func printPeers(out io.Writer, peers []peerRow) {
	width := 0
	for _, p := range peers {
		if n := len(peerLabel(p)); n > width {
			width = n
		}
	}

	seen := map[string]bool{}
	first := true
	group := func(want, heading string) {
		var rows []peerRow
		for _, p := range peers {
			if p.Want == want {
				rows = append(rows, p)
			}
		}
		if len(rows) == 0 {
			return
		}
		if !first {
			fmt.Fprintln(out)
		}
		first = false
		fmt.Fprintf(out, "%s  (%d)\n", heading, len(rows))
		for _, p := range rows {
			printPeerRow(out, width, p)
		}
	}
	for _, b := range peerBuckets {
		seen[b.want] = true
		group(b.want, b.heading)
	}
	// A bucket this binary has never heard of still prints. An older CLI
	// against a newer daemon drops a whole group otherwise, silently, which is
	// the worst way for this to be wrong.
	for _, p := range peers {
		if !seen[p.Want] {
			seen[p.Want] = true
			group(p.Want, strings.ToUpper(p.Want))
		}
	}
}

func printPeerRow(out io.Writer, width int, p peerRow) {
	// The note is what the daemon decided this card wants, in a sentence. It
	// falls back to the operator's `why` and then to the path, which is what
	// this printed before there was anything better.
	what := p.Note
	if what == "" {
		what = p.Why
	}
	if what == "" {
		what = p.Worktree
	}
	// WHO WAS ASKED, when the question went to a peer rather than to a human.
	//
	// `Note` already says a session is asking something. It cannot say who is
	// on the hook for the answer, because the daemon writes that sentence
	// without knowing who is reading it. In a list a model is scanning for
	// work, "asking someone else" and "asking you" are different rows.
	if p.AskPeer != "" {
		what += " (asked " + p.AskPeer + ")"
	}
	if p.Recap != "" {
		what += ": " + oneLine(p.Recap)
	}
	age := ""
	if p.Seconds > 0 {
		age = "  " + shortAge(p.Seconds)
	}
	queued := ""
	if p.Waiting > 0 {
		queued = fmt.Sprintf("  [%d waiting]", p.Waiting)
	}
	fmt.Fprintf(out, "  %-*s  %s%s%s\n", width, peerLabel(p), oneLine(what), age, queued)
}

// peerLabel is the handle, and the alias beside it when there is one.
func peerLabel(p peerRow) string {
	if p.Alias == "" {
		return p.Handle
	}
	return p.Handle + " @" + p.Alias
}

// oneLine flattens and bounds a field that may hold a paragraph.
//
// A recap is up to two thousand characters and an ask up to five hundred, and
// both are drawn here in a list somebody is scanning. Cut to a width a terminal
// holds rather than wrapped: the rest is on the card.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	const max = 90
	if len(s) > max {
		return s[:max-3] + "..."
	}
	return s
}

// shortAge writes seconds the way a person says it. Matches what the daemon
// puts in its own notes, so one line does not carry two spellings of an age.
func shortAge(sec int64) string {
	switch {
	case sec < 60:
		return fmt.Sprintf("%ds", sec)
	case sec < 3600:
		return fmt.Sprintf("%dm", sec/60)
	case sec < 86400:
		if m := sec % 3600 / 60; m > 0 {
			return fmt.Sprintf("%dh%dm", sec/3600, m)
		}
		return fmt.Sprintf("%dh", sec/3600)
	default:
		return fmt.Sprintf("%dd", sec/86400)
	}
}

// peerAnswer is what every endpoint on this bus answers with.
type peerAnswer struct {
	Queued bool `json:"queued"`
	// Delivered is "parked" when the target is parked and nothing was sent.
	Delivered string    `json:"delivered"`
	Answered  bool      `json:"answered"`
	Note      string    `json:"note"`
	To        string    `json:"to"`
	Room      string    `json:"room"`
	When      string    `json:"when"`
	Warning   string    `json:"warning"`
	Error     string    `json:"error"`
	Peers     []peerRow `json:"peers"`
}

// sendToPeer posts one session's words to another and reports the refusal in
// the one shape every caller wants.
//
// `verb` is what the caller was trying to do, so a handle that does not
// resolve offers the list under the right heading rather than under a generic
// one.
func sendToPeer(out io.Writer, hubURL, name, to, text, route, verb, when, kind string, wake bool) (*peerAnswer, error) {
	from := whoAmI(name)
	if from == "" {
		return nil, fmt.Errorf("could not work out which session this is. pass --name")
	}
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("there is nothing to say. put the message after the handle")
	}

	fields := map[string]any{"from": from, "to": to, "text": text}
	if when != "" {
		fields["when"] = when
	}
	switch k := strings.ToLower(strings.TrimSpace(kind)); k {
	case "":
	case "fyi", "needs":
		fields["kind"] = k
	default:
		return nil, fmt.Errorf("--kind is fyi or needs, not %q", kind)
	}
	if wake {
		fields["wake"] = true
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	addr, err := typedHubAddress(hubURL, "--url")
	if err != nil {
		return nil, err
	}
	url := addr + route
	client := &http.Client{Timeout: peerTimeout}
	resp, err := client.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("no daemon answered at %s: %w", url, err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var answer peerAnswer
	_ = json.Unmarshal(raw, &answer)

	if resp.StatusCode == http.StatusNotFound {
		// The failure IS the discovery. A model that guessed a handle now has
		// the set that would have worked, in the same breath.
		fmt.Fprintf(out, "%s\n", answer.Error)
		if len(answer.Peers) > 0 {
			fmt.Fprintf(out, "\nthese are the sessions you can %s:\n", verb)
			printPeers(out, answer.Peers)
		}
		fmt.Fprintf(out, "\nnothing was sent. run it again with one of those.\n")
		return nil, alreadySaid("no session called %s", to)
	}
	if resp.StatusCode >= 300 {
		if answer.Error != "" {
			return nil, fmt.Errorf("atrium refused: %s", answer.Error)
		}
		return nil, fmt.Errorf("atrium refused: %s", strings.TrimSpace(string(raw)))
	}
	return &answer, nil
}

func tellPeer(out io.Writer, hubURL, name, to, text, when, kind string, wake bool) error {
	answer, err := sendToPeer(out, hubURL, name, to, text, "/tell", "tell", when, kind, wake)
	if err != nil {
		if errors.Is(err, errAlreadySaid) {
			return err
		}
		return fmt.Errorf("failed to send to %s: %w", to, err)
	}
	// A reroute of a bare name is named by the relay's "to", so the one line says where it went.
	if answer.To != "" {
		to = answer.To
	}
	if answer.Room != "" && !strings.Contains(to, "@") {
		to = store.LocalName(to) + "@" + answer.Room
	}
	switch {
	case answer.Delivered == "parked":
		why := strings.TrimSpace(answer.Note + " " + answer.Warning)
		if why == "" {
			why = "its session is parked"
		}
		fmt.Fprintf(out, "failed to send to %s: %s\n", to, oneLine(why))
		return alreadySaid("failed to send to %s", to)
	case answer.Delivered == "unconfirmed":
		fmt.Fprintf(out, "sent to %s: unconfirmed, it may not have arrived\n", to)
	case answer.Delivered == "held":
		fmt.Fprintf(out, "queued for %s: its room is not answering, held until it does\n", to)
	case answer.Delivered == "terminal" || (answer.Delivered == "" && !answer.Queued):
		fmt.Fprintf(out, "sent to %s\n", to)
	case answer.When == "done":
		fmt.Fprintf(out, "queued for %s: waits for the end of its turn\n", to)
	default:
		fmt.Fprintf(out, "queued for %s: typed when its terminal is free\n", to)
	}
	return nil
}

func answerPeer(out io.Writer, hubURL, name, to, text string) error {
	answer, err := sendToPeer(out, hubURL, name, to, text, "/answer", "answer", "", "", false)
	if err != nil {
		return err
	}
	// Whether a question came off a card is the part worth saying. An answer
	// to a session that had nothing outstanding still arrives, and a session
	// that believes it closed something it did not is the one wrong reading
	// available here.
	if answer.Answered {
		fmt.Fprintf(out, "answered %s, and its card is no longer asking.\n", to)
	} else {
		fmt.Fprintf(out, "sent to %s.\n", to)
	}
	if answer.Note != "" {
		fmt.Fprintf(out, "  %s\n", answer.Note)
	}
	return nil
}
