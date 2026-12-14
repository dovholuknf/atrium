package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/dovholuknf/atrium/internal/base/apilog"
)

// `atrium metrics`: per-route count and p50, p95 and max latency of the HTTP requests this room (or, with --hub, the
// hub) served, over 1 minute, 15 minutes and 1 hour. It reads /v1/metrics, which internal/base/apilog answers.
func newMetrics() *cobra.Command {
	var hub, asJSON bool
	var window, boardAddr string
	c := &cobra.Command{
		Use:   "metrics",
		Short: "Per-route request count and latency for this room or the hub.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var m apilog.Metrics
			var err error
			if hub || boardAddr != "" {
				err = backlogDirect(orDefault(boardAddr, backlogHubAddr()), "GET", apilog.MetricsPath, nil, &m)
			} else {
				err = ask(context.Background(), "GET", apilog.MetricsPath, nil, &m)
			}
			if err != nil {
				return err
			}
			if asJSON {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(m)
			}
			return printMetrics(cmd.OutOrStdout(), m, window)
		},
	}
	c.Flags().BoolVar(&hub, "hub", false, "ask the hub's board instead of this room")
	c.Flags().StringVar(&boardAddr, "board-addr", "", "ask the board at this address")
	c.Flags().StringVar(&window, "window", "", "one of 1m, 15m or 1h (default all three)")
	c.Flags().BoolVar(&asJSON, "json", false, "print the answer as JSON")
	return c
}

func printMetrics(out io.Writer, m apilog.Metrics, only string) error {
	who := m.Role
	if m.Room != "" {
		who += " " + m.Room
	}
	for _, w := range m.Windows {
		if only != "" && w.Span != only {
			continue
		}
		fmt.Fprintf(out, "%s, last %s\n", who, w.Span)
		if len(w.Routes) == 0 {
			fmt.Fprintln(out, "  no requests")
			continue
		}
		tw := tabwriter.NewWriter(out, 2, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "  ROUTE\tCOUNT\tP50 MS\tP95 MS\tMAX MS")
		for _, r := range w.Routes {
			fmt.Fprintf(tw, "  %s\t%d\t%.1f\t%.1f\t%.1f\n", r.Route, r.Count, r.P50, r.P95, r.Max)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	return nil
}
