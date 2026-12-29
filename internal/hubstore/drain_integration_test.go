//go:build integration

package hubstore

import (
	"path/filepath"
	"testing"
)

// A drain survives the store being closed and opened again, and an attach does not clear it.
func TestADrainSurvivesARestartAndAnAttach(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r := added(t, s, "sg4")
	if err := s.SetDraining(r.ID, true, "clint"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.Seen(r.ID, "sg4", "v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClearExpectedOffline(r.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(r.ID)
	if got.DrainingAt == nil || got.DrainingBy != "clint" || got.State != StateActive {
		t.Fatalf("the drain did not survive: %+v", got)
	}
	if err := s.SetDraining(r.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.Get(r.ID); got.DrainingAt != nil || got.DrainingBy != "" {
		t.Fatalf("the drain was not ended: %+v", got)
	}
}
