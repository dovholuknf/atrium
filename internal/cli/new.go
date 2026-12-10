package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/gitsync"
	"github.com/dovholuknf/atrium/internal/roommove"
)

// `atrium new <name>`: gwt's `new` from a checkout. Run it inside any clone or worktree, and the room fetches origin,
// makes a worktree named <name> off origin's default branch (or --from, or origin/<name> when the remote has it) and
// starts a card there. The clone you are in is never checked out or pulled. `POST /v1/new`, internal/api/newwork.go.

type newOpts struct {
	boardURL string
	from     string
	prompt   string
	runner   string
	room     string
	repo     string
	asJSON   bool
	attach   bool
	twig     string
}

// newWorkAnswer is the half of the room's answer this command reads.
type newWorkReply struct {
	Card       string `json:"card"`
	Worktree   string `json:"worktree"`
	Repo       string `json:"repo"`
	Branch     string `json:"branch"`
	Base       string `json:"base"`
	Created    bool   `json:"created"`
	Existed    bool   `json:"existed"`
	Hook       string `json:"hook"`
	HookError  string `json:"hook_error"`
	FetchError string `json:"fetch_error"`
	Patch      string `json:"patch"`
	CarryError string `json:"carry_error"`
}

func newNew() *cobra.Command {
	var o newOpts
	c := &cobra.Command{
		Use:   "new <name>",
		Short: "Start new work: a worktree named <name> off origin, and a card in it.",
		Long: "Run inside any checkout of the repo. The room fetches origin, then makes a worktree and a branch called " +
			"<name> from, in order: --from, origin/<name> when the remote already has that branch, else origin's " +
			"default branch. Your own clone is never checked out or pulled. The repo's setup hook runs in the new " +
			"worktree, and a card starts there. A name that already has a worktree answers it and its live card.\n\n" +
			"The repo is read from this checkout's origin remote, or --repo host/org/repo from anywhere.",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			repo := strings.TrimSpace(o.repo)
			if repo == "" {
				got, err := repoOfCheckout()
				if err != nil {
					local, lerr := localCheckout()
					if lerr != nil {
						return err
					}
					return startNewLocal(local, strings.TrimSpace(args[0]), o)
				}
				repo = got
			}
			if filepath.IsAbs(filepath.FromSlash(repo)) {
				return startNewLocal(filepath.ToSlash(repo), strings.TrimSpace(args[0]), o)
			}
			return startNew(repo, strings.TrimSpace(args[0]), o)
		},
	}
	c.Flags().StringVar(&o.from, "from", "", "fork from this branch, tag or commit instead of origin's default")
	c.Flags().StringVar(&o.prompt, "prompt", "", "the card's first prompt")
	c.Flags().StringVar(&o.runner, "runner", "", "which configured runner starts the card")
	c.Flags().StringVar(&o.room, "room", "", "the room to make it on, instead of the one the hub picks")
	c.Flags().StringVar(&o.repo, "repo", "", "host/org/repo, instead of this checkout's origin")
	c.Flags().BoolVar(&o.attach, "attach", false, "attach this terminal to the card. ctrl+] leaves it")
	c.Flags().BoolVar(&o.asJSON, "json", false, "print the answer as json")
	c.Flags().StringVar(&o.boardURL, "url", "", "atrium board address (default: $ATRIUM_BOARD_URL or localhost:7778)")
	return c
}

// localCheckout is the top of the checkout this directory is in, for a repo with no origin to name it.
func localCheckout() (string, error) {
	out, err := gitexec.Run(context.Background(), gitexec.Opts{Visible: true}, gitexec.RevParseShowToplevel{})
	if err != nil {
		return "", fmt.Errorf("this directory is not in a git checkout")
	}
	return strings.TrimSpace(string(out)), nil
}

// startNewLocal is `new` for a repo that is a folder on the room's machine and has no forge: the launch route makes
// the worktree from the clone, off --from or the clone's claude/main, else its current HEAD.
func startNewLocal(path, name string, o newOpts) error {
	return launchBody(launchOpts{boardURL: o.boardURL, repo: path, branch: name, base: strings.TrimSpace(o.from),
		prompt: o.prompt, harness: strings.TrimSpace(o.runner), title: name}, "")
}

