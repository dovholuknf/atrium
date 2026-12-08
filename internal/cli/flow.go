package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dovholuknf/atrium/internal/hubstore"
)

// `atrium flow`: the merge flow kept on the hub, what atrium_flow did, over /_hub/flow. Like `atrium backlog` it asks
// the hub's board, and from another room it asks through this room's link, which stamps who is asking. Roles, the
// repo, the mock stages and the epoch are written only on the hub's machine. See internal/link/flow.go.

func flowCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "flow",
		Short: "The merge flow on the hub: roles, item stages, mock reviews, checks, the epoch and what each room runs",
		Long: "Stages, in order: idea, designed, mocked, mock-reviewed, approved, implementing, implemented, merged,\n" +
			"tested, deployed, pushed-by-clint. A stage only moves forward, and approved is the human's Approve on the\n" +
			"board. Roles are orchestrator, tester and director.",
	}
	c.AddCommand(flowRolesCmd(), flowRoleCmd("set"), flowRoleCmd("clear"), flowItemsCmd(), flowItemCmd(),
		flowStageCmd(), flowMockStagesCmd(), flowMockReviewCmd(), flowMockReviewsCmd(), flowChecksCmd(),
		flowCheckCmd(), flowEpochCmd(), flowEpochOpenCmd(), flowEpochCloseCmd(), flowRepoCmd(), flowDeploysCmd(),
		flowDeployCmd())
	return c
}

// flowAsk is one flow request, the answer printed as JSON.
func flowAsk(cmd *cobra.Command, method, path string, body map[string]any) error {
	if body != nil {
		body["by"] = reportsBy()
	}
	var out json.RawMessage
	if err := backlogCall("", method, path, body, &out); err != nil {
		return err
	}
	pretty, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), string(pretty))
	return nil
}

func flowQuery(k, v string) string {
	if v = strings.TrimSpace(v); v == "" {
		return ""
	}
	return "?" + k + "=" + url.QueryEscape(v)
}

func flowRolesCmd() *cobra.Command {
	return &cobra.Command{
		Use: "roles [role]", Short: "Who holds each role, or one", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			role := ""
			if len(args) == 1 {
				role = args[0]
			}
			return flowAsk(cmd, http.MethodGet, "/_hub/flow/roles"+flowQuery("role", role), nil)
		},
	}
}

func flowRoleCmd(do string) *cobra.Command {
	return &cobra.Command{
		Use: "role-" + do + " <role> <room> <card id>", Short: "Name or release a role's holder. On the hub's machine",
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return flowAsk(cmd, http.MethodPost, "/_hub/flow/roles",
				map[string]any{"do": do, "role": args[0], "room": args[1], "card": args[2]})
		},
	}
}

func flowItemsCmd() *cobra.Command {
	var stage string
	c := &cobra.Command{
		Use: "items", Short: "The items in the flow", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return flowAsk(cmd, http.MethodGet, "/_hub/flow/items"+flowQuery("stage", stage), nil)
		},
	}
	c.Flags().StringVar(&stage, "stage", "", "only items at this stage")
	return c
}

func flowItemCmd() *cobra.Command {
	return &cobra.Command{
		Use: "item <id>", Short: "One item, with what git and the recorded checks and deploys say of it",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return flowAsk(cmd, http.MethodGet, "/_hub/flow/items/"+url.PathEscape(args[0]), nil)
		},
	}
}

func flowStageCmd() *cobra.Command {
	var branch, sha, note string
	var ui bool
	c := &cobra.Command{
		Use:   "stage <id> <stage>",
		Short: "Report an item's stage. A UI item goes mocked, mock-reviewed, approved before implementing",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return flowAsk(cmd, http.MethodPost, "/_hub/flow/items/"+url.PathEscape(args[0]), map[string]any{
				"stage": args[1], "branch": branch, "sha": sha, "note": note, "ui": ui})
		},
	}
	c.Flags().StringVar(&branch, "branch", "", "the branch the work is on")
	c.Flags().StringVar(&sha, "sha", "", "the commit")
	c.Flags().StringVar(&note, "note", "", "one line, or where the doc is")
	c.Flags().BoolVar(&ui, "ui", false, "the item is a UI item, never turned off")
	return c
}

func flowMockStagesCmd() *cobra.Command {
	return &cobra.Command{
		Use: "mock-stages [on|off]", Short: "Read or set the experimental mock stages, off by default. Set on the hub's machine",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return flowAsk(cmd, http.MethodGet, "/_hub/flow/mock-stages", nil)
			}
			on := strings.ToLower(args[0])
			if on != "on" && on != "off" {
				return fmt.Errorf("%q is not on or off", args[0])
			}
			return flowAsk(cmd, http.MethodPost, "/_hub/flow/mock-stages", map[string]any{"on": on == "on"})
		},
	}
}

