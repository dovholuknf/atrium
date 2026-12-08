package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

func statusCmd() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "status",
		Short: "Is this room's daemon running, which database is it on, and what is on its board",
		Long: "Asks this room's daemon, not the hub, so it answers with the hub down. With no daemon it says so and\n" +
			"where the last one was, rather than failing.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := roomStatus()
			w := cmd.OutOrStdout()
			if asJSON {
				return json.NewEncoder(w).Encode(out)
			}
			switch {
			case out.Halted:
				fmt.Fprintf(w, "halted: %s\n", out.Cause)
			case out.Running:
				fmt.Fprintln(w, "running")
			default:
				fmt.Fprintln(w, "not running")
			}
			if out.Board != "" {
				fmt.Fprintf(w, "board %s, pid %d\n", out.Board, out.PID)
			}
			if out.DB != "" {
				fmt.Fprintf(w, "db %s\n", out.DB)
			}
			if out.Running {
				fmt.Fprintf(w, "%d cards, %d waiting\n", out.Cards, out.Waiting)
			}
			if out.Note != "" {
				fmt.Fprintln(w, out.Note)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print the answer as JSON")
	return c
}
