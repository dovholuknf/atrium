package cli

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/dovholuknf/atrium/internal/base/resources"
	"github.com/dovholuknf/atrium/internal/daemon"
)

// newResources is `atrium resources`. See docs/fabric/f-003-resources-design.md.
func newResources() *cobra.Command {
	var board string
	c := &cobra.Command{
		Use:   "resources",
		Short: "The machines and environments you may use. Run it before looking for a machine",
		Long: "Read from the hub: resources.md, the inventory the operator keeps by hand in the hub's state dir, and\n" +
			"the rooms the hub knows, with their OS, where each toolchain is, how each reaches Linux and docker, and\n" +
			"what hardware it has. Place GPU work with a launch's needs, like gpu:cuda or vram>=12g.\n" +
			"No agent writes the file: tell your director what belongs in it. It names hosts, identities and\n" +
			"commands, and never holds a token, password or key.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var out struct {
				Text string `json:"text"`
			}
			if err := backlogCall(board, http.MethodGet, "/_hub/resources", nil, &out); err != nil {
				return err
			}
			fmt.Fprint(cmd.OutOrStdout(), out.Text)
			return nil
		},
	}
	boardFlag(c, &board)
	c.AddCommand(&cobra.Command{
		Use:   "init",
		Short: "Write a starter resources.md, and never overwrite one",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := resources.Init(daemon.StateDir())
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "wrote "+p)
			return nil
		},
	})
	return c
}
