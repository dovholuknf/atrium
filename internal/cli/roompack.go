package cli

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dovholuknf/atrium/internal/link"
	"github.com/dovholuknf/atrium/internal/link/wire"
	"github.com/dovholuknf/atrium/internal/roomspec"
)

// packSyncEvery is how often a room asks whether its agent pack moved: one ls-remote through its own forwarder. It is the
// fallback for a room that missed the hub's notice, which starts a pass at once (kickPackSync).
const packSyncEvery = 5 * time.Minute

var (
	packSyncKick   = make(chan struct{}, 1)
	packSyncFailed atomic.Pointer[string]
)

// kickPackSync starts a pass now, and is a no-op while one is already waiting to run.
func kickPackSync() {
	select {
	case packSyncKick <- struct{}{}:
	default:
	}
}

// packSyncFailure is why the last pass failed, "" when it did not, for the room's setup checklist.
func packSyncFailure() string {
	if p := packSyncFailed.Load(); p != nil {
		return *p
	}
	return ""
}

// packSyncLoop keeps this room's agent pack in step with the hub: the packs of the room's own spec when it names any,
// else the hub's default (`atrium rooms pack set`). A pack whose record names the commit the hub has is left alone.
// It is fetched through the room's own hub forwarder on agent, as a read with no card, and installed by the same
// step as `atrium room setup`. A pass that cannot be done is logged once per change and tried again.
func packSyncLoop(ctx context.Context, room string, d wire.Dialer, agent string) {
	t := time.NewTimer(30 * time.Second)
	defer t.Stop()
	last := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-packSyncKick:
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		msg := packSyncOnce(cctx, room, d, agent)
		cancel()
		if msg != last {
			log.Printf("[pack] %s", msg)
			last = msg
		}
		// a pass that failed (the hub restarting, a clone that did not finish) is tried again soon, not in five minutes
		if packSyncFailure() != "" {
			t.Reset(time.Minute)
		} else {
			t.Reset(packSyncEvery)
		}
	}
}

// packSyncOnce is one pass, and what it did as one line.
func packSyncOnce(ctx context.Context, room string, d wire.Dialer, agent string) string {
	packs, err := roomPacks(ctx, d, room)
	if err != nil {
		noteFailure(err.Error())
		return err.Error()
	}
	noteFailure("")
	if len(packs) == 0 {
		return "the hub names no agent pack for this room. `atrium rooms pack set <owner>/<repo>` on the hub names one"
	}
	ad, err := roomspec.ForOS(runtime.GOOS)
	if err != nil {
		noteFailure(err.Error())
		return err.Error()
	}
	spec := &roomspec.Spec{Version: 1, Name: room, OS: runtime.GOOS, Account: roomspec.OSFS{}.Login(), Packs: packs}
	steps := roomspec.SyncPacks(spec, ad, roomspec.Host{FS: roomspec.OSFS{}, Env: roomspec.OSEnv{}, Tools: execTools{}, Checkout: roomspec.LinkedCheckout,
		Fetch: packFetcher{hubAddr: agent, hidden: true}})
	var parts, failed []string
	for _, s := range steps {
		parts = append(parts, fmt.Sprintf("%s %s %s", s.Step, s.Status, s.Detail))
		// a pack step that only warned wrote no record (a folder on its way is a link, or no source), so the room would
		// otherwise say "no agent pack installed" with no reason. Say why on its row.
		if s.Status == roomspec.StatusFail || (s.Status == roomspec.StatusWarn && strings.HasPrefix(s.Step, "agent-pack")) {
			failed = append(failed, s.Detail)
		}
	}
	noteFailure(strings.Join(failed, "; "))
	return strings.Join(parts, "; ")
}

// noteFailure keeps why a pass failed for the setup checklist, "" for one that did not.
func noteFailure(why string) {
	if why == "" {
		packSyncFailed.Store(nil)
		return
	}
	why = "agent pack apply failed: " + why
	packSyncFailed.Store(&why)
}

// roomPacks is the packs of the room's spec, or the hub's default pack for claude, or none.
func roomPacks(ctx context.Context, d wire.Dialer, room string) ([]roomspec.Pack, error) {
	raw, _, err := link.FetchRoomSpec(ctx, d, room)
	switch {
	case err == nil:
		if spec, perr := roomspec.Parse(raw); perr == nil && len(spec.Packs) > 0 {
			return spec.Packs, nil
		}
	case !errors.Is(err, link.ErrNoRoomSpec):
		return nil, fmt.Errorf("could not ask the hub for this room's spec: %v", err)
	}
	pk, err := link.FetchRoomPack(ctx, d, room)
	if errors.Is(err, link.ErrNoRoomPack) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not ask the hub for its agent pack: %v", err)
	}
	if why := roomspec.CheckPackArg(pk.Repo, pk.Branch); why != "" {
		return nil, fmt.Errorf("the hub's agent pack %s is not used: %s", pk.Repo, why)
	}
	if err := roomspec.CheckManifestText(pk.Manifest); err != nil {
		return nil, fmt.Errorf("the hub's agent pack layout is not used: %v", err)
	}
	return []roomspec.Pack{{Runner: "claude", Repo: pk.Repo, Branch: pk.Branch, Manifest: pk.Manifest}}, nil
}
