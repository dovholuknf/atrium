package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

// `atrium ask` lets a session say it is stuck, and why.

func newAsk() *cobra.Command {
	var name, hubURL, peer string
	var carryOn, working bool

	c := &cobra.Command{
		Use:   "ask [what you need]",
		Short: "Say this session is stuck, and what would unstick it.",
		Long: "Puts what you need on your card, where somebody is already looking.\n\n" +
			"A session that stops already shows as waiting, because a hook noticed nobody is " +
			"typing. That says THAT you stopped and never WHY, so the operator has to open " +
			"your terminal and read back through it to find out. This is how you tell them " +
			"instead.\n\n" +
			"Say what would unstick you, not what went wrong. \"which of these two schemas is " +
			"authoritative\" is useful. \"the build failed\" is what the terminal already says.\n\n" +
			"By default this means you have STOPPED, and the card moves to waiting. Pass " +
			"--continue if you are carrying on and would like an answer when somebody has one: " +
			"a session still working does not belong in a bucket of things needing attention.\n\n" +
			"Pass --peer <handle> to ask ANOTHER SESSION rather than a human. The question is " +
			"delivered the way `atrium tell` is, and it answers with `atrium answer`. Run `atrium peers` for the handles. Your card still " +
			"shows the question and says who you asked, so a peer that never answers is " +
			"visible rather than a session quietly stuck forever.\n\n" +
			"Which session this is comes from $ATRIUM_AGENT_NAME, or the current directory's " +
			"name, exactly like the hooks.",
		Args: cobra.ArbitraryArgs,
		RunE: speaksForItself(func(cmd *cobra.Command, args []string) error {
			ask := strings.TrimSpace(strings.Join(args, " "))
			if ask == "" {
				ask = pipedRecap()
			}
			if ask == "" {
				return fmt.Errorf("say what you need. an empty ask is what waiting already means")
			}
			return reportStuck(cmd.OutOrStdout(), hubURL, name, ask, peer, !(carryOn || working))
		}),
	}
	c.Flags().BoolVar(&carryOn, "continue", false,
		"you are carrying on rather than stopping, so do not file the card as waiting")
	// The old name still works and is hidden, because it is written down in
	// prompts and scripts this repo cannot reach.
	c.Flags().BoolVar(&working, "working", false, "deprecated name for --continue")
	_ = c.Flags().MarkHidden("working")
	// Cobra prints the first backquoted word as the argument's name.
	c.Flags().StringVar(&peer, "peer", "",
		"the `handle` of a session to ask instead of a human. atrium peers lists them")
	c.Flags().StringVar(&name, "name", "",
		"what this session calls itself (default: $ATRIUM_AGENT_NAME, or the directory name)")
	c.Flags().StringVar(&hubURL, "url", "",
		"atrium agent address (default: $ATRIUM_HUB_URL or the recorded address)")
	return c
}

func reportStuck(out io.Writer, hubURL, name, ask, peer string, blocked bool) error {
	agent := name
	if agent == "" {
		agent = os.Getenv("ATRIUM_AGENT_NAME")
	}
	if agent == "" {
		if cwd, err := os.Getwd(); err == nil {
			agent = filepath.Base(cwd)
		}
	}
	if agent == "" {
		return fmt.Errorf("could not work out which session this is. pass --name")
	}

	// ATRIUM_TASK_ID is this session's and the daemon resolves by id first, so with `--name` it would put the ask on
	// the wrong card.
	taskID := ""
	if name == "" {
		taskID = os.Getenv("ATRIUM_TASK_ID")
	}

	body, err := json.Marshal(map[string]any{
		"agent":   agent,
		"task_id": taskID,
		"ask":     ask,
		"blocked": blocked,
		"peer":    peer,
	})
	if err != nil {
		return err
	}

	addr, err := typedHubAddress(hubURL, "--url")
	if err != nil {
		return err
	}
	url := addr + "/help"
	resp, err := (&http.Client{Timeout: finishTimeout}).
		Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("no daemon answered at %s: %w", url, err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))

	var answer struct {
		Recorded bool      `json:"recorded"`
		Waiting  bool      `json:"waiting"`
		Peer     string    `json:"peer"`
		Typed    bool      `json:"typed"`
		Error    string    `json:"error"`
		Peers    []peerRow `json:"peers"`
	}
	_ = json.Unmarshal(raw, &answer)

	// Nothing was recorded, so answer with the handles that would have worked, as `tell` does.
	if resp.StatusCode == http.StatusNotFound && len(answer.Peers) > 0 {
		fmt.Fprintf(out, "%s\n", answer.Error)
		fmt.Fprintln(out, "\nthese are the sessions you can ask:")
		printPeers(out, answer.Peers)
		fmt.Fprintln(out, "\nnothing was asked. run it again with one of those, "+
			"or without --peer to ask a human.")
		return alreadySaid("no session called %s", peer)
	}
	if resp.StatusCode >= 300 {
		if answer.Error != "" {
			return fmt.Errorf("atrium refused: %s", answer.Error)
		}
		return fmt.Errorf("atrium refused: %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}

	if !answer.Recorded {
		fmt.Fprintf(out, "atrium has no card for %s, so there was nowhere to put that.\n", agent)
		return nil
	}
	if answer.Peer != "" {
		// Nobody was interrupted, and no answer comes back in this turn.
		if answer.Typed {
			fmt.Fprintf(out, "asked %s. it was typed into that session's terminal, and the "+
				"answer comes back the same way when it has one.\n", answer.Peer)
		} else {
			fmt.Fprintf(out, "asked %s. it is queued, and lands when that session's terminal "+
				"is free, or on its next tool call or at the end of its turn. the answer comes "+
				"back the same way.\n", answer.Peer)
		}
		if answer.Waiting {
			fmt.Fprintf(out, "  your card says you are waiting on %s, so it is visible "+
				"if no answer comes.\n", answer.Peer)
		}
		return nil
	}
	if answer.Waiting {
		fmt.Fprintf(out, "asked, and %s is now waiting for somebody.\n", agent)
		return nil
	}
	fmt.Fprintf(out, "asked. the card says what you need, and is not filed as waiting.\n")
	return nil
}
