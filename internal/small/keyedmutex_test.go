package small

import "testing"

func TestHeldKeyIsStable(t *testing.T) {
	k := NewKeyedMutex()
	defer k.Lock("task:b", "task:a", "resume:c")()
	for i := 0; i < 50; i++ {
		if got := k.HeldKey(); got != "resume:c" {
			t.Fatalf("HeldKey = %q, want resume:c every time", got)
		}
	}
}
