package cli

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"
)

func journalCmd() *cobra.Command {
	var yesterday, today, week bool
	c := &cobra.Command{
		Use:   "journal",
		Short: "What was done, what is lost and what waits on you, from the hub's journal. Experimental",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := "today"
			switch {
			case yesterday:
				mode = "yesterday"
			case week:
				mode = "week"
			}
			var out struct {
				Reports map[string]string `json:"reports"`
			}
			if err := backlogCall("", http.MethodGet, "/_hub/journal?mode="+mode, nil, &out); err != nil {
				return err
			}
			for _, g := range []string{"dovholuknf", "openziti"} {
				fmt.Fprintln(cmd.OutOrStdout(), out.Reports[g])
			}
			return nil
		},
	}
	c.Flags().BoolVar(&yesterday, "yesterday", false, "what was done yesterday")
	c.Flags().BoolVar(&today, "today", false, "what is going on today, the default")
	c.Flags().BoolVar(&week, "week", false, "the last seven days")
	return c
}
