package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dovholuknf/atrium/internal/gitsync"
)

// `atrium alias`, `atrium model` and `atrium pr-sync`: what atrium_alias, atrium_model and atrium_git_sync with no
// room did, as card verbs on the board's port the way `atrium exit` is.

type aliasCard struct {
	ID        string `json:"id"`
	Title     string `json:"display_title"`
	Wire      string `json:"wire_name"`
	Alias     string `json:"alias"`
	AliasNote string `json:"alias_note"`
}

// ownCard is the card named, or this session's own when none is.
func ownCard(args []string) (string, error) {
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		return args[0], nil
	}
	if me := strings.TrimSpace(os.Getenv("ATRIUM_AGENT_NAME")); me != "" {
		return me, nil
	}
	return "", errors.New("say which card. this shell is not a session on the board, so it has no card of its own")
}

func newAliasCmd() *cobra.Command {
	var boardURL string
	var clear bool
	c := &cobra.Command{
		Use:   "alias [<card> [<alias>]]",
		Short: "Read or set a card's alias, the short @name atrium tell and atrium peers take. With no card, your own.",
		Long: "An alias is lowercase letters, digits, `.`, `_` or `-`, at most 32, and a leading @ is fine. It is unique\n" +
			"among live cards: one already held is refused, naming the card that holds it. --clear removes it.",
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			who, err := ownCard(args)
			if err != nil {
				return err
			}
			set := ""
			if len(args) == 2 {
				set = strings.TrimSpace(args[1])
			}
			if set != "" && clear {
				return errors.New("give an alias or --clear, not both")
			}
			got, err := callCard(boardURL, http.MethodGet, who, "", nil)
			if err != nil {
				return err
			}
			var t aliasCard
			if err := json.Unmarshal(got.body, &t); err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if set != "" || clear {
				was := t.Alias
				patched, err := callCard(boardURL, http.MethodPatch, t.ID, "", map[string]any{"alias": set})
				if err != nil {
					return err
				}
				var p struct {
					Task aliasCard `json:"task"`
				}
				if err := json.Unmarshal(patched.body, &p); err != nil {
					return err
				}
				t = p.Task
				fmt.Fprintf(w, "%s (%s): %s, was %s\n", t.Wire, t.ID, atAlias(t.Alias), atAlias(was))
			} else {
				fmt.Fprintf(w, "%s (%s): %s\n", t.Wire, t.ID, atAlias(t.Alias))
			}
			if t.AliasNote != "" {
				fmt.Fprintln(w, t.AliasNote)
			}
			return nil
		},
	}
	c.Flags().StringVar(&boardURL, "url", "", "atrium board address (default: $ATRIUM_BOARD_URL or the running daemon's)")
	c.Flags().BoolVar(&clear, "clear", false, "remove the card's alias")
	return c
}

func atAlias(a string) string {
	if a == "" {
		return "no alias"
	}
	return "@" + a
}

func newModelCmd() *cobra.Command {
	var boardURL string
	c := &cobra.Command{
		Use:   "model <card> <model>",
		Short: "Switch a live claude session's model now, by typing /model when its line is clear.",
		Long: "<model> is sonnet, opus, haiku, fable or a full id starting claude-. The card keeps the choice, so a\n" +
			"resume or relaunch starts on it. Only a claude card whose terminal atrium owns takes it.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]string{"model": strings.TrimSpace(args[1])}
			if me := strings.TrimSpace(os.Getenv("ATRIUM_AGENT_NAME")); me != "" {
				body["from"] = me
			}
			got, err := callCard(boardURL, http.MethodPost, args[0], "model", body)
			if err != nil {
				return err
			}
			var res struct {
				Model     string `json:"model"`
				From      string `json:"from"`
				Typed     bool   `json:"typed"`
				Delivered string `json:"delivered"`
				Note      string `json:"note"`
			}
			if err := json.Unmarshal(got.body, &res); err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if res.Typed {
				fmt.Fprintf(w, "%s: /model %s typed, was %s\n", got.reached(), res.Model, orDefault(res.From, "(default)"))
			} else {
				fmt.Fprintf(w, "%s: /model %s %s, typed when its line clears\n", got.reached(), res.Model, orDefault(res.Delivered, "waiting"))
			}
			if res.Note != "" {
				fmt.Fprintln(w, res.Note)
			}
			return nil
		},
	}
	c.Flags().StringVar(&boardURL, "url", "", "atrium board address (default: $ATRIUM_BOARD_URL or the running daemon's)")
	return c
}

func newPRSyncCmd() *cobra.Command {
	var boardURL string
	c := &cobra.Command{
		Use:   "pr-sync",
		Short: "On a pull request's card, bring its branch to the pull request's head, read through the hub.",
		Long: "The room fetches the head through the hub, which reads the forge, so no forge login is needed. The branch\n" +
			"is fast-forwarded, or reset when the pull request was force-pushed. Refused with uncommitted changes or\n" +
			"commits the pull request does not have, and nothing moves then. A room's clone of claude/main is synced\n" +
			"from the hub with `atrium rooms git sync <room>`.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			who, err := ownCard(nil)
			if err != nil {
				return err
			}
			got, err := callCardFor(gitsync.CommandBound+gitWaitSlack, boardURL, http.MethodPost, who, "pr-sync", nil)
			if err != nil {
				return err
			}
			var res gitsync.PRSyncResult
			if err := json.Unmarshal(got.body, &res); err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "%s %s: %s\n", res.Branch, res.State, res.Text)
			for _, c := range res.Commits {
				fmt.Fprintln(w, "  "+c)
			}
			return nil
		},
	}
	c.Flags().StringVar(&boardURL, "url", "", "atrium board address (default: $ATRIUM_BOARD_URL or the running daemon's)")
	return c
}
