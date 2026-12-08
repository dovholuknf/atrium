package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// `atrium restart`, `atrium deploy`, and `atrium restart-pty-host` from a session: what restart_atrium, atrium_deploy
// and restart_pty_host did, asked of the hub through this room's link, which names the caller. A restart is only of
// this room. See internal/link/toolask.go.

// hubTool is one POST to the hub through this room's link.
func hubTool(path string, body, out any) error {
	me := strings.TrimSpace(os.Getenv("ATRIUM_AGENT_NAME"))
	err := askFor(context.Background(), hubAskWait, http.MethodPost, "/v1/hub/ask",
		map[string]any{"from": me, "method": http.MethodPost, "path": path, "body": body}, out)
	if olderRoom(err) {
		return errors.New("this room predates asking the hub for a restart or a deploy. update the room")
	}
	return err
}

type hubRestartAnswer struct {
	Scheduled bool   `json:"scheduled"`
	Room      string `json:"room"`
	Note      string `json:"note"`
}

func newRestartCmd() *cobra.Command {
	var why string
	var wait int
	var force, immediate, local bool
	c := &cobra.Command{
		Use:   "restart",
		Short: "Wind this room down and bring it straight back on the same database, through the hub.",
		Long: "Scheduled, not immediate: it returns at once and the room restarts a moment later. Working sessions are\n" +
			"asked to wrap up and each gets a wake for when it is back, then the restart goes ahead. A session on this\n" +
			"room goes down with it, so say nothing further that turn. --immediate skips the wrap-up and parks the\n" +
			"working cards instead, and with it --force restarts even if some are still busy.\n\n" +
			"--local, for when the hub cannot be reached, parks the working cards and restarts this machine's daemon\n" +
			"with a detached restarter, as atrium control did.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w := cmd.OutOrStdout()
			if local {
				_, out, err := restartHandler(cmd.Context(), nil, RestartInput{Why: why, Force: force, WaitSeconds: wait})
				if err != nil {
					return err
				}
				fmt.Fprintln(w, out.Note)
				if !out.Scheduled {
					return errAlreadySaid
				}
				return nil
			}
			var out hubRestartAnswer
			if err := hubTool("/_hub/restart", map[string]any{"why": why, "force": force, "wait_seconds": wait,
				"immediate": immediate}, &out); err != nil {
				return fmt.Errorf("%w. --local restarts this machine's daemon without the hub", err)
			}
			fmt.Fprintln(w, out.Note)
			return nil
		},
	}
	c.Flags().StringVar(&why, "why", "", "what this restart is for, told to the working sessions")
	c.Flags().IntVar(&wait, "wait", 0, "seconds to wait for working sessions (default: the room's setting)")
	c.Flags().BoolVar(&force, "force", false, "restart even if some sessions are still working")
	c.Flags().BoolVar(&immediate, "immediate", false, "skip the wrap-up and its wakes")
	c.Flags().BoolVar(&local, "local", false, "restart this machine's daemon without the hub")
	return c
}

// restartPtyHostScheduled is `atrium restart-pty-host` from a session: through the hub, so it returns before the
// room ends the runner the session is in.
func restartPtyHostScheduled(cmd *cobra.Command, why string, wait int, immediate bool) error {
	var out hubRestartAnswer
	if err := hubTool("/_hub/restart-pty-host", map[string]any{"why": why, "wait_seconds": wait,
		"immediate": immediate}, &out); err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), out.Note)
	return nil
}

// deployChunk is one `wait` asked of the hub, under the room relay's 45 seconds. The verb asks again until its limit.
const deployChunk = 30 * time.Second

