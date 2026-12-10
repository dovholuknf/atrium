//go:build integration && windows

package api

import (
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

var getShortPathName = syscall.NewLazyDLL("kernel32.dll").NewProc("GetShortPathNameW")

func shortOf(p string) string {
	in, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return ""
	}
	buf := make([]uint16, 1024)
	n, _, _ := getShortPathName.Call(uintptr(unsafe.Pointer(in)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || int(n) > len(buf) {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// platformForms is the Windows spellings of file: upper and lower case, backslashes and slashes, the `\\?\` prefix, the
// 8.3 short name and the folder's short name.
func platformForms(t *testing.T, dir, file string) []string {
	forms := []string{
		strings.ToUpper(file), strings.ToLower(file),
		strings.ToUpper(filepath.ToSlash(file)),
		`\\?\` + file, `\\?\` + strings.ToUpper(file), `\\?\` + strings.ReplaceAll(file, `\`, `/`),
		`//?/` + filepath.ToSlash(file),
		`\\.\` + file,
		`\\localhost\` + strings.Replace(file, ":", "$", 1),
		file + `.`, file + ` `, file + `::$DATA`,
	}
	if s := shortOf(file); s != "" {
		forms = append(forms, s, `\\?\`+s)
	}
	if s := shortOf(dir); s != "" {
		forms = append(forms, filepath.Join(s, filepath.Base(file)))
	}
	return forms
}

func platformCaseForms(p string) []string {
	return []string{strings.ToUpper(p), strings.ToLower(p)}
}

// junctionTo makes link a junction to target, which needs no privilege.
func junctionTo(t *testing.T, link, target string) bool {
	cmd := exec.Command("cmd", "/c", "mklink", "/J", link, target)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Logf("no junction: %v %s", err, out)
		return false
	}
	return true
}