func flowMockReviewCmd() *cobra.Command {
	var ref, shots, note string
	c := &cobra.Command{
		Use:   "mock-review <id> <ready|not-ready>",
		Short: "Record a verdict on an item's mock, by a card that did not report it mocked. ready moves it to mock-reviewed",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return flowAsk(cmd, http.MethodPost, "/_hub/flow/mock-reviews/"+url.PathEscape(args[0]), map[string]any{
				"mockref": ref, "verdict": args[1], "shots": shots, "note": note})
		},
	}
	c.Flags().StringVar(&ref, "ref", "", "the link or branch of the mock that was reviewed")
	c.Flags().StringVar(&shots, "shots", "", "the screenshots, desktop and phone")
	c.Flags().StringVar(&note, "note", "", "one line")
	return c
}

func flowMockReviewsCmd() *cobra.Command {
	return &cobra.Command{
		Use: "mock-reviews <id>", Short: "The verdicts on an item's mock", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return flowAsk(cmd, http.MethodGet, "/_hub/flow/mock-reviews/"+url.PathEscape(args[0]), nil)
		},
	}
}

func flowChecksCmd() *cobra.Command {
	var sha string
	c := &cobra.Command{
		Use: "checks", Short: "The checks recorded, newest first", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return flowAsk(cmd, http.MethodGet, "/_hub/flow/checks"+flowQuery("sha", sha), nil)
		},
	}
	c.Flags().StringVar(&sha, "sha", "", "only this commit")
	return c
}

func flowCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use: "check <sha> <name> <pass|fail|timeout>", Short: "Record that a check passed, failed or timed out on a sha",
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return flowAsk(cmd, http.MethodPost, "/_hub/flow/checks",
				map[string]any{"sha": args[0], "name": args[1], "result": args[2]})
		},
	}
}

func flowEpochCmd() *cobra.Command {
	return &cobra.Command{
		Use: "epoch", Short: "The open epoch, the latest ones, and the commits to replay for a reset of claude/main onto main",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return flowAsk(cmd, http.MethodGet, "/_hub/flow/epoch", nil)
		},
	}
}

func flowEpochOpenCmd() *cobra.Command {
	var sha string
	c := &cobra.Command{
		Use: "epoch-open", Short: "The operator fetched claude/main, at --sha or where it is now. On the hub's machine",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return flowAsk(cmd, http.MethodPost, "/_hub/flow/epoch", map[string]any{"do": "open", "sha": sha})
		},
	}
	c.Flags().StringVar(&sha, "sha", "", "the commit claude/main was fetched at")
	return c
}

func flowEpochCloseCmd() *cobra.Command {
	var branch, expect string
	c := &cobra.Command{
		Use:   "epoch-close",
		Short: "The orchestrator only: give the branch with the plan's commits replayed on main, and the hub moves claude/main",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := flowOrchestrator(); err != nil {
				return err
			}
			return flowAsk(cmd, http.MethodPost, "/_hub/flow/epoch",
				map[string]any{"do": "close", "branch": branch, "expect": expect})
		},
	}
	c.Flags().StringVar(&branch, "branch", "", "the branch with the replayed commits. none for a plan with nothing to replay")
	c.Flags().StringVar(&expect, "expect", "", "the old_tip of the plan you replayed, so a landing since is caught")
	return c
}

// flowOrchestrator refuses a session that is not the card the hub has recorded as the orchestrator. The operator, with
// no session name, is not a session.
func flowOrchestrator() error {
	me, room := backlogFiler()
	if me == "" {
		return nil
	}
	var held struct {
		Roles []hubstore.RoleHolder `json:"roles"`
	}
	if err := backlogCall("", http.MethodGet, "/_hub/flow/roles?role="+hubstore.RoleOrchestrator, nil, &held); err != nil {
		return err
	}
	id := strings.TrimSpace(os.Getenv("ATRIUM_TASK_ID"))
	for _, h := range held.Roles {
		if id != "" && h.Card == id && strings.EqualFold(h.Room, room) {
			return nil
		}
	}
	return errors.New("only the orchestrator closes an epoch, and the hub has recorded another card (or none) as the orchestrator")
}

func flowRepoCmd() *cobra.Command {
	return &cobra.Command{
		Use: "repo [host/owner/repo]", Short: "The hub repository stages are read from. Set on the hub's machine",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return flowAsk(cmd, http.MethodGet, "/_hub/flow/repo", nil)
			}
			return flowAsk(cmd, http.MethodPost, "/_hub/flow/repo", map[string]any{"repo": args[0]})
		},
	}
}

func flowDeploysCmd() *cobra.Command {
	return &cobra.Command{
		Use: "deploys", Short: "The sha each room runs", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return flowAsk(cmd, http.MethodGet, "/_hub/flow/deploys", nil)
		},
	}
}

func flowDeployCmd() *cobra.Command {
	return &cobra.Command{
		Use: "deploy <room> <sha>", Short: "Record that a room now runs a sha. From a room's link, the room is that room",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return flowAsk(cmd, http.MethodPost, "/_hub/flow/deploys", map[string]any{"room": args[0], "sha": args[1]})
		},
	}
}
