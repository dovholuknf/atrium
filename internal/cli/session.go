package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dovholuknf/atrium/internal/daemon"
)

// A session opening and closing, reported to the board. SessionStart puts up a card before the first tool call, and
// SessionEnd says a session is over when nothing else would.

// sessionInput is the part of Claude Code's payload this reads.
type sessionInput struct {
	CWD       string `json:"cwd"`
	SessionID string `json:"session_id"`
	Source    string `json:"source"`
	// TranscriptPath is where the runner is writing this conversation. A session id is only resumable once there is
	// one.
	TranscriptPath string `json:"transcript_path"`
	// Reason says why a session ended. After `clear` and `resume` another starts at once in the same place.
	Reason string `json:"reason"`
	// Trigger says what caused a compaction: `auto` or `manual`. Recorded only.
	Trigger string `json:"trigger"`
}

func newSession() *cobra.Command {
	var event, name, hubURL, runner string
	c := &cobra.Command{
		Use:   "session",
		Short: "Report that this session started or ended. Run by a harness, not by hand.",
		Long: "Posts one session event to the daemon and exits. Meant to be registered as " +
			"SessionStart and SessionEnd in the hooks file of whichever runner is starting: " +
			"Claude Code's settings.json, or codex's hooks.json.\n\n" +
			"It never fails a session: whatever goes wrong, it exits 0.",
		SilenceUsage:  true,
		SilenceErrors: true,
		// See newHook: an unknown flag is not a reason to fail a session.
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		Annotations:        map[string]string{runnerHook: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if borrowedByCursor(runner) {
				return nil
			}
			reported := reportSession(hubURL, event, name, runner)
			if interactive() {
				addr, source := hubAddressFrom(hubURL)
				fmt.Fprintf(cmd.OutOrStdout(),
					"posted %q to %s/session as %q, runner pid %d\naddress came from %s\n",
					event, addr, reported.agent, reported.pid, source)
			} else if reported.context != "" {
				fmt.Fprintln(cmd.OutOrStdout(), sessionContext(reported.context))
			}
			if reported.warn != "" {
				fmt.Fprintln(cmd.OutOrStdout(), string(hookWarning(sessionHookEvents[reported.event], runner, reported.warn)))
			}
			return nil
		},
	}
	c.Flags().StringVar(&event, "event", "start", "start, end or compact")
	c.Flags().StringVar(&name, "name", "", "what this session calls itself (default: the directory name)")
	c.Flags().StringVar(&hubURL, "url", "", "atrium agent address (default: $ATRIUM_HUB_URL or localhost:7777)")
	c.Flags().StringVar(&runner, "runner", "",
		"which harness is reporting (default: $ATRIUM_RUNNER, then claude)")
	return c
}

// whichRunner is the harness a hook is reporting for: the environment, which names the row, then the flag, which only
// knows the runner, then claude.
func whichRunner(flag string) string {
	for _, s := range []string{os.Getenv("ATRIUM_RUNNER"), flag} {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			return s
		}
	}
	return "claude"
}

// sessionReport is what was sent, for the interactive line. Nothing on the hook
// path reads it.
type sessionReport struct {
	agent   string
	pid     int
	context string
	// event and warn say what to tell the session when atrium could not be reached.
	event string
	warn  string
}

// sessionHookEvents are the claude hook events behind each session event.
var sessionHookEvents = map[string]string{"start": "SessionStart", "end": "SessionEnd", "compact": "PreCompact"}

func reportSession(hubURL, event, name, runner string) sessionReport {
	start := time.Now()
	var out sessionReport
	if strings.EqualFold(os.Getenv("ATRIUM_PERM_GATE"), "off") {
		return out
	}
	// `session-start` is what the board's hook list calls this, and somebody
	// reading that list will type it. Both spellings mean the same thing.
	switch strings.ToLower(strings.TrimSpace(event)) {
	case "start", "session-start":
		event = "start"
	case "end", "session-end":
		event = "end"
	case "compact", "pre-compact":
		event = "compact"
	default:
		return out
	}

	var in sessionInput
	if raw := readStdin(); len(raw) > 0 {
		_ = json.Unmarshal(raw, &in)
	}

	// Another start follows at once, and reporting an end would make the card flicker through finished.
	if event == "end" && !daemon.EndsTheSession(in.Reason) {
		return out
	}

	cwd := in.CWD
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	// A session atrium did not launch identifies itself by directory, as the permission hook does, or it would appear
	// under two names.
	agent, nameSource := hookAgent(name, cwd)
	if agent == "" {
		return out
	}
	out.agent = agent
	out.pid = runnerPID()

	body, err := json.Marshal(map[string]any{
		"agent": agent,
		"event": event,
		// "dir" when the name above was made up from the directory. See hookAgent.
		"name_source": nameSource,
		"runner":      whichRunner(runner),
		"cwd":         filepath.ToSlash(cwd),
		"pid":         out.pid,
		"task_id":     os.Getenv("ATRIUM_TASK_ID"),
		"resume":      in.SessionID,
		"source":      in.Source,
		"reason":      in.Reason,
		"trigger":     in.Trigger,
		// Answered here, because the file is on this machine and the daemon may not be.
		"resumable": hasTranscript(in.TranscriptPath),
	})
	if err != nil {
		return out
	}

	left := hookLeft(start)
	if event == "end" {
		// Claude Code cancels a SessionEnd hook after 1.5s, which would lose the warning.
		left = min(left, time.Second)
	}
	client := hookClient(left)
	addr, src := hubAddressFrom(hubURL)
	if src == hubSourceDefault {
		return out
	}
	resp, err := client.Post(addr+"/session", "application/json", bytes.NewReader(body))
	if err != nil {
		out.event, out.warn = event, unreachable("session --event "+event, addr, err)
		return out
	}
	defer resp.Body.Close()
	if event == "start" && whichRunner(runner) == "claude" {
		var answer struct {
			Context string `json:"context"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&answer) == nil {
			out.context = answer.Context
		}
	}
	return out
}

// sessionContext is what a SessionStart hook prints so the harness hands it to the model.
func sessionContext(text string) string {
	b, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "SessionStart", "additionalContext": text,
	}})
	if err != nil {
		return ""
	}
	return string(b)
}

// hasTranscript reports whether a conversation has been written. Storing an id with none behind it would replace a real
// conversation with one that cannot resume. Unknown counts as yes.
func hasTranscript(path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return true
	}
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	return fi.Size() > 0
}
