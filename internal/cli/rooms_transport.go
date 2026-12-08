package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dovholuknf/atrium/internal/link/conn"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// roomTransportCmd is `atrium rooms transport`, what atrium_transport did: a room's live overlay switch, asked of
// the room over its link by the hub's board, so on the hub's machine like the other `rooms` verbs.
func roomTransportCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	c := &cobra.Command{
		Use:   "transport <room> [ziti|zrok on|off]",
		Short: "Turn a room's ziti or zrok off or on now, with no restart, or read each transport's state",
		Long: "Off closes the overlay's context and stops redialling it, and the choice survives a room restart.\n" +
			"A room refuses to turn off its last working path to the hub. With only <room> it prints the states.",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 && len(args) != 3 {
				return errors.New("give the room, and to switch, ziti or zrok and on or off")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			var body any
			method := http.MethodGet
			if len(args) == 3 {
				on := strings.ToLower(args[2])
				if on != "on" && on != "off" {
					return fmt.Errorf("%q is not on or off", args[2])
				}
				method, body = http.MethodPost, conn.TransportAsk{Transport: args[1], On: on == "on"}
			}
			var out struct {
				Transports []conn.TransportState `json:"transports"`
			}
			if err := roomLinkCall(orDefault(f.board, defaultBoardAddr()), args[0], method, "/v1/link/transports",
				body, &out); err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			for _, t := range out.Transports {
				line := fmt.Sprintf("%-6s %s", t.Kind, t.State)
				if t.Off {
					line += ", turned off"
				}
				if t.LastError != "" {
					line += ": " + t.LastError
				}
				fmt.Fprintln(w, line)
			}
			return nil
		},
	}
	f.bindBoard(c, prefix)
	return c
}

// roomLinkCall is one request to a room through the hub's loopback board, scoped by the room header.
func roomLinkCall(addr, room, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, "http://"+addr+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(wire.RoomHeader, room)
	res, err := (&http.Client{Timeout: 40 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("the hub is not answering at %s (is it running?): %w", addr, err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(res.Body).Decode(&e)
		if res.StatusCode == http.StatusNotFound && e.Error == "" {
			return errors.New("that room is older than the transport switch. update the room")
		}
		return errors.New(orDefault(e.Error, res.Status))
	}
	return json.NewDecoder(res.Body).Decode(out)
}
