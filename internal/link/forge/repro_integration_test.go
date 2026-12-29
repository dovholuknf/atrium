//go:build integration

package forge

import (
	"database/sql"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/hubstore"
	_ "modernc.org/sqlite"
)

// failInserts makes every insert into table fail until the returned func is called.
func failInserts(t *testing.T, path, table string) (restore func()) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TRIGGER repro_fail BEFORE INSERT ON ` + table +
		` BEGIN SELECT RAISE(ABORT, 'the disk went away'); END`); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := db.Exec(`DROP TRIGGER repro_fail`); err != nil {
			t.Fatal(err)
		}
	}
}

// Quality audit, pass 2 bug 14: a CI post that failed half way is repaired by the sender's retry.
func TestReproCIRetryRepairsAPartialSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	st, err := hubstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	x := &ciRig{st: st, fake: &fakeCI{}}
	x.hook = NewCIHook(st, x.fake, nil)
	if x.secret, err = st.MintCIHookSecret(false); err != nil {
		t.Fatal(err)
	}
	x.routes(t, qaRoute)
	body := ciBody("o/r", 1, 1, "CI", "main", "success")

	restore := failInserts(t, path, "ci_delivery")
	if w := x.send(body); w.Code != http.StatusInternalServerError {
		t.Fatalf("the failing post answered %d, wanted 500", w.Code)
	}
	restore()
	w := x.send(body)
	rows, _ := st.CIDeliveriesPending()
	if len(rows) != 1 {
		t.Fatalf("after the retry (%d %s) there are %d deliveries, wanted 1", w.Code, strings.TrimSpace(w.Body.String()), len(rows))
	}
}

// Quality audit, pass 2 bug 14, the same shape in the event hook.
func TestReproEventRetryRepairsAPartialSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	st, err := hubstore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	x := &eventRig{st: st, fake: &fakeCI{}}
	x.hook = NewEventHook(st, x.fake, nil)
	x.hook.From = "land@testhub"
	x.subscribe(t, "alpha~c1", "o/r", "main", false)
	body := landBodyJSON("pushed", landFrom, landTo, 1, "")

	restore := failInserts(t, path, "event_delivery")
	if w := x.post(body); w.Code != http.StatusInternalServerError {
		t.Fatalf("the failing post answered %d, wanted 500", w.Code)
	}
	restore()
	w := x.post(body)
	if !strings.Contains(w.Body.String(), `"subscribers":1`) {
		t.Fatalf("the retry answered %d %s: the subscriber was never queued", w.Code, strings.TrimSpace(w.Body.String()))
	}
}

// Refused CI posts do not write an audit row each.
func TestReproRefusedCIPostsAreNotAuditedWithoutLimit(t *testing.T) {
	x := newCIRig(t)
	body := ciBody("o/r", 1, 1, "CI", "main", "success")
	const posts = 200
	for i := 0; i < posts; i++ {
		x.post("wrong", body)
	}
	if n := len(x.audited("ci-hook-refused")); n >= posts {
		t.Fatalf("%d refused posts wrote %d audit rows", posts, n)
	}
}
