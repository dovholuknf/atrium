package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Not pulling the rug out from under other agents.
//
// Restarting the daemon closes every pseudo terminal it owns, and closing a
// terminal kills the process attached to it. For the session that ASKED for the
// restart that is understood and expected: it said so, and it comes back from
// its resume id. For every other supervised session it is a process killed
// mid-thought, and the cost is not symmetric with the benefit: the restart can
// wait ninety seconds and a half-written file cannot be un-written.
//
// So a restart asks first. Anything atrium owns that is working gets told what
// is about to happen and is given a chance to reach a stopping point.
//
// ONLY SESSIONS ATRIUM OWNS. A session running in a terminal somebody opened
// themselves survives a restart entirely: nothing here kills it, so nothing
// here has to warn it.

// parkWait is how long to give a busy agent to reach a stopping point.
//
// Ninety seconds because that is a long tool call, not a long turn. Waiting
// for a whole turn would mean waiting minutes for a session that is going to
// keep working regardless, and the message queued below is delivered at the
// next tool call rather than at the end of the turn.
const parkWait = 90 * time.Second

// parkPoll is how often to ask whether they have settled.
const parkPoll = 2 * time.Second

// busyCard is one supervised session that is doing something.
type busyCard struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Doing  string `json:"doing,omitempty"`
}

type cardView struct {
	ID           string `json:"id"`
	DisplayTitle string `json:"display_title"`
	Status       string `json:"status"`
	Supervised   bool   `json:"supervised"`
	// Idle is how long since this card last did anything, in seconds. What
	// makes stale activity distinguishable from live activity, which is the
	// difference between a session that is working and one that stopped
	// without saying so.
	Idle     int `json:"idle_seconds"`
	Activity *struct {
		What string `json:"what"`
		Tool string `json:"tool"`
	} `json:"activity"`
}

// parkIdleAfter is how long without activity means a session is not working.
//
// Activity is reported by a PreToolUse hook, so it is written when a tool
// STARTS and nothing writes when the turn ends. A session that stopped an hour
// ago therefore still reads as `thinking` forever, and a restart that treats
// that as busy waits for something that already finished.
//
// Two minutes is longer than any single tool call that is not a build, and
// short enough that it does not hold up a restart for a session that has gone.
const parkIdleAfter = 120

// meID is the card this control server belongs to, when it belongs to one.
//
// The daemon puts `ATRIUM_TASK_ID` in every runner's environment, and an MCP
// server is a child of that runner, so it inherits it. That is what makes
// "everyone except me" answerable at all: without it the caller would be
// counted among the busy sessions it is waiting for, and a restart requested by
// a working agent could never proceed.
func meID(ctx context.Context) string { return strings.TrimSpace(cardEnv(ctx, "ATRIUM_TASK_ID")) }

// busyAgents lists supervised sessions that are working, excluding the caller.
//
// `running` is not the test. A card sits in `running` from the moment it
// starts until something moves it, so it says where the card is filed rather
// than whether a process is mid-tool. What is asked instead is whether the
// daemon believes it is DOING something right now, which is the live activity
// it tracks in memory, plus the status for the case where activity is unknown
// because a session has no hooks installed.
func busyAgents(board string) ([]busyCard, error) {
	return busyAgentsBut(board, meID(context.Background()))
}

