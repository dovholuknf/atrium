package cli

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/dovholuknf/atrium/internal/hubstore"
	"github.com/dovholuknf/atrium/internal/link/transport"
	"github.com/spf13/cobra"
)

// `atrium rooms ...`: the inventory, from a terminal. These open the hub's store directly, which WAL allows beside a
// running hub, so they work with the hub down.

func hubRoomsCmd(use, prefix string) *cobra.Command {
	var hub string
	c := &cobra.Command{
		Use:   use,
		Short: "The rooms this hub knows about: add, list, and remove",
		Long: "A room is a row somebody made on purpose. It appears the moment it is\n" +
			"added, before it has ever connected, and it stays there when it is offline.\n\n" +
			"THE HUB NAMES THE ROOM. `add` gives it a name and mints that name into the\n" +
			"join string, so the string authorises exactly one name and the machine that\n" +
			"pastes it does not choose what it is called.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return roomsTable(cmd, hub)
		},
	}
	c.Flags().StringVar(&hub, "hub", "", "the hub's board address, when it is not the default")
	c.AddCommand(roomAddCmd(prefix), roomApproveCmd(prefix), roomListCmd(prefix), roomTokenCmd(prefix), roomMarkCmd(prefix), roomAwayCmd(prefix), roomDrainCmd(prefix),
		roomRemoveCmd(prefix), roomLogCmd(prefix), roomLegacyCmd(prefix), roomGitCmd(prefix),
		roomSpecCmd(prefix), roomLockCmd(prefix), roomPackCmd(prefix), roomTransportsCmd(prefix), roomTransportCmd(prefix), roomRetireShareCmd(prefix))
	return c
}

// roomLegacyCmd is the switch for the old, certificate-less overlay link. Only this command flips it, so an upgrade
// cuts no room off.
func roomLegacyCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	c := &cobra.Command{
		Use:   "legacy [allow|refuse]",
		Short: "Whether a ziti or zrok room without a certificate may still attach",
		Long: "Rooms over ziti or zrok used to prove they may reach the hub, and not which room\n" +
			"they are. A join string from `rooms token` now carries a certificate that does.\n\n" +
			"`allow` (the default) keeps rooms on an older join string attaching. Each one\n" +
			"writes a `room-unproven` line, which `rooms log` shows, and is marked unproven\n" +
			"in the rooms list.\n\n" +
			"`refuse` turns those rooms away with a sentence telling them to re-join. Turn\n" +
			"it on only after the log says nobody is still on the old path. With no\n" +
			"argument this shows which it is now.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := f.open()
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			out := cmd.OutOrStdout()

			if len(args) == 0 {
				refused, err := store.OverlayLegacyRefused()
				if err != nil {
					return err
				}
				if refused {
					fmt.Fprintln(out, "refuse: a ziti or zrok room without a certificate is turned away")
				} else {
					fmt.Fprintln(out, "allow: a ziti or zrok room without a certificate still attaches")
					fmt.Fprintln(out, "`"+atriumCmd("rooms log")+"` shows who, as room-unproven lines")
				}
				return nil
			}
			if err := store.SetOverlayLegacy(args[0]); err != nil {
				return err
			}
			f.nudge()
			if strings.EqualFold(strings.TrimSpace(args[0]), hubstore.OverlayLegacyRefuse) {
				fmt.Fprintln(out, "refuse: a room without a certificate is turned away from its next attach. "+
					"`"+atriumCmd("rooms legacy")+" allow` puts it back")
			} else {
				fmt.Fprintln(out, "allow: a room without a certificate attaches as it did before")
			}
			return nil
		},
	}
	f.bind(c, prefix)
	f.bindBoard(c, prefix)
	return c
}

