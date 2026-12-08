package promptline

import "testing"

func TestPromptOfDropsTheBannerAWokenCardWasTyped(t *testing.T) {
	typed := "Message from the human, sent through atrium:\n\nare you still there?"
	for _, content := range []any{typed, []any{map[string]any{"type": "text", "text": typed}}} {
		p, ok := PromptOf(content)
		if !ok || p.Kind != PromptOperator || p.Text != "are you still there?" {
			t.Errorf("PromptOf(%#v) = %+v, %v; want the operator's words alone", content, p, ok)
		}
	}
}