// repoOfCheckout is host/org/repo of the current directory's origin remote.
func repoOfCheckout() (string, error) {
	out, err := gitexec.Run(context.Background(), gitexec.Opts{Visible: true}, gitexec.RemoteGetURL{Name: "origin"})
	if err != nil {
		return "", fmt.Errorf("this directory has no origin remote to read the repo from. run it inside a checkout, or pass --repo host/org/repo")
	}
	return repoFromRemote(strings.TrimSpace(string(out)))
}

func repoFromRemote(remote string) (string, error) { return roommove.RepoFromRemote(remote) }

// cardLauncher is the card this command runs inside, as a launch names its parent, or "" outside a card. The room is
// added because the hub may place the new card on another room.
func cardLauncher() (by, byID string) {
	name, id := strings.TrimSpace(os.Getenv("ATRIUM_AGENT_NAME")), strings.TrimSpace(os.Getenv("ATRIUM_TASK_ID"))
	room := strings.TrimSpace(os.Getenv("ATRIUM_ROOM"))
	if name == "" || id == "" {
		return "", ""
	}
	if room == "" || strings.Contains(name, "@") {
		return name, ""
	}
	if !strings.Contains(id, "~") {
		id = room + "~" + id
	}
	return name + "@" + room, id
}

func startNew(repo, name string, o newOpts) error {
	board := boardAddress(o.boardURL)
	by, byID := cardLauncher()
	body, err := json.Marshal(map[string]string{"repo": repo, "name": name, "from": strings.TrimSpace(o.from),
		"prompt": o.prompt, "harness": o.runner, "twig": o.twig, "spawned_by": by, "spawned_by_id": byID})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, board+"/v1/new", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := cardGitToken(); tok != "" {
		req.Header.Set(gitsync.HeaderCardToken, tok)
	}
	if strings.TrimSpace(o.room) != "" {
		req.Header.Set("X-Atrium-Room", strings.TrimSpace(o.room))
	}
	// A fetch and a setup hook can take minutes. The room bounds both, and this bounds the wait.
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return fmt.Errorf("no daemon answered at %s: %w", board, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
			Step  string `json:"step"`
		}
		_ = json.Unmarshal(raw, &e)
		switch {
		case resp.StatusCode == http.StatusNotFound && e.Error == "":
			return fmt.Errorf("the board at %s cannot make new work yet. it needs a newer build", board)
		case e.Error != "" && e.Step != "":
			return fmt.Errorf("atrium refused at the %s step: %s", e.Step, e.Error)
		case e.Error != "":
			return fmt.Errorf("atrium refused: %s", e.Error)
		}
		return fmt.Errorf("atrium refused: %s", resp.Status)
	}
	var got newWorkReply
	if err := json.Unmarshal(raw, &got); err != nil {
		return fmt.Errorf("could not read the response: %w", err)
	}
	if o.asJSON {
		os.Stdout.Write(raw)
		fmt.Println()
	} else {
		printNew(board, got)
	}
	if o.attach && got.Card != "" {
		return attachTerminal(board, got.Card)
	}
	return nil
}

func printNew(board string, n newWorkReply) {
	verb := "new work"
	switch {
	case n.Existed && !n.Created && n.Card != "":
		verb = "already open"
	case n.Existed:
		verb = "reopened"
	}
	fmt.Printf("%s: %s %s\n", verb, n.Repo, n.Branch)
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	row := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			fmt.Fprintf(w, "  %s\t%s\n", k, v)
		}
	}
	row("card", n.Card)
	row("worktree", n.Worktree)
	row("from", strings.TrimPrefix(n.Base, "refs/remotes/"))
	row("hook", n.Hook)
	row("hook failed", n.HookError)
	row("fetch failed", n.FetchError)
	row("patch not applied", n.Patch)
	row("carry failed", n.CarryError)
	row("board", strings.TrimRight(board, "/")+"/#term="+url.QueryEscape(n.Card))
	w.Flush()
}

// cardGitToken is the card's own token for the room's forwarder, which the room put in its git environment, "" outside
// a card. The room reads which card is asking from it.
func cardGitToken() string {
	prefix := gitsync.HeaderCardToken + ": "
	for i := 0; i < 64; i++ {
		if v := os.Getenv("GIT_CONFIG_VALUE_" + strconv.Itoa(i)); strings.HasPrefix(v, prefix) {
			return strings.TrimPrefix(v, prefix)
		}
	}
	return ""
}
