//go:build windows

package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func shortName(t *testing.T, p string) string {
	t.Helper()
	u, _ := syscall.UTF16PtrFromString(p)
	buf := make([]uint16, 1024)
	n, err := syscall.GetShortPathName(u, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		t.Skip("no 8.3 name on this volume")
	}
	return syscall.UTF16ToString(buf[:n])
}

func TestWindowsSpellingsStayInTheCard(t *testing.T) {
	root := t.TempDir()
	card := filepath.Join(root, "a card with a long name")
	secret := filepath.Join(root, "another card folder")
	os.MkdirAll(card, 0o755)
	os.MkdirAll(secret, 0o755)
	os.WriteFile(filepath.Join(secret, "s.txt"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(card, "ok.txt"), []byte("x"), 0o644)
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(card, "jn"), secret).CombinedOutput(); err != nil {
		t.Skipf("no junction: %v %s", err, out)
	}
	none := func() []string { return nil }
	deny := map[string]string{
		"junction":       filepath.Join(card, "jn", "s.txt"),
		"short outside":  filepath.Join(shortName(t, secret), "s.txt"),
		"verbatim":       `\\?\` + filepath.Join(secret, "s.txt"),
		"unc admin":      `\\localhost\` + strings.Replace(filepath.Join(secret, "s.txt"), ":", "$", 1),
		"short junction": filepath.Join(shortName(t, card), "jn", "s.txt"),
	}
	for name, p := range deny {
		if r, _, err := containedOrOpen(card, p, none); err == nil {
			t.Errorf("%s opened %s -> %s", name, p, r)
		}
	}
	allow := map[string]string{
		"short inside":    filepath.Join(shortName(t, card), "ok.txt"),
		"verbatim inside": `\\?\` + filepath.Join(card, "ok.txt"),
		"unc inside":      `\\localhost\` + strings.Replace(filepath.Join(card, "ok.txt"), ":", "$", 1),
	}
	for name, p := range allow {
		if _, _, err := containedOrOpen(card, p, none); err != nil {
			t.Logf("%s refused (safe, only unhelpful): %v", name, err)
		}
	}
}
