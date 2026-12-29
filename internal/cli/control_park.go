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

// Restarting the daemon kills every supervised process, so the other working sessions are told and waited for first.

// parkWait is how long to give a busy agent to reach a stopping point: a long tool call, since the message lands on the
// next one.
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
	// Idle is how long since this card last did anything, in seconds.
	Idle     int `json:"idle_seconds"`
	Activity *struct {
		What string `json:"what"`
		Tool string `json:"tool"`
	} `json:"activity"`
}

// parkIdleAfter is how long, in seconds, without activity means a session is not working. Activity is written when a
// tool starts and not cleared when a turn ends.
const parkIdleAfter = 120

// meID is the card this control server belongs to, so the caller does not wait for itself. The daemon puts
// ATRIUM_TASK_ID in every runner's environment.
func meID(ctx context.Context) string { return strings.TrimSpace(cardEnv(ctx, "ATRIUM_TASK_ID")) }

// busyAgents lists supervised sessions that are working, excluding the caller. By live activity, not by `running`,
// which only says where a card is filed.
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
		// Waiting on a human is a safe moment.
		if t.Status == "needs-input" || t.Status == "needs-permission" {
			continue
		}
		// These never move back to `needs-input` on their own, so counting them as busy would block a restart for ever.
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
		// Stale: nothing writes when a turn ends.
		if t.Idle > parkIdleAfter {
			continue
		}
		// Nothing heard recently counts as busy: it might be working.
		busy = append(busy, busyCard{
			ID: t.ID, Title: t.DisplayTitle, Status: t.Status, Doing: doing,
		})
	}
	sort.Slice(busy, func(i, j int) bool { return busy[i].Title < busy[j].Title })
	return busy, nil
}

// tellToPark queues a message asking a session to stop at a safe point. Queued and not typed, since a human may be
// typing there. It blocks the session's next tool call.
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

// parkAgents tells everything that is working to stop, then waits. It returns whoever was still busy, for the caller to
// decide. Once told, only a running tool counts, because reading the message is itself activity.
func parkAgents(ctx context.Context, board, why string, wait time.Duration) ([]busyCard, []string, error) {
	busy, err := busyAgentsBut(board, meID(ctx))
	if err != nil {
		return nil, nil, err
	}
	if len(busy) == 0 {
		return nil, nil, nil
	}

	// Told once, or every poll would queue another copy.
	var told []string
	for _, b := range busy {
		if err := tellToPark(board, b.ID, why); err != nil {
			// Not fatal: the wait below still gives it a chance to finish.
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

// stillHoldingSomething keeps only the sessions mid-tool, or with no activity reported at all, since that might be
// work. See `parkAgents`.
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