func newDeployCmd() *cobra.Command {
	var room, why, sha string
	var exempt []string
	var maxWait int
	c := &cobra.Command{
		Use:   "deploy <request|start|wait|cancel|status>",
		Short: "Ask for a room deploy, or, as the deploy owner, hold the room, wait for it to go quiet, or call it off.",
		Long: "request (anyone): records why you need the room redeployed and tells the deploy owner once. Keep working:\n" +
			"you are held when the deploy starts and woken after it.\n\n" +
			"The deploy owner runs the rest. start holds the room: every other card's next tool call is refused and\n" +
			"messages between agents are held. wait blocks until the room is quiet, at most --max seconds. Then run the\n" +
			"deploy. The room lifts its own hold when it comes back and wakes every held card. cancel lifts the hold with\n" +
			"no restart.\n\n" +
			"status (anyone): the waiting requests, the hold, and who is busy.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			action := args[0]
			body := map[string]any{"action": action, "room": room, "why": why, "sha": sha, "exempt": exempt}
			var out struct {
				Room  string            `json:"room"`
				State string            `json:"state"`
				Owner string            `json:"owner"`
				Note  string            `json:"note"`
				Busy  []json.RawMessage `json:"busy"`
			}
			raw := json.RawMessage{}
			deadline := time.Now().Add(time.Duration(maxWait) * time.Second)
			for {
				if action == "wait" {
					left := time.Until(deadline)
					if left > deployChunk {
						left = deployChunk
					}
					body["max_seconds"] = int(left / time.Second)
				}
				if err := hubTool("/_hub/deploy", body, &raw); err != nil {
					return err
				}
				if err := json.Unmarshal(raw, &out); err != nil {
					return err
				}
				if action != "wait" || out.State != "busy" || time.Until(deadline) < 5*time.Second {
					break
				}
			}
			pretty, _ := json.MarshalIndent(raw, "", "  ")
			fmt.Fprintln(cmd.OutOrStdout(), string(pretty))
			return nil
		},
	}
	c.Flags().StringVar(&room, "room", "", "the room to deploy (default: your own)")
	c.Flags().StringVar(&why, "why", "", "request: what the deploy is for. cancel: why it is called off")
	c.Flags().StringVar(&sha, "sha", "", "request: the commit you need live")
	c.Flags().StringArrayVar(&exempt, "exempt", nil, "start: a card the deploy itself needs, never held. up to three")
	c.Flags().IntVar(&maxWait, "max", 600, "wait: seconds to wait for the room to go quiet")
	return c
}

func newRecordCmd() *cobra.Command {
	var command, result, logText, logFile string
	var dur float64
	c := &cobra.Command{
		Use:   "record --cmd <command> --result <pass|fail> [--log-file <file>]",
		Short: "Record a test run against the item you work on, pinned to the commit your directory is at now.",
		Long: "Run it after the tests, with the command, pass or fail, and the log. Commit first: atrium reads the commit\n" +
			"your directory is at right now and says so if there are uncommitted changes. You cannot name a commit or\n" +
			"record a review. Refused when your directory is on a branch that is not the item's. A test you report is\n" +
			"shown as reported and does not make the item ready: only a test atrium ran or saw does. --log is the\n" +
			"output as text, up to 512 KB, or --log-file a file inside your directory, which atrium copies.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var out struct {
				Item   string `json:"item"`
				AtSHA  string `json:"at_sha"`
				Dirty  bool   `json:"dirty"`
				Tested string `json:"tested"`
				Note   string `json:"note"`
			}
			if err := hubTool("/_hub/record", map[string]any{"cmd": command, "result": result, "duration_s": dur,
				"log": logText, "log_file": logFile}, &out); err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			dirty := ""
			if out.Dirty {
				dirty = ", with uncommitted changes"
			}
			fmt.Fprintf(w, "recorded on %s at %s%s: %s\n", out.Item, out.AtSHA, dirty, out.Tested)
			if out.Note != "" {
				fmt.Fprintln(w, out.Note)
			}
			return nil
		},
	}
	c.Flags().StringVar(&command, "cmd", "", "the command you ran, up to 300 bytes")
	c.Flags().StringVar(&result, "result", "", "pass or fail")
	c.Flags().Float64Var(&dur, "duration", 0, "how many seconds the run took")
	c.Flags().StringVar(&logText, "log", "", "the output of the run, as text")
	c.Flags().StringVar(&logFile, "log-file", "", "a log file inside your own directory")
	return c
}

func newPromptCmd() *cobra.Command {
	var version int
	c := &cobra.Command{
		Use:   "prompt [<name>]",
		Short: "The prompt library: named task recipes on the hub. With no name, each one's name and summary.",
		Long: "Follow a prompt when a brief says \"follow the prompt <name>\". Fill-in fields such as FEATURE or OUT sit at the\n" +
			"top of the text. A prompt is the hub document prompt-<name>: publish one with the title \"prompt <name>\".",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{"action": "list"}
			if len(args) == 1 {
				body = map[string]any{"action": "get", "name": args[0], "version": version}
			}
			var out struct {
				Prompts []struct {
					Name    string `json:"name"`
					Summary string `json:"summary"`
				} `json:"prompts"`
				Text string `json:"text"`
			}
			if err := hubTool("/_hub/prompt", body, &out); err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if len(args) == 1 {
				fmt.Fprintln(w, strings.TrimRight(out.Text, "\n"))
				return nil
			}
			for _, p := range out.Prompts {
				fmt.Fprintf(w, "%s  %s\n", p.Name, p.Summary)
			}
			return nil
		},
	}
	c.Flags().IntVar(&version, "version", 0, "an older version. default the newest")
	return c
}
