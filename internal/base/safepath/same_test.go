package safepath

import (
	"runtime"
	"testing"
)

func TestSameAndWithinOnBothCaseRules(t *testing.T) {
	type c struct {
		goos       string
		a, b       string
		same, with bool
	}
	cases := []c{
		{"windows", `C:\Work`, `c:/work`, true, true},
		{"windows", `C:/ab`, `C:/a`, false, false},
		{"windows", `C:/a`, `C:/ab`, false, false},
		{"windows", `C:/a/`, `C:\A`, true, true},
		{"windows", `C:/a`, `c:\A\b\..\c`, false, true},
		{"windows", `C:/a/b`, `C:/a/../x`, false, false},
		{"windows", `C:/`, `D:/x`, false, false},
		{"windows", `C:/`, `c:/x`, false, true},
		{"darwin", `/Users/Al`, `/users/al/x`, false, true},
		{"linux", `/home/al`, `/home/AL`, false, false},
		{"linux", `/home/al`, `/home/al/`, true, true},
		{"linux", `/home/al`, `/home/al/x/../y`, false, true},
		{"linux", `/home/al`, `/home/alex`, false, false},
		{"linux", `/home/al/b`, `/home/al/../x`, false, false},
		{"linux", `/`, `/x`, false, true},
		{"linux", `/a`, `/a\b`, false, false},
		{"linux", `.`, `x/y`, false, true},
		{"linux", `.`, `../x`, false, false},
		{"linux", `.`, `/x`, false, false},
	}
	for _, c := range cases {
		if got := SameOn(c.goos, c.a, c.b); got != c.same {
			t.Errorf("SameOn(%s, %q, %q) = %v, want %v", c.goos, c.a, c.b, got, c.same)
		}
		if got := WithinOn(c.goos, c.a, c.b); got != c.with {
			t.Errorf("WithinOn(%s, %q, %q) = %v, want %v", c.goos, c.a, c.b, got, c.with)
		}
	}
}

func TestSameAndWithinFollowThisMachine(t *testing.T) {
	folds := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	if got := Same("/Tmp/X", "/tmp/x"); got != folds {
		t.Errorf("Same of two spellings = %v, this machine folds case = %v", got, folds)
	}
	if got := Within("/Tmp", "/tmp/x/y"); got != folds {
		t.Errorf("Within of two spellings = %v, this machine folds case = %v", got, folds)
	}
}
