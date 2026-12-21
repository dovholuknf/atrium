package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/base/atomicfile"
	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/link"
	"github.com/dovholuknf/atrium/internal/link/transport"
	"github.com/dovholuknf/atrium/internal/link/wire"
	"github.com/dovholuknf/atrium/internal/roomspec"
	"github.com/spf13/cobra"
)

// A room's spec and lock, on the hub's side and the room's. See internal/link/roomspec.go.

// readSpecArg reads a spec from a file, or from standard input for "-", at most one byte over the bound so that the
// size check can say it is too big.
func readSpecArg(cmd *cobra.Command, path string) ([]byte, error) {
	var r io.Reader = cmd.InOrStdin()
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		r = f
	}
	return io.ReadAll(io.LimitReader(r, hubstore.MaxRoomSpec+1))
}

// specBy is who a spec is recorded as set by.
func specBy() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	if u := os.Getenv("USERNAME"); u != "" {
		return u
	}
	return "cli"
}

// roomSpecCmd is `rooms spec get|set`.
func roomSpecCmd(prefix string) *cobra.Command {
	c := &cobra.Command{
		Use:   "spec",
		Short: "What a room should be: the room.yaml the hub keeps for it",
		Long: "The hub keeps each room's desired room.yaml verbatim, with its sha256 and who set it. The room\n" +
			"fetches it with `atrium room spec pull`. A spec holds no credentials, and its `name` is the room's.",
	}
	var gf, sf hubStoreFlags
	get := &cobra.Command{
		Use:   "get <name>",
		Short: "Print a room's spec",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := gf.open()
			if err != nil {
				return err
			}
			defer store.Close()
			sp, err := store.RoomSpecOf(args[0])
			if err != nil {
				return knownRooms(store, args[0], err)
			}
			fmt.Fprint(cmd.OutOrStdout(), sp.YAML)
			return nil
		},
	}
	gf.bind(get, prefix)
	set := &cobra.Command{
		Use:   "set <name> <file|->",
		Short: "Replace a room's spec with a file, or with standard input for -",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := readSpecArg(cmd, args[1])
			if err != nil {
				return err
			}
			store, err := sf.open()
			if err != nil {
				return err
			}
			defer store.Close()
			sp, err := store.SetRoomSpec(args[0], raw, specBy())
			if err != nil {
				return knownRooms(store, args[0], err)
			}
			sf.nudge()
			fmt.Fprintf(cmd.OutOrStdout(), "set the spec for %s, sha256 %s\n", sp.Room, sp.SHA256)
			return nil
		},
	}
	sf.bind(set, prefix)
	sf.bindBoard(set, prefix)
	c.AddCommand(get, set)
	return c
}

// roomPackCmd is `rooms pack get|set|off`: the agent pack every room installs unless its own spec names its packs. It asks
// the running hub's board, so the pack lands in the store that hub reads.
func roomPackCmd(prefix string) *cobra.Command {
	c := &cobra.Command{
		Use:   "pack",
		Short: "The agent pack every room installs: a repository's claude/agents and claude/skills",
		Long: "Every room installs the claude/agents and claude/skills of this repository, from the hub's mirror, into\n" +
			"its account's ~/.claude, and keeps them at the branch's commit. A room whose spec names packs installs those\n" +
			"instead. The repository is <owner>/<repo> on the hub's github mirror. Run it on the hub's machine.",
	}
	var board string
	c.PersistentFlags().StringVar(&board, prefix+"board-addr", "", "where the running hub's board listens (default "+defaultBoardAddr()+")")
	ask := func(cmd *cobra.Command, method string, body any) error {
		var pk link.RoomPack
		if err := backlogCall(board, method, "/_hub/agent-pack", body, &pk); err != nil {
			return err
		}
		if pk.Repo == "" {
			fmt.Fprintln(cmd.OutOrStdout(), "the hub names no agent pack")
			return nil
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", pk.Repo, pk.Branch)
		if pk.Manifest != "" {
			fmt.Fprintf(cmd.OutOrStdout(), "layout held by the hub:\n%s", pk.Manifest)
		}
		return nil
	}
	get := &cobra.Command{
		Use:   "get",
		Short: "Print the agent pack",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return ask(cmd, http.MethodGet, nil)
		},
	}
	var branch, manifestFile string
	set := &cobra.Command{
		Use:   "set <owner>/<repo>",
		Short: "Name the agent pack every room installs, and tell every room to apply it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			repo := strings.TrimSpace(args[0])
			if why := roomspec.CheckPackArg(repo, branch); why != "" {
				return errors.New(why)
			}
			body := map[string]string{"repo": repo, "branch": branch, "by": reportsBy()}
			if manifestFile != "" {
				m, err := readManifestFile(manifestFile)
				if err != nil {
					return err
				}
				body["manifest"] = m
			}
			return ask(cmd, http.MethodPost, body)
		},
	}
	set.Flags().StringVar(&branch, "branch", "main", "the branch the rooms follow")
	set.Flags().StringVar(&manifestFile, "manifest", "", "an atrium-pack.yaml the hub holds as the pack's layout, in place of one in the repo")
	manifest := &cobra.Command{
		Use:   "manifest <file>|off",
		Short: "Set the pack's layout the hub holds, or remove it, keeping the repository",
		Long: "The layout is an atrium-pack.yaml: per runner, the memory file, the files and the env. The hub holds it and\n" +
			"gives it to every room, so the pack's repository is only the files. It wins over an atrium-pack.yaml in the\n" +
			"repository, which is used only while the hub holds none. `off` removes it.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var cur link.RoomPack
			if err := backlogCall(board, http.MethodGet, "/_hub/agent-pack", nil, &cur); err != nil {
				return err
			}
			if cur.Repo == "" {
				return errors.New("the hub names no agent pack yet: run `rooms pack set <owner>/<repo> --manifest <file>`")
			}
			m := ""
			if args[0] != "off" {
				var err error
				if m, err = readManifestFile(args[0]); err != nil {
					return err
				}
			}
			return ask(cmd, http.MethodPost, map[string]string{"repo": cur.Repo, "branch": cur.Branch, "manifest": m, "by": reportsBy()})
		},
	}
	off := &cobra.Command{
		Use:   "off",
		Short: "Name no agent pack. What the rooms installed stays",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return ask(cmd, http.MethodPost, map[string]string{"repo": "", "branch": "", "by": reportsBy()})
		},
	}
	c.AddCommand(get, set, manifest, off)
	return c
}

