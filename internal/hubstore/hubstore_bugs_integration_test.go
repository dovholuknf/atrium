//go:build integration

package hubstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// a pending room is never stored as approved.
func TestReproPendingRoomNeverStoredApproved(t *testing.T) {
	s := open(t)
	if _, err := s.db.Exec(`CREATE TRIGGER stop_pending BEFORE UPDATE OF pending ON room
		BEGIN SELECT RAISE(ABORT, 'the hub died here'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPending("lagos", TransportDirect); err != nil {
		t.Fatalf("a pending room needs one insert and no update: %v", err)
	}
	if r, err := s.ByName("lagos"); err != nil || r.State != StatePending {
		t.Fatalf("a pending room is stored as %v, %v", r, err)
	}
}

// clipped text is still valid UTF-8.
func TestReproClipBytesKeepsValidUTF8(t *testing.T) {
	if got := clipBytes("éx", 2); !utf8.ValidString(got) {
		t.Fatalf("clipBytes(\"éx\", 2) = %q, broken UTF-8", got)
	}
}

// the refusal names every status that is valid.
func TestReproStatusRefusalNamesEveryStatus(t *testing.T) {
	s := open(t)
	_, err := s.ItemSetStatus("f-x", "bogus", "orch")
	if err == nil {
		t.Fatal("a bogus status was accepted")
	}
	for _, st := range []string{ItemOpen, ItemHeld, ItemInProgress, ItemBuilt, ItemBlocked, ItemIncomplete, ItemDone, ItemDropped} {
		if !strings.Contains(err.Error(), st) {
			t.Errorf("the refusal %q leaves out %q", err, st)
		}
	}
}

// a late report does not reopen a done item.
func TestReproLateReportKeepsDoneItem(t *testing.T) {
	s := open(t)
	if _, err := s.ItemFile(newItem("f-late", "fabric")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE backlog_item SET card = 'c9' WHERE id = 'f-late'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ItemSetStatus("f-late", ItemDone, "orch"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ItemFollow("c9", "done", "c9"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ItemGet("f-late"); got.Status != ItemDone {
		t.Fatalf("a late report moved a done item to %q", got.Status)
	}
}

// a backup that cannot be written does not halt the hub.
func TestReproFailedBackupDoesNotHaltTheHub(t *testing.T) {
	s := open(t)
	dir := filepath.Join(t.TempDir(), "backups")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if f, err := os.Create(filepath.Join(dir, "probe")); err == nil {
		_ = f.Close()
		t.Skip("this account writes into a read-only folder")
	}
	if _, err := s.Snapshot(dir); err == nil {
		t.Fatal("the snapshot was meant to fail")
	}
	if halted, why := s.Halted(); halted {
		t.Fatalf("a failed backup halted the hub: %v", why)
	}
}
