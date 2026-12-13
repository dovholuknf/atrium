package cli

import (
	"context"
	"testing"
)

func TestLinkOutlivesTheStopSignal(t *testing.T) {
	sig, stop := context.WithCancel(context.Background())
	link, linkStop := linkContext()
	defer linkStop()
	stop()
	<-sig.Done()
	if link.Err() != nil {
		t.Fatal("the link ended with the stop signal, so a held restart drops the room off its hub")
	}
	linkStop()
	if link.Err() == nil {
		t.Fatal("the link must end when the room returns")
	}
}
