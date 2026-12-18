package safepath

import (
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// Same says whether a and b name one folder or file, lexically, under this machine's case rule.
func Same(a, b string) bool { return SameOn(runtime.GOOS, a, b) }

// Within says whether p is root or lies under it, lexically, under this machine's case rule.
func Within(root, p string) bool { return WithinOn(runtime.GOOS, root, p) }

// SameOn is Same for paths of the machine whose GOOS is goos, which may not be this one.
func SameOn(goos, a, b string) bool { return normOn(goos, a) == normOn(goos, b) }

// WithinOn is Within for paths of the machine whose GOOS is goos, which may not be this one.
func WithinOn(goos, root, p string) bool {
	r, q := normOn(goos, root), normOn(goos, p)
	if r == "." {
		return q == "." || q != ".." && !strings.HasPrefix(q, "../") && !strings.HasPrefix(q, "/") && !(len(q) > 1 && q[1] == ':')
	}
	return q == r || strings.HasPrefix(q, strings.TrimRight(r, "/")+"/")
}

// foldsCase is whether a machine's usual volumes ignore case.
func foldsCase(goos string) bool { return goos == "windows" || goos == "darwin" }

// normOn is p cleaned, with forward slashes, and lowered where the machine ignores case.
func normOn(goos, p string) string {
	if goos == runtime.GOOS {
		p = filepath.ToSlash(filepath.Clean(filepath.FromSlash(p)))
	} else {
		if goos == "windows" {
			p = strings.ReplaceAll(p, `\`, "/")
		}
		p = path.Clean(p)
	}
	if foldsCase(goos) {
		return strings.ToLower(p)
	}
	return p
}
