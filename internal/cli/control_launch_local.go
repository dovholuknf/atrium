package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/link"
)

// launchLocalWait bounds the post to /v1/launch, which often takes longer than the 8 s other calls get. Under
// launchAcrossWait, so the hub's own sentence reaches the caller. ATRIUM_LAUNCH_WAIT overrides it for a test.
func launchLocalWait() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("ATRIUM_LAUNCH_WAIT")); err == nil && d > 0 {
		return d
	}
	return 45 * time.Second
}

// launchAttempts is, per directory, the card ids on the room before a launch whose answer was lost. The next launch
// there looks for a newer card first, so it is not started twice.
var launchAttempts = struct {
	sync.Mutex
	known map[string]map[string]bool
	keys  map[string]string
}{known: map[string]map[string]bool{}, keys: map[string]string{}}

// newLaunchKey is a random key for one launch, made on its first attempt.
func newLaunchKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func launchAttemptKey(cwd string) string {
	return strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(cwd), "\\", "/"), "/"))
}

// listLaunchRows is the cards on this room, or false when they cannot be read.
func listLaunchRows(ctx context.Context) ([]card, bool) {
	var body struct {
		Tasks []card `json:"tasks"`
	}
	if err := ask(ctx, http.MethodGet, "/v1/tasks", nil, &body); err != nil {
		return nil, false
	}
	return body.Tasks, true
}

func launchRowsOf(cards []card) []link.LaunchRow {
	rows := make([]link.LaunchRow, len(cards))
	for i, c := range cards {
		rows[i] = link.LaunchRow{ID: c.ID, Worktree: c.Worktree, Created: c.Created}
	}
	return rows
}

// pickLaunched is the card among `cards` that the rule names, or nil.
func pickLaunched(known map[string]bool, cwd string, cards []card) *card {
	id := link.PickLaunched(known, cwd, launchRowsOf(cards))
	for i := range cards {
		if id != "" && cards[i].ID == id {
			return &cards[i]
		}
	}
	return nil
}

// postLaunch posts /v1/launch and fills t. A lost answer is not a failed launch, so a new card in `cwd` that was not
// listed before the post is taken as its own, and recovered is true.
func postLaunch(ctx context.Context, cwd string, req map[string]any, t *card) (recovered bool, err error) {
	key := launchAttemptKey(cwd)
	before, canTell := listLaunchRows(ctx)

	// The card of a lost answer may have turned up since.
	launchAttempts.Lock()
	prior := launchAttempts.known[key]
	launchKey := launchAttempts.keys[key]
	launchAttempts.Unlock()
	if launchKey == "" {
		launchKey = newLaunchKey()
	}
	req["launch_key"] = launchKey
	if prior != nil && canTell {
		if found := pickLaunched(prior, cwd, before); found != nil {
			clearLaunchAttempt(key)
			*t = *found
			return true, nil
		}
	}

	known := link.IDSet(launchRowsOf(before))
	err = askFor(ctx, launchLocalWait(), http.MethodPost, "/v1/launch", req, t)
	if err == nil {
		clearLaunchAttempt(key)
		// A replay is the card an earlier attempt filed, which is a recovery in what the caller is told.
		return t.LaunchReplay, nil
	}
	var refused *peerToolErr
	if errors.As(err, &refused) && refused.code != http.StatusBadGateway {
		// The room answered no, so nothing was started.
		clearLaunchAttempt(key)
		return false, err
	}
	if !canTell {
		return false, err
	}
	// Ids from the older attempt stay in the snapshot, so its card is still not taken for this one's.
	for id := range prior {
		known[id] = true
	}
	if cards, ok := listLaunchRows(ctx); ok {
		if found := pickLaunched(known, cwd, cards); found != nil {
			clearLaunchAttempt(key)
			*t = *found
			return true, nil
		}
	}
	// The room queues a keyed post behind the attempt still starting and answers it with that card.
	if rerr := askFor(ctx, launchLocalWait(), http.MethodPost, "/v1/launch", req, t); rerr == nil {
		clearLaunchAttempt(key)
		return true, nil
	}
	launchAttempts.Lock()
	launchAttempts.known[key] = known
	launchAttempts.keys[key] = launchKey
	launchAttempts.Unlock()
	return false, err
}

func clearLaunchAttempt(key string) {
	launchAttempts.Lock()
	delete(launchAttempts.known, key)
	delete(launchAttempts.keys, key)
	launchAttempts.Unlock()
}
