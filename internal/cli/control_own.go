package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// `atrium proc start`, `atrium port`, `atrium own` and `atrium overlay`: what a card's agent starts, recorded on the
// card's inventory so closing the card stops and frees it. The room does the work (internal/api/cardports.go). Item
// r-card-procs-ports.

// myCardPath is a path under the calling session's own card, or an error for a session with no card.
func myCardPath(ctx context.Context, tail string) (string, error) {
	me := meID(ctx)
	if me == "" {
		return "", fmt.Errorf("this session has no card (ATRIUM_TASK_ID is not set), so there is nothing to record it on")
	}
	return "/v1/tasks/" + url.PathEscape(me) + tail, nil
}

// cardAsk is one POST under the caller's own card, the answer printed as JSON.
func cardAsk(cmd *cobra.Command, wait time.Duration, tail string, body any) error {
	path, err := myCardPath(context.Background(), tail)
	if err != nil {
		return err
	}
	var out json.RawMessage
	if err := askFor(context.Background(), wait, http.MethodPost, path, body, &out); err != nil {
		return err
	}
	pretty, _ := json.MarshalIndent(out, "", "  ")
	fmt.Fprintln(cmd.OutOrStdout(), string(pretty))
	return nil
}

func newProcCmd() *cobra.Command {
	c := &cobra.Command{Use: "proc", Short: "Processes your card owns"}
	var cwd, name string
	start := &cobra.Command{
		Use:   "start [--cwd <dir>] [--name <name>] -- <program> [args...]",
		Short: "Start a long-running process the room owns for your card: a controller, a dev server, a watcher",
		Long: "It runs in the background in a group of its own, its output goes to a log named for your card, and it is\n" +
			"recorded on your card at once, so closing the card stops it with everything it started. A context cycle or\n" +
			"a restart of your runner leaves it running. Answers its pid and its log. --cwd defaults to your worktree and\n" +
			"must be inside it or the scratch folder. Get its ports from `atrium port` first. Not for builds or tests or\n" +
			"anything you wait on: run those yourself.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cardAsk(cmd, 30*time.Second, "/proc", map[string]any{"argv": args, "cwd": cwd, "name": name})
		},
	}
	start.Flags().StringVar(&cwd, "cwd", "", "absolute folder to run in, inside your worktree")
	start.Flags().StringVar(&name, "name", "", "a short name, used in the log file's name")
	c.AddCommand(start)
	return c
}

func newPortCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "port [count]",
		Short: "Free TCP ports from the room's range, recorded on your card until it closes. 1 to 20, default 1",
		Long: "Skips ports Windows has reserved and ports another card holds, and checks each with a bind. Use these\n" +
			"instead of picking a number. Bind them on 127.0.0.1 unless you must listen wider.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			count := 1
			if len(args) == 1 {
				n, err := strconv.Atoi(args[0])
				if err != nil {
					return fmt.Errorf("%q is not a count", args[0])
				}
				count = n
			}
			return cardAsk(cmd, time.Minute, "/ports", map[string]int{"count": count})
		},
	}
}

func newOwnCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "own <proc|dir|port> <ref>",
		Short: "Record on your card something you started, so closing the card stops or frees it",
		Long: "proc: the pid of a long-running process you started in the background. Closing the card stops it with\n" +
			"everything it started, only while that pid is still the same process. Record it right after you start it.\n" +
			"dir: an absolute folder inside your worktree or the scratch folder. port: a port you were given some other way.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cardAsk(cmd, 30*time.Second, "/own", map[string]string{"kind": strings.TrimSpace(args[0]),
				"ref": strings.TrimSpace(args[1])})
		},
	}
}

func newOverlayCmd() *cobra.Command {
	var in struct {
		Name, Overlay, Identity, Mode string
		Roles, Services               []string
	}
	c := &cobra.Command{
		Use:   "overlay <up|identity|tunnel|down>",
		Short: "A throwaway ziti overlay of your own for a test, held on your card and deleted when it closes",
		Long: "up --name: a ziti edge quickstart on two of your card's ports, answering the controller URL, the admin\n" +
			"password file and the log. identity --name --role: a Device identity, created and enrolled. tunnel\n" +
			"--identity --mode host|proxy|tun --service: proxy takes a port per service from your card, and tun needs\n" +
			"an elevated shell, so it answers the command for the operator to run. down: stop it and delete its folder.\n" +
			"--overlay may be left out when the card has one. Never the operator's network.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cardAsk(cmd, 3*time.Minute, "/overlay", map[string]any{"action": args[0], "name": in.Name,
				"overlay": in.Overlay, "identity": in.Identity, "roles": in.Roles, "mode": in.Mode,
				"services": in.Services})
		},
	}
	c.Flags().StringVar(&in.Name, "name", "", "up: the overlay's name. identity: the identity's name")
	c.Flags().StringVar(&in.Overlay, "overlay", "", "which overlay, when the card has more than one")
	c.Flags().StringVar(&in.Identity, "identity", "", "tunnel: the identity that runs it")
	c.Flags().StringArrayVar(&in.Roles, "role", nil, "identity: a role attribute, repeatable")
	c.Flags().StringVar(&in.Mode, "mode", "", "tunnel: host (default), proxy or tun")
	c.Flags().StringArrayVar(&in.Services, "service", nil, "tunnel proxy: a service to listen for, repeatable")
	return c
}
