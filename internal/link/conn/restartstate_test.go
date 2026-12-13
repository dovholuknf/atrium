package conn

import (
	"testing"
	"time"
)

func TestRestartingSinceFollowsTheRoomsWordAndExpires(t *testing.T) {
	h := &Hub{rooms: map[string]*attached{}}
	a := &attached{name: "sg3"}
	h.rooms["sg3"] = a
	if _, ok := h.RestartingSince("sg3"); ok {
		t.Fatal("restarting before the room said so")
	}
	if !h.noteRestarting("sg3", a) {
		t.Fatal("a restarting note from the live connection was ignored")
	}
	if _, ok := h.RestartingSince("sg3"); !ok {
		t.Fatal("not restarting after the room said so")
	}
	h.restarting["sg3"] = time.Now().Add(-restartingCap - time.Second)
	if _, ok := h.RestartingSince("sg3"); ok {
		t.Fatal("still restarting past the cap")
	}
	if len(h.restarting) != 0 {
		t.Fatal("the expired entry was not pruned")
	}
	h.noteRestarting("sg3", a)
	h.ForgetRestarting("sg3")
	if _, ok := h.RestartingSince("sg3"); ok {
		t.Fatal("still restarting after the room was deleted")
	}
	if h.noteRestarting("sg3", &attached{name: "sg3"}) {
		t.Fatal("a note from a replaced connection was taken")
	}
}
