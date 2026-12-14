package cli

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// `atrium drop`: the hub's file drop, what atrium_put, atrium_files, atrium_get and atrium_export did, asked through
// this room's link, which names the card. See internal/link/docs/files_mcp.go.

const dropCaveats = "ANYTHING PUT HERE IS READABLE BY EVERY CARD AND BY ANYONE PAST THE BOARD'S PASSWORD. There is no\n" +
	"recipient list, so a private file does not belong in the drop. Say in --note who it is for. A file is kept 7 days\n" +
	"unless --ttl-days says up to 30, is at most 32 MiB, and can vanish sooner. A file named like a secret or text\n" +
	"holding a key or a token is refused, which is a speed bump and not a guarantee."

func dropCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "drop",
		Short: "Hand files between rooms through the hub: put, ls, get, and export every room's numbers",
		Long:  dropCaveats,
	}
	c.AddCommand(dropPutCmd(), dropLsCmd(), dropGetCmd(), dropExportCmd())
	return c
}

func dropPutCmd() *cobra.Command {
	var name, note, content string
	var ttl int
	c := &cobra.Command{
		Use:   "put [<path>]",
		Short: "Leave a file from your own card, or --content text with --name, for a card on another room",
		Long: "The path is a file in YOUR OWN card's directory, read on your room. A name already taken gets a suffix,\n" +
			"and the answer has the real one: tell the other card that name. A put wakes nobody.\n\n" + dropCaveats,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{"name": name, "note": note, "content": content, "ttl_days": ttl}
			if len(args) == 1 {
				body["path"] = args[0]
			}
			var out struct {
				Name    string `json:"name"`
				Size    int64  `json:"size"`
				Expires string `json:"expires"`
			}
			if err := hubTool("/_hub/drop/put", body, &out); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s, %d bytes, expires %s\n", out.Name, out.Size, out.Expires)
			return nil
		},
	}
	c.Flags().StringVar(&name, "name", "", "the file's name in the drop. needed with --content")
	c.Flags().StringVar(&note, "note", "", "a line saying what it is and who it is for")
	c.Flags().StringVar(&content, "content", "", "text to leave instead of a file")
	c.Flags().IntVar(&ttl, "ttl-days", 0, "days to keep it, 1 to 30. default 7")
	return c
}

func dropLsCmd() *cobra.Command {
	var mine bool
	c := &cobra.Command{
		Use:   "ls",
		Short: "The files in the drop, newest first: who put each, from which room, and when it expires",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var out struct {
				Files []struct {
					Name    string `json:"name"`
					Size    int64  `json:"size"`
					By      string `json:"by"`
					Room    string `json:"room"`
					Expires string `json:"expires"`
					Note    string `json:"note"`
				} `json:"files"`
				Usage struct {
					Bytes int64 `json:"bytes"`
					Cap   int64 `json:"cap"`
				} `json:"usage"`
			}
			if err := hubTool("/_hub/drop/files", map[string]any{"mine": mine}, &out); err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			for _, f := range out.Files {
				fmt.Fprintf(tw, "%s\t%d\t%s@%s\t%s\t%s\n", f.Name, f.Size, f.By, f.Room, f.Expires, strings.TrimSpace(f.Note))
			}
			_ = tw.Flush()
			fmt.Fprintf(cmd.OutOrStdout(), "%d files, %d of %d bytes\n", len(out.Files), out.Usage.Bytes, out.Usage.Cap)
			return nil
		},
	}
	c.Flags().BoolVar(&mine, "mine", false, "only the files your card put")
	return c
}

func dropGetCmd() *cobra.Command {
	var dest string
	var replace bool
	c := &cobra.Command{
		Use:   "get <name or board link>",
		Short: "Fetch a drop file into your own card, under .atrium/incoming/ or at --dest inside it",
		Long: "Takes a drop file's name, or a board link another card handed you, on any host: a hub document\n" +
			"(/d/<slug>), a drop file (/_hub/files/<name>/raw) or a file in a card (/room/<room>/<card>/files/<path>).\n" +
			"The hub reads it and writes it into your card, so it works on any room, including one that cannot\n" +
			"reach the board's address.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var out struct {
				Path string `json:"path"`
				Size int64  `json:"size"`
			}
			if err := hubTool("/_hub/drop/get", map[string]any{"name": args[0], "dest": dest, "replace": replace},
				&out); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s, %d bytes\n", out.Path, out.Size)
			return nil
		},
	}
	c.Flags().StringVar(&dest, "dest", "", "a path inside your own card, relative, no ..")
	c.Flags().BoolVar(&replace, "replace", false, "replace a file already at --dest")
	return c
}

func dropExportCmd() *cobra.Command {
	var since string
	var rooms []string
	c := &cobra.Command{
		Use:   "export <usage|tasks>",
		Short: "Pull every online room's usage rows or card list into the drop, one file a room, with no card there",
		Long: "usage is one session_usage row per line, with no prompt text, since --since (RFC 3339, default 7 days ago).\n" +
			"tasks is each room's card list. A room that is offline or too old is skipped and the rest still land.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var out struct {
				Files []struct {
					Room string `json:"room"`
					Name string `json:"name"`
					Size int64  `json:"size"`
				} `json:"files"`
				Skipped []struct {
					Room string `json:"room"`
					Why  string `json:"why"`
				} `json:"skipped"`
			}
			if err := hubTool("/_hub/drop/export", map[string]any{"what": args[0], "since": since, "rooms": rooms},
				&out); err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			for _, f := range out.Files {
				fmt.Fprintf(w, "%s  %s  %d bytes\n", f.Room, f.Name, f.Size)
			}
			for _, s := range out.Skipped {
				fmt.Fprintf(w, "%s  skipped: %s\n", s.Room, s.Why)
			}
			return nil
		},
	}
	c.Flags().StringVar(&since, "since", "", "usage: RFC 3339 time. default 7 days ago")
	c.Flags().StringArrayVar(&rooms, "room", nil, "a room to pull from, repeatable. default every online room")
	return c
}