// busyAgentsBut is busyAgents leaving out the card me, the caller.
func busyAgentsBut(board, me string) ([]busyCard, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Get(board + "/v1/tasks")
	if err != nil {
		return nil, fmt.Errorf("could not ask the board what is running: %w", err)
	}
	defer res.Body.Close()

	var body struct {
		Tasks []cardView `json:"tasks"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("could not read the board's answer: %w", err)
	}

	var busy []busyCard
	for _, t := range body.Tasks {
		// Only what the restart will actually kill.
		if !t.Supervised {
			continue
		}
		if me != "" && t.ID == me {
			continue
		}
		// Waiting on a human is the definition of a safe moment: the model is
		// not running, nothing is half written, and it will be resumed rather
		// than interrupted.
		if t.Status == "needs-input" || t.Status == "needs-permission" {
			continue
		}
		// A SESSION THAT SAID IT WAS OVER IS NOT WORKING.
		//
		// `done` and `dead` are terminal, and `paused` is the operator having
		// put the work down. None of them is a session mid-tool, and a card in
		// one of them never moves back to `needs-input` on its own, so
		// counting them as busy made them busy FOREVER: the restart asked them
		// to stop, they replied, replying is a turn, a turn sets activity, and
		// activity is what the check reads. Asking a session to stop was the
		// thing keeping it busy.
		if t.Status == "done" || t.Status == "dead" || t.Status == "paused" {
			continue
		}
		doing := ""
		if t.Activity != nil && t.Activity.What != "" {
			doing = t.Activity.What
			if t.Activity.Tool != "" {
				doing = t.Activity.What + " " + t.Activity.Tool
			}
		}
		// STALE ACTIVITY IS NOT ACTIVITY. It is written when a tool starts and
		// nothing writes when a turn ends, so a session that stopped an hour
		// ago still reads as `thinking`. Waiting on that is waiting for
		// something that already happened.
		if t.Idle > parkIdleAfter {
			continue
		}
		// No activity and not waiting means atrium has heard nothing recently.
		// Counted as busy rather than idle: the whole point is to not kill
		// something that might be working, and "I cannot tell" is not "it is
		// safe".
		busy = append(busy, busyCard{
			ID: t.ID, Title: t.DisplayTitle, Status: t.Status, Doing: doing,
		})
	}
	sort.Slice(busy, func(i, j int) bool { return busy[i].Title < busy[j].Title })
	return busy, nil
}

// tellToPark queues a message asking a session to stop at a safe point.
//
// QUEUED, not typed, which is the rule everywhere in atrium and matters most
// here: the target's terminal may have a human mid-command in it. The message
// is delivered as a BLOCK on the session's next tool call, which is the only
// mechanism that actually interrupts a working agent, and the block carries
// the text so the model reads it as somebody talking rather than as a policy
// refusal.
func tellToPark(board, id, why string) error {
	text := "atrium is about to restart, so this terminal is going to close. " +
		"Stop at a safe point NOW: finish or abandon the edit you are in the middle of, " +
		"do not start anything new, and do not run another tool. " +
		"Your conversation is kept and you will be resumed."
	if strings.TrimSpace(why) != "" {
		text += " The restart is for: " + strings.TrimSpace(why) + "."
	}
	payload, _ := json.Marshal(map[string]string{"text": text})

	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Post(board+"/v1/tasks/"+id+"/message",
		"application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("the board refused the message: %s", res.Status)
	}
	return nil
}

// parkAgents tells everything that is working to stop, then waits for it.
//
// Returns whoever was still busy when the wait ran out, so the caller can
// decide. It does NOT decide: refusing to restart and restarting anyway are
// both reasonable and the difference is whether somebody said `force`.
//
// ONCE TOLD, ONLY A TOOL COUNTS. This is the rule that stops the wait from
// being self-defeating, and it took an hour of a restart refusing to notice.
//
// Telling a session to stop MAKES IT THINK. It reads the message, writes a
// sentence saying it has stopped, and that turn is activity, and activity is
// what the check reads. So the more politely a session obeys, the more it looks
// like it is working, and each retry sends another message and starts the loop
// again.
//
// After a session has been told, the question narrows to the one that matters:
// is anything HALF WRITTEN. A session mid-tool may have a file open. A session
// thinking has nothing on disk it would lose, and the message it was sent says
// in as many words not to start another tool, so a session that obeyed is
// exactly one that is not mid-tool.
func parkAgents(ctx context.Context, board, why string, wait time.Duration) ([]busyCard, []string, error) {
	busy, err := busyAgentsBut(board, meID(ctx))
	if err != nil {
		return nil, nil, err
	}
	if len(busy) == 0 {
		return nil, nil, nil
	}

	// Told once, up front, all of them. A message per poll would queue a dozen
	// copies of the same sentence in front of a session that is about to be
	// interrupted anyway.
	var told []string
	for _, b := range busy {
		if err := tellToPark(board, b.ID, why); err != nil {
			// Not fatal. A session that cannot be told is a session that gets
			// interrupted, which is the situation without any of this, and the
			// wait below still gives it a chance to finish on its own.
			continue
		}
		told = append(told, b.Title)
	}

	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		time.Sleep(parkPoll)
		busy, err = busyAgentsBut(board, meID(ctx))
		if err != nil {
			// The board went away while waiting, which means the thing being
			// waited for is already over.
			return nil, told, nil
		}
		busy = stillHoldingSomething(busy)
		if len(busy) == 0 {
			return nil, told, nil
		}
	}
	return stillHoldingSomething(busy), told, nil
}

// stillHoldingSomething keeps only the sessions that have work in flight,
// which after a park message means mid-tool.
//
// See the header on `parkAgents` for why thinking stops counting once a
// session has been asked to stop. A session with no activity reported at all
// still counts, because "I cannot tell" is not "it is safe" and that direction
// has not changed.
func stillHoldingSomething(busy []busyCard) []busyCard {
	var out []busyCard
	for _, b := range busy {
		if b.Doing == "thinking" {
			continue
		}
		out = append(out, b)
	}
	return out
}

// describe is the list of who is busy, as one readable line per session.
func describe(busy []busyCard) string {
	parts := make([]string, 0, len(busy))
	for _, b := range busy {
		s := b.Title
		if b.Doing != "" {
			s += " (" + b.Doing + ")"
		} else {
			s += " (" + b.Status + ")"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}