// roomLogCmd shows what happened to a room and its cards. The log outlives the room.
func roomLogCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	var limit int
	c := &cobra.Command{
		Use:   "log [name]",
		Short: "What has happened to this hub's rooms, newest first",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := f.open()
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()

			var entries []hubstore.Entry
			if len(args) == 1 {
				// By name, because the room may already be gone from the list.
				entries, err = store.AuditByName(args[0], limit)
			} else {
				entries, err = store.Audit(limit)
			}
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(entries) == 0 {
				if len(args) == 1 {
					fmt.Fprintf(out, "nothing has ever been written down about a room "+
						"called %q on this hub\n", args[0])
					return nil
				}
				fmt.Fprintln(out, "nothing has happened to a room on this hub yet")
				return nil
			}
			for _, e := range entries {
				fmt.Fprintf(out, "%s  %-12s %-20s %s\n",
					e.At.Local().Format("2006-01-02 15:04:05"), e.RoomName, e.Kind, e.Detail)
			}
			return nil
		},
	}
	f.bind(c, prefix)
	c.Flags().IntVar(&limit, "limit", 50, "how many lines")
	return c
}

// hubStoreFlags are the two every one of these needs.
type hubStoreFlags struct{ dir, db, board string }

// bindBoard adds the one flag `nudge` needs, only on the commands that write.
func (f *hubStoreFlags) bindBoard(c *cobra.Command, prefix string) {
	c.Flags().StringVar(&f.board, prefix+"board-addr", "",
		"where the running hub's board listens, to tell it this changed (default "+defaultBoardAddr()+")")
}

// bind declares them. `prefix` is `atrium-` under `atrium rooms` and `atrium
// backups`, where a bare `--dir` would read as the room's.
func (f *hubStoreFlags) bind(c *cobra.Command, prefix string) {
	c.Flags().StringVar(&f.dir, prefix+"dir", "", "where this hub keeps its certificates")
	c.Flags().StringVar(&f.db, prefix+"db", "", "the hub's own store (default: under --"+prefix+"dir)")
}

// nudge tells a running hub its store changed, so the board's `rooms` event goes out. Best effort: the write has
// already landed.
func (f *hubStoreFlags) nudge() {
	addr := orDefault(f.board, recordedBoard(f.keys().Dir))
	client := &http.Client{Timeout: 750 * time.Millisecond}
	resp, err := client.Post("http://"+addr+"/_hub/nudge", "application/json", nil)
	if err != nil {
		return
	}
	resp.Body.Close()
}

func (f *hubStoreFlags) keys() transport.Keys { return transport.Keys{Dir: orDefault(f.dir, hubDir())} }

func (f *hubStoreFlags) open() (*hubstore.Store, error) {
	return hubstore.OpenShared(f.path())
}

func (f *hubStoreFlags) path() string {
	return orDefault(f.db, filepath.Join(f.keys().Dir, "hub.db"))
}

// backupsIn is where a store's snapshots live: in their own directory beside it.
func backupsIn(dir, db string) string {
	if strings.TrimSpace(db) != "" {
		return filepath.Join(filepath.Dir(db), "backups")
	}
	return filepath.Join(dir, "backups")
}

func roomApproveCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	c := &cobra.Command{
		Use:   "approve <name>",
		Short: "Let a room that reached this hub over an overlay in",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := f.open()
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()
			if err := store.Approve(args[0]); err != nil {
				return err
			}
			f.nudge()
			fmt.Fprintf(cmd.OutOrStdout(), "approved %q\n", args[0])
			return nil
		},
	}
	f.bind(c, prefix)
	f.bindBoard(c, prefix)
	return c
}

