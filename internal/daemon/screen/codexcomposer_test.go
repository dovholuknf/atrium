package screen

import (
	"strings"
	"testing"
)

func codexFrame(composer string) []byte {
	rule := strings.Repeat("─", 40)
	return []byte("• done\r\n" + rule + "\r\n" + composer + "\r\n" + rule + "\r\n  GPT · dir\r\n  ? for shortcuts\r\n")
}

func TestCodexComposerHoldingTextIsSeen(t *testing.T) {
	held := codexFrame("› Hi codex\r\n  Earth to codex?")
	if !FrameCodexHoldsText(held, 80, 24) {
		t.Fatal("two lines left in the codex composer were not seen")
	}
}

func TestAnEmptyCodexComposerHoldsNothing(t *testing.T) {
	if FrameCodexHoldsText(codexFrame("› "+CodexPlaceholder), 80, 24) {
		t.Fatal("the placeholder was read as text")
	}
	if FrameCodexHoldsText(codexFrame("› "), 80, 24) {
		t.Fatal("a bare prompt was read as text")
	}
}
