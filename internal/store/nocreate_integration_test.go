//go:build integration

package store

import (
	"errors"
	"testing"
)

// A session with NoCreate makes no card, and one that already has a card is refreshed as ever.
func TestRegisterNoCreateMakesNoCardAndKeepsAnExistingOne(t *testing.T) {
	t.Parallel()
	s := openTestStore(t)
	if _, _, err := s.Register(Observed{WireName: "fresh", Worktree: "/tmp/fresh", Runner: "claude", NoCreate: true}); !errors.Is(err, ErrNoCreate) {
		t.Fatalf("want ErrNoCreate, got %v", err)
	}
	had := claimCard(t, s, "had")
	got, made, err := s.Register(Observed{WireName: "had", Worktree: "/tmp/had", Runner: "claude", NoCreate: true})
	if err != nil || made || got.ID != had.ID {
		t.Fatalf("an existing card: %v %v %+v", err, made, got)
	}
}