// roomAddCmd is the command decision 8 is about.
func roomAddCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	var port, advertise, transport, service, specFile string
	c := &cobra.Command{
		Use:   "add <name>",
		Short: "Add a room and print its join string",
		Long: "Writes the room down and prints the one line to paste on the machine that\n" +
			"will be that room.\n\n" +
			"THE JOIN STRING IS SHOWN ONCE. It is good once and for an hour. If it goes\n" +
			"missing, `atrium rooms token <name>` mints another and retires the old\n" +
			"one: the hub holds a hash and cannot show you what it printed before.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := f.open()
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()

			// Checked before the room exists, so nothing is half made.
			var spec []byte
			if specFile != "" {
				if spec, err = readSpecArg(cmd, specFile); err != nil {
					return err
				}
				if err := hubstore.CheckRoomSpec(strings.TrimSpace(args[0]), spec); err != nil {
					return err
				}
			}
			r, err := store.Add(args[0], transport)
			if err != nil {
				return err
			}
			if spec != nil {
				if _, err := store.SetRoomSpec(r.Name, spec, specBy()); err != nil {
					return err
				}
			}
			recordedLink(cmd, f.keys().Dir, &port, &advertise)
			line, err := joinStringFor(f.keys(), store, r, port, advertise, transport, service)
			if err != nil {
				return err
			}
			f.nudge()
			out := cmd.OutOrStdout()
			fmt.Fprintln(out)
			fmt.Fprintf(out, "  added the room %q, reachable over %s.\n", r.Name, r.Transport)
			fmt.Fprintln(out)
			fmt.Fprintln(out, "  On that machine, paste:")
			fmt.Fprintln(out)
			fmt.Fprintln(out, "      "+atriumCmd("room join")+" "+line)
			fmt.Fprintln(out)
			fmt.Fprintln(out, "  Good once, for an hour, and for that name only. This is the only")
			fmt.Fprintln(out, "  time it is shown.")
			fmt.Fprintln(out)
			if w := loopbackJoinWarning(r.Transport, port, advertise); w != "" {
				fmt.Fprintln(out, w)
				fmt.Fprintln(out)
			}
			return nil
		},
	}
	f.bind(c, prefix)
	f.bindBoard(c, prefix)
	c.Flags().StringVar(&port, "link", defaultLinkAddr(), "where rooms dial in")
	c.Flags().StringVar(&advertise, "link-advertise", "",
		"the host:port a room dials this hub at (required when --link binds wide)")
	c.Flags().StringVar(&transport, "transport", "direct",
		"how this room reaches the hub: direct, ziti or zrok")
	c.Flags().StringVar(&service, "service", "atrium-hub", "the ziti service, with --transport ziti")
	c.Flags().StringVar(&specFile, "spec", "", "a room.yaml to keep for this room (- for standard input)")
	return c
}

// loopbackJoinWarning is the warning for a direct join string that dials a loopback address, which only a room on this
// machine can reach. "" when the address is reachable from elsewhere.
func loopbackJoinWarning(transport, port, advertise string) string {
	if transport != hubstore.TransportDirect {
		return ""
	}
	adv, err := advertiseFor(port, advertise)
	if err != nil {
		return ""
	}
	host, _, err := net.SplitHostPort(adv)
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return ""
	}
	_, linkPort, _ := net.SplitHostPort(adv)
	return "  WARNING: this join string dials " + adv + ", which only a room on this machine can reach.\n" +
		"  For another machine, restart the hub with\n\n" +
		"      " + atriumCmd("run") + " --link 0.0.0.0:" + linkPort + " --link-advertise <this-host>:" + linkPort + "\n\n" +
		"  and add the room again."
}

// roomTokenCmd replaces a room's join string with a fresh one. The hub holds only a hash of the old one.
func roomTokenCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	var port, advertise, service string
	c := &cobra.Command{
		Use:   "token <name>",
		Short: "Mint a fresh join string for a room, retiring the old one",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := f.open()
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()

			r, err := store.ByName(args[0])
			if err != nil {
				return knownRooms(store, args[0], err)
			}
			recordedLink(cmd, f.keys().Dir, &port, &advertise)
			line, err := joinStringFor(f.keys(), store, r, port, advertise, r.Transport, service)
			if err != nil {
				return err
			}
			f.nudge()
			fmt.Fprintln(cmd.OutOrStdout(), line)
			return nil
		},
	}
	f.bind(c, prefix)
	f.bindBoard(c, prefix)
	c.Flags().StringVar(&port, "link", defaultLinkAddr(), "where rooms dial in")
	c.Flags().StringVar(&advertise, "link-advertise", "",
		"the host:port a room dials this hub at (required when --link binds wide)")
	c.Flags().StringVar(&service, "service", "atrium-hub", "the ziti service, with --transport ziti")
	return c
}