// readManifestFile reads a layout file and checks it by the rules the hub applies, so a mistake is caught here.
func readManifestFile(name string) (string, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return "", err
	}
	if err := roomspec.CheckManifestText(string(b)); err != nil {
		return "", err
	}
	return string(b), nil
}

// roomLockCmd is `rooms lock get`.
func roomLockCmd(prefix string) *cobra.Command {
	c := &cobra.Command{
		Use:   "lock",
		Short: "What a room reports it is: the room.lock it last posted",
	}
	var f hubStoreFlags
	get := &cobra.Command{
		Use:   "get <name>",
		Short: "Print a room's latest lock",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := f.open()
			if err != nil {
				return err
			}
			defer store.Close()
			lk, err := store.RoomLockOf(args[0])
			if err != nil {
				return knownRooms(store, args[0], err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), string(lk.Lock))
			return nil
		},
	}
	f.bind(get, prefix)
	c.AddCommand(get)
	return c
}

// ── the room's side ─────────────────────────────────────

// roomLinkFor is the room's name and a dialer to the hub it joined, from the keys in dir. The dialer is the room that is
// running on this machine, never a ladder of its own: see hubdial.go.
func roomLinkFor(dir string) (string, wire.Dialer, error) {
	return roomLinkAt(dir, daemon.ReadLocation)
}

func roomLinkAt(dir string, location func() (daemon.Location, bool)) (string, wire.Dialer, error) {
	keys := transport.Keys{Dir: orDefault(dir, roomDir())}
	saved, err := keys.Joined()
	if err != nil {
		return "", nil, err
	}
	d, err := newLocalRoomDialer(location)
	if err != nil {
		return "", nil, err
	}
	return saved.Room, d, nil
}

// PostRoomLock sends a room.lock (a JSON object with "version": 1) to the hub this machine joined, over the room's
// mutual TLS link, as the room the certificate names. dir is the room's key directory, "" for the default. The hub
// replaces its last lock and never changes the spec. For `atrium room setup` to call when it has applied a spec.
func PostRoomLock(ctx context.Context, dir string, lock []byte) error {
	room, d, err := roomLinkFor(dir)
	if err != nil {
		return err
	}
	defer closeDialer(d)
	return link.PostRoomLock(ctx, d, room, lock)
}

// roomSpecPullCmd is `room spec pull`.
func roomSpecPullCmd() *cobra.Command {
	var dir, out string
	pull := &cobra.Command{
		Use:   "pull",
		Short: "Fetch this room's spec from the hub and write it",
		Long: "Asks the hub, over this room's own link, for the room.yaml the operator set for it. Writes it to\n" +
			"--out, or to room.yaml beside the room's certificate. With --out - it goes to standard output.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			room, d, err := roomLinkFor(dir)
			if err != nil {
				return err
			}
			defer closeDialer(d)
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			raw, sum, err := link.FetchRoomSpec(ctx, d, room)
			if errors.Is(err, link.ErrNoRoomSpec) {
				return fmt.Errorf("the hub has no spec for %s. `%s %s <file>` on the hub gives it one",
					room, atriumCmd("rooms spec set"), room)
			}
			if err != nil {
				return err
			}
			if out == "-" {
				_, err = cmd.OutOrStdout().Write(raw)
				return err
			}
			if out == "" {
				out = filepath.Join(orDefault(dir, roomDir()), "room.yaml")
			}
			// THE BODY MUST MATCH THE HASH THE HUB SAID, so a spec cut short or changed on the way is never written.
			if sum != "" {
				got := sha256.Sum256(raw)
				if hex.EncodeToString(got[:]) != sum {
					return errors.New("the spec that arrived does not match the sha256 the hub gave. nothing was written")
				}
			}
			if err := atomicfile.Write(out, raw, 0o600); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "wrote %s, sha256 %s\n", out, sum)
			return nil
		},
	}
	pull.Flags().StringVar(&dir, "dir", "", "where this room keeps its certificate")
	pull.Flags().StringVar(&out, "out", "", "where to write the spec (- for standard output)")
	c := &cobra.Command{Use: "spec", Short: "This room's spec, from the hub"}
	c.AddCommand(pull)
	return c
}
