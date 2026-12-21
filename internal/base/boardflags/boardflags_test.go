package boardflags

import "testing"

func TestFlagsReadEncodeAndPages(t *testing.T) {
	if v := Read(""); v.Set || len(v.Flags) != 0 {
		t.Fatalf("an unwritten row read as %+v", v)
	}
	raw, err := Encode(map[string]bool{"previews": true, "markup": true, "previewlive": false})
	if err != nil {
		t.Fatal(err)
	}
	if v := Read(raw); !v.Set || !v.Flags["previews"] {
		t.Fatalf("read back as %+v", v)
	}
	if p, m, l := Pages(raw); !p || !m || l {
		t.Fatalf("pages read %v %v %v", p, m, l)
	}
	if p, m, l := Pages(""); p || m || l {
		t.Fatal("an unset flag is on")
	}
	if _, err := Encode(map[string]bool{"<b>": true}); err == nil {
		t.Fatal("a bad name was taken")
	}
}

func TestMicOnUnlessSetOff(t *testing.T) {
	for raw, want := range map[string]bool{"": true, `{}`: true, `{"mic":true}`: true, `{"mic":false}`: false, `{"walk":false}`: true} {
		if got := MicOn(raw); got != want {
			t.Errorf("MicOn(%q) = %v, want %v", raw, got, want)
		}
	}
}