// roomRetireShareCmd deletes the hub's zrok share, the one way it ends. A hub stopping leaves it for the next start.
func roomRetireShareCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	c := &cobra.Command{
		Use:   "retire-share",
		Short: "Delete the hub's private zrok share. Every zrok room needs a new join string after",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := retireZrokShare(f.keys(), nil); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "deleted the zrok share. a running hub over zrok reserves a new one "+
				"when it binds again, a stopped one at its next start, and each zrok room must rejoin with a new `rooms token`")
			return nil
		},
	}
	f.bind(c, prefix)
	return c
}

// joinStringFor mints the secret and wraps it up for the transport. Not through `openHub`: opening the zrok side
// reserves a share.
func joinStringFor(keys transport.Keys, store *hubstore.Store, r *hubstore.Room,
	port, advertise, transport, service string) (string, error) {
	if strings.TrimSpace(transport) == "" {
		transport = r.Transport
	}
	switch transport {
	case hubstore.TransportDirect:
		if _, err := keys.Fingerprint(); err != nil {
			return "", errors.New("this machine is not a hub yet. run `" + atriumCmd("run") +
				"` once first, so it can make itself a certificate authority")
		}
		// A wide --link with no --link-advertise is refused, or the token would name loopback and fail for every remote
		// room.
		adv, err := advertiseFor(port, advertise)
		if err != nil {
			return "", err
		}
		secret, err := store.Mint(r.ID)
		if err != nil {
			return "", err
		}
		return keys.MintToken(adv, r.Name, secret)

	case hubstore.TransportZiti:
		// THE NEW FORM: a secret and the CA fingerprint ride beside the service,
		// so the room enrols over the overlay and is named by its certificate.
		if _, err := keys.Fingerprint(); err != nil {
			return "", errors.New("this machine is not a hub yet. run `" + atriumCmd("run") +
				"` once first, so it can make itself a certificate authority")
		}
		secret, err := store.Mint(r.ID)
		if err != nil {
			return "", err
		}
		return keys.MintProvenOverlayToken("ziti", r.Name, service, "", secret)

	case hubstore.TransportZrok:
		// The running hub reserved the share, so read what it wrote down. See zrokShareFile.
		share, err := readZrokShare(keys)
		if err != nil {
			return "", err
		}
		if _, err := keys.Fingerprint(); err != nil {
			return "", errors.New("this machine is not a hub yet. run `" + atriumCmd("run") +
				"` once first, so it can make itself a certificate authority")
		}
		secret, err := store.Mint(r.ID)
		if err != nil {
			return "", err
		}
		return keys.MintProvenOverlayToken("zrok", r.Name, "", share, secret)
	}
	return "", fmt.Errorf("no transport called %q", transport)
}

func roomListCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	c := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "Every room this hub knows about, connected or not",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := f.open()
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()

			rooms, err := store.Rooms()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(rooms) == 0 {
				fmt.Fprintln(out, "no rooms yet. `"+atriumCmd("rooms add")+" <name>` makes one")
				return nil
			}
			for _, r := range rooms {
				cards, err := store.CardCount(r.ID)
				if err != nil {
					return err
				}
				// The room's own name for itself is shown beside the hub's, never instead.
				line := fmt.Sprintf("%-20s %-10s %s", r.Name, r.Transport, sinceHeard(r))
				if r.SelfName != "" && !strings.EqualFold(r.SelfName, r.Name) {
					line += "   (calls itself " + r.SelfName + ")"
				}
				// A remembered number is shown only for a room that is not answering.
				if cards > 0 && !r.LikelyAttached() {
					line += fmt.Sprintf("   [%d card(s) when last heard from]", cards)
				}
				if ok, until, err := store.Outstanding(r.ID); err == nil && ok {
					line += "   join string good until " +
						until.Local().Format("15:04")
				}
				fmt.Fprintln(out, line)
			}
			return nil
		},
	}
	f.bind(c, prefix)
	return c
}

