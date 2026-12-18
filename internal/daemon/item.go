package daemon

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/dovholuknf/atrium/internal/daemon/shared"
	"github.com/dovholuknf/atrium/internal/small"
	"github.com/dovholuknf/atrium/internal/store"
)

// ItemTag marks a card launched with `item`: a task whose only routing is "tell whoever wanted it when it is done".
// The same tag as link.ItemTag.
//
// STAGE 1 IS CONVENTION, NOT A TABLE. An item launch changes what the worker is told and what it can reach, and
// stores nothing new: the tag is the whole mark. An ordinary launch is unchanged in every way.
const ItemTag = "atrium:item"

// isItem is whether a card was launched ISOLATED: the toolset and the endings above. Since item lifecycle L1 this is no
// longer what makes a card an item. The attachment is, and it is the tag below.
func isItem(t *store.Task) bool { return t != nil && small.HasTag(t.Tags, ItemTag) }

// WorkTagPrefix starts the tag that attaches a card to an item, `atrium:item:<backlog id>`. It is NOT ItemTag: that is
// whole-string and means isolated, and this one only ever has an id after it. The same prefix as link.WorkTagPrefix.
// The room tells the hub on launch and on every restart of the card, because the tag is on the card and a restart
// changes the generation and never the attachment.
const WorkTagPrefix = "atrium:item:"

// StepTagPrefix starts the tag that says which step of its item a card is for, `atrium:step:<step>`: designed, approved,
// building and so on. It rides the card's first push to the hub, which files it on the attachment. A card with none is a
// builder. The same prefix as link.StepTagPrefix.
const StepTagPrefix = "atrium:step:"

// stepOfTags is the step a card's tags name, or "". The hub ignores one it does not know.
func stepOfTags(tags []string) string {
	for _, t := range tags {
		if s, ok := strings.CutPrefix(strings.TrimSpace(t), StepTagPrefix); ok && workIDRe.MatchString(s) {
			return s
		}
	}
	return ""
}

// workIDRe is a backlog id, as the hub files them.
var workIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,79}$`)

// workOfTags is the backlog id a card's tags attach it to, or "".
func workOfTags(tags []string) string {
	for _, t := range tags {
		if id, ok := strings.CutPrefix(strings.TrimSpace(t), WorkTagPrefix); ok && workIDRe.MatchString(id) {
			return id
		}
	}
	return ""
}

// ItemEndingLine is how an item worker is told to end. LaunchEndingLine without a launcher in it: an item worker is
// not told who asked for the work, because it has nobody to talk to but the tool that ends it. Kept equal to
// link.itemReportLine by a test in internal/link.
const ItemEndingLine = "Before you end your turn, call either:\n" +
	"- atrium_done <sha or artifact> [one line] when the work is finished\n" +
	"- atrium_blocked <up to 50 words> when something stops you, such as a question you need answered, a tool you need installed, or a permission you need. When it waits on the human, set human=true so the board shows a real question, or call atrium_ask to ask the human and carry on.\n" +
	"Then stop. Say nothing more.\n" +
	"Run tests and builds in the foreground, with a longer command timeout if needed. If a command must run in the background, wait for it in the same turn. Never end a turn while a command you started is still running. Shell rules the guard enforces: no `find` (use Glob), no `git -C` or `--git-dir` (cd there first, as its own command or as `cd <dir> && cmd` inside your working dirs), no sleep-and-poll.\n" +
	"A link for the human is ALWAYS the url atrium_link answers, sent as it is, never one made by hand: no localhost, other port, file:// or new server. A mock is static files in your card with relative paths. Render it headless through that link and read the PNG before you report it. atrium_done, atrium_blocked and atrium_say refuse anything else.\n" +
	"Your commit is read from your worktree or any hub branch, so never ask where to push and never offer a push to origin. If you are asked to stop, answer with atrium_done and your last sha."

// ItemBriefPrompt is BriefPrompt for an item, which closes on ItemEndingLine.
func ItemBriefPrompt(file, prompt string) string {
	return briefPromptEnding(file, prompt, ItemEndingLine)
}

// SuperleanItemEndingLine is ItemEndingLine for a superlean item worker, which has no atrium_say and no backlog tool, so
// its leftovers go in its done. Kept equal to link.superleanItemReportLine by a test in internal/link.
var SuperleanItemEndingLine = strings.Replace(ItemEndingLine, "atrium_done, atrium_blocked and atrium_say refuse anything else.",
	"atrium_done and atrium_blocked refuse anything else. You have no backlog tool, so never append to the item: put what "+
		"you left out in atrium_done `skipped` and what you did not exercise in `unverified`.", 1)

// SuperleanItemBriefPrompt is ItemBriefPrompt for a superlean item worker.
func SuperleanItemBriefPrompt(file, prompt string) string {
	return briefPromptEnding(file, strings.TrimSuffix(strings.TrimSpace(prompt), SuperleanItemEndingLine), SuperleanItemEndingLine)
}

// openingSender is who the opening prompt is recorded as coming from: the session that asked for the launch, which
// is what makes the first turn owe it a report, and nobody for the operator's own launch. An item's is atrium, so
// nothing the worker reads names a launcher. atrium is not the card's launcher, so the first turn owes nothing.
func openingSender(req shared.LaunchRequest) string {
	if req.Item || small.HasTag(req.Tags, ItemTag) {
		return store.ReservedHandle
	}
	if by := strings.TrimSpace(req.SpawnedBy); by != "" && by != store.HumanLauncher {
		return by
	}
	return ""
}

// itemSayRefused answers a say from a running item card and says so. FALSE for any other sender, including an
// unknown one, so nothing else changes.
//
// NO EXCEPTIONS: not for the operator's launcher and not for the card's owner. The tool class already drops
// atrium_say, but the class is tidiness and not a boundary (internal/link/ctlclass.go), so the endpoint says it too.
// A card that has ended can say what it likes: only a card that is still running is cut off.
func (d *Daemon) itemSayRefused(from string) bool {
	from = strings.TrimSpace(from)
	if from == "" {
		return false
	}
	sender, err := d.st.GetByWireName(d.st.Qualify(from))
	if err != nil || !isItem(sender) {
		return false
	}
	return sender.Status != store.StatusDead && sender.Status != store.StatusDone
}

// itemSayRefusal is the answer to a say from a running item card.
const itemSayRefusal = "item workers cannot say anything. end with atrium_done when the work is finished or " +
	"atrium_blocked when something stops you. If a person asks you something in your terminal, answer them there."

// writeItemSayRefused answers a say that itemSayRefused refused.
func writeItemSayRefused(w http.ResponseWriter) {
	small.WriteJSONErr(w, http.StatusForbidden, small.ErrString(itemSayRefusal))
}

// itemResultKey is the notice key of an item's result: the card, the generation of its session and the word. A
// re-delivery of the same result is the same key, so it is one notice however the words differ. A `blocked` is a
// different word, because a worker that said it was blocked and later finished has two things to tell its launcher.
func itemResultKey(taskID string, generation int, status string) string {
	word := "result"
	if status == ReportBlocked {
		word = ReportBlocked
	}
	return taskID + "/" + itoa(generation) + "/" + word
}