// roomMarkCmd is decision 9's reversible half.
func roomMarkCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	var undo bool
	c := &cobra.Command{
		Use:   "mark <name>",
		Short: "Mark a room for deletion, or take the mark back off",
		Long: "A room marked for deletion starts no new cards. Everything already running\n" +
			"continues and is worked out normally, and the room stays on the list\n" +
			"throughout, because a room mid-cleanup is a thing that still exists.\n\n" +
			"Nothing about marking destroys anything, which is what makes it safe to\n" +
			"press. `--undo` puts it straight back into ordinary service.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := f.open()
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()

			r, err := store.ByName(args[0])
			if err != nil {
				return knownRooms(store, args[0], err)
			}
			if err := store.Mark(r.ID, !undo); err != nil {
				return err
			}
			f.nudge()
			if undo {
				fmt.Fprintf(cmd.OutOrStdout(), "%s is back in ordinary service\n", r.Name)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(),
					"%s is marked for deletion. it starts no new cards, and this can be undone\n",
					r.Name)
			}
			return nil
		},
	}
	f.bind(c, prefix)
	f.bindBoard(c, prefix)
	c.Flags().BoolVar(&undo, "undo", false, "take the mark back off")
	return c
}

func osUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return "the operator"
}

// roomAwayCmd marks a room away on purpose, before its machine is shut down.
func roomAwayCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	var undo bool
	var note string
	c := &cobra.Command{
		Use:   "away <name>",
		Short: "Mark a room away on purpose, or take the mark off",
		Long: "An away room is left out of the board's room count and of its differ count, and launches skip it.\n" +
			"The mark clears by itself the next time the room attaches to the hub.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := f.open()
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()

			r, err := store.ByName(args[0])
			if err != nil {
				return knownRooms(store, args[0], err)
			}
			if err := store.SetExpectedOfflineBy(r.ID, !undo, note, osUser()); err != nil {
				return err
			}
			f.nudge()
			if undo {
				fmt.Fprintf(cmd.OutOrStdout(), "%s is no longer away\n", r.Name)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "%s is away. the mark clears when it next attaches\n", r.Name)
			}
			return nil
		},
	}
	f.bind(c, prefix)
	f.bindBoard(c, prefix)
	c.Flags().BoolVar(&undo, "undo", false, "take the mark off")
	c.Flags().StringVar(&note, "note", "", "why it is away")
	return c
}

// roomDrainCmd sets a room to drain: its cards run out, and nothing new starts without approval.
func roomDrainCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	var undo bool
	c := &cobra.Command{
		Use:   "drain <name>",
		Short: "Let a room's cards run out, and take no new ones without approval, or end that",
		Long: "A draining room keeps every card it has: running, paused and dormant cards resume, restart, wake and take\n" +
			"says as ever. A new launch on it is refused for an agent, and the board asks the human first. Launches that\n" +
			"pick a room never pick it. The mark survives a restart of the room or the hub, and only --undo ends it.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := f.open()
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()

			r, err := store.ByName(args[0])
			if err != nil {
				return knownRooms(store, args[0], err)
			}
			if err := store.SetDraining(r.ID, !undo, osUser()); err != nil {
				return err
			}
			f.nudge()
			if undo {
				fmt.Fprintf(cmd.OutOrStdout(), "%s takes new cards again\n", r.Name)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "%s is draining. its cards run on, and it takes no new ones without approval\n", r.Name)
			}
			return nil
		},
	}
	f.bind(c, prefix)
	f.bindBoard(c, prefix)
	c.Flags().BoolVar(&undo, "undo", false, "end the drain")
	return c
}

// roomRemoveCmd is the destructive half, and it argues with you first.
func roomRemoveCmd(prefix string) *cobra.Command {
	var f hubStoreFlags
	var force bool
	c := &cobra.Command{
		Use:     "rm <name>",
		Aliases: []string{"remove"},
		Short:   "Remove a room this hub is done with",
		Long: "Ordinarily a room is marked for deletion, its cards are cleared, and the\n" +
			"room itself confirms they are done before the row goes. That confirmation\n" +
			"is not something a command line can get, so this refuses a room that has\n" +
			"not been marked.\n\n" +
			"`--force` is for a machine that is never coming back: a dead laptop, a\n" +
			"wiped disk. IT REMOVES THE HUB'S RECORD AND NOTHING ELSE. If that machine\n" +
			"ever comes back it is still holding cards, directories and sessions this\n" +
			"hub has now forgotten about.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := f.open()
			if err != nil {
				return err
			}
			defer func() { _ = store.Close() }()

			r, err := store.ByName(args[0])
			if err != nil {
				return knownRooms(store, args[0], err)
			}
			cards, err := store.CardCount(r.ID)
			if err != nil {
				return err
			}
			// A connected room is not deleted, even with `--force`. Checked first, so the message is about that.
			if r.LikelyAttached() {
				return fmt.Errorf("%s was heard from at %s, so it is still attached. "+
					"stop it there first. forcing is for a machine that is never "+
					"coming back", r.Name, r.LastSeen.Local().Format("15:04:05"))
			}
			// A room that never connected holds nothing and has nothing to confirm.
			if !force && r.EverConnected() {
				if !r.Marked() {
					return fmt.Errorf("%s is not marked for deletion. "+
						"`%s %s` first, clear its cards, and let it "+
						"finish. `--force` skips all of that and is for a machine that "+
						"is never coming back", r.Name, atriumCmd("rooms mark"), r.Name)
				}
				if cards > 0 {
					return fmt.Errorf("%s was last seen holding %d card(s). clear them on "+
						"that machine first: they are work, on a computer this hub does not "+
						"own, and forgetting them here does not stop them", r.Name, cards)
				}
				// An empty cache confirms nothing: the room must have said, while attached, that it holds nothing.
				if r.ClearedAt == nil {
					return fmt.Errorf("%s has never told this hub it is finished. start it, "+
						"let it say it is holding nothing, then stop it and remove it. "+
						"`--force` skips that and is for a machine that is never coming "+
						"back", r.Name)
				}
			}
			why := "removed from the hub"
			if force {
				why = fmt.Sprintf("forced out with %d card(s) last seen on it", cards)
				if err := store.Force(r.ID, why); err != nil {
					return err
				}
				f.nudge()
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "%s is gone from this hub.\n", r.Name)
				fmt.Fprintln(out, "that machine still has whatever it had. nothing there was "+
					"stopped, cleaned up or told.")
				return nil
			}
			if err := store.Remove(r.ID, why); err != nil {
				return err
			}
			f.nudge()
			fmt.Fprintf(cmd.OutOrStdout(), "%s is gone from this hub\n", r.Name)
			return nil
		},
	}
	f.bind(c, prefix)
	f.bindBoard(c, prefix)
	c.Flags().BoolVar(&force, "force", false,
		"remove a room that is never coming back, without its confirmation")
	return c
}

// knownRooms turns "no room by that name" into the list that would have worked.
func knownRooms(store *hubstore.Store, asked string, cause error) error {
	if !errors.Is(cause, hubstore.ErrNoSuchRoom) {
		return cause
	}
	rooms, err := store.Rooms()
	if err != nil || len(rooms) == 0 {
		return fmt.Errorf("this hub has no room called %q, and no rooms at all. "+
			"`%s %s` makes one", asked, atriumCmd("rooms add"), asked)
	}
	names := make([]string, 0, len(rooms))
	for _, r := range rooms {
		names = append(names, r.Name)
	}
	return fmt.Errorf("this hub has no room called %q. it has: %s",
		asked, strings.Join(names, ", "))
}
