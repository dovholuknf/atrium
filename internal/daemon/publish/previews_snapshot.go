package publish

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/dovholuknf/atrium/internal/api"
	"github.com/dovholuknf/atrium/internal/base/docshare"
	"github.com/dovholuknf/atrium/internal/base/safepath"
)

// A snapshot is a copy of what a card can show. It is read once, here, through the viewer's own containment, and
// nothing of the card is read again once it is public.

const DocShareSpeedBump = "this looks like it holds a secret, so it was not shared. That check is a speed bump, " +
	"not a guarantee: it cannot see a secret in a picture or a password written as a sentence"

func DocShareErr(code int, format string, a ...any) error {
	return &api.DocShareError{Code: code, Msg: fmt.Sprintf(format, a...)}
}

func RealRel(root, real, fallback string) string {
	r := root
	if e, err := filepath.EvalSymlinks(r); err == nil {
		r = e
	}
	if rel, err := filepath.Rel(r, real); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return fallback
}

// Contain resolves a path the board names for a card the way its viewer does. Nil is the card's folder alone.
type Contain func(card, want string) (string, error)

type snapBuilder struct {
	root    string
	contain Contain
	total   int64
	files   []PreviewFile
	seen    map[string]bool
}

// add reads one file of the card into the snapshot under key. A text file is held to the secret check.
func (b *snapBuilder) add(key, rel, ct string, textual bool, limit int64) error {
	contain := b.contain
	if contain == nil {
		contain = safepath.Contained
	}
	real, err := contain(b.root, rel)
	if err != nil {
		return DocShareErr(http.StatusForbidden, "%s", safepath.ErrOutside.Error())
	}
	fi, err := os.Stat(real)
	if err != nil || fi.IsDir() {
		return DocShareErr(http.StatusNotFound, "no such file: %s", rel)
	}
	if fi.Size() > limit {
		return DocShareErr(http.StatusBadRequest, "%s is over %d MiB", rel, limit>>20)
	}
	if docshare.SecretFileName(RealRel(b.root, real, real)) {
		return DocShareErr(http.StatusForbidden, "%s", DocShareSpeedBump)
	}
	if len(b.files) >= PreviewMaxFiles {
		return DocShareErr(http.StatusBadRequest, "more than %d files", PreviewMaxFiles)
	}
	b.total += fi.Size()
	if b.total > PreviewMaxTotal {
		return DocShareErr(http.StatusBadRequest, "the snapshot is over %d MiB", PreviewMaxTotal>>20)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return DocShareErr(http.StatusForbidden, "cannot read %s", rel)
	}
	if textual {
		if rule := docshare.SecretContent(data); rule != "" {
			return DocShareErr(http.StatusForbidden, "%s (%s)", DocShareSpeedBump, rule)
		}
	}
	b.seen[key] = true
	b.files = append(b.files, PreviewFile{Rel: key, Type: ct, Data: data})
	return nil
}

// SnapshotMarkdown copies a markdown file and the images it drew.
func SnapshotMarkdown(worktree, rel string, images []string, contain Contain) (PreviewSnapshot, error) {
	b := &snapBuilder{root: filepath.FromSlash(worktree), contain: contain, seen: map[string]bool{}}
	if err := b.add(rel, rel, "text/plain; charset=utf-8", true, PreviewMaxDoc); err != nil {
		return PreviewSnapshot{}, err
	}
	for _, im := range markdownImageRefs(b.files[0].Data, rel) {
		if ct, ok := api.ViewImageType(path.Ext(im)); ok && !b.seen[im] {
			if err := b.add(im, im, ct, false, PreviewMaxFile); err != nil {
				if e, is := err.(*api.DocShareError); is && (e.Code == http.StatusNotFound || e.Msg == safepath.ErrOutside.Error()) {
					continue
				}
				return PreviewSnapshot{}, err
			}
		}
	}
	for _, im := range images {
		im = strings.TrimSpace(im)
		if im == "" || b.seen[im] {
			continue
		}
		ct, ok := api.ViewImageType(filepath.Ext(im))
		if !ok {
			return PreviewSnapshot{}, DocShareErr(http.StatusBadRequest, "%s is not an image type that can be shared", im)
		}
		if err := b.add(im, im, ct, false, PreviewMaxFile); err != nil {
			return PreviewSnapshot{}, err
		}
	}
	return PreviewSnapshot{Kind: "md", Path: rel, Title: path.Base(rel), Files: b.files}, nil
}

var (
	mdImageInline = regexp.MustCompile(`!\[[^\]]*\]\(\s*<?([^)\s>]+)`)
	mdImageTag    = regexp.MustCompile(`(?i)<img\b[^>]*\bsrc\s*=\s*["']?([^"'\s>]+)`)
	mdImageDef    = regexp.MustCompile(`(?m)^ {0,3}\[[^\]]+\]:\s*<?([^\s>]+)`)
)

// markdownImageRefs are the card paths of the pictures a markdown file names by a relative path, resolved the way the
// reader resolves them, so a public copy draws them whoever pressed share. A path that leaves the roots is dropped.
func markdownImageRefs(md []byte, rel string) []string {
	var out []string
	dir := path.Dir(rel)
	for _, re := range []*regexp.Regexp{mdImageInline, mdImageTag, mdImageDef} {
		for _, m := range re.FindAllSubmatch(md, -1) {
			ref := string(m[1])
			if i := strings.IndexAny(ref, "?#"); i >= 0 {
				ref = ref[:i]
			}
			if u, err := url.PathUnescape(ref); err == nil {
				ref = u
			}
			if ref == "" || strings.HasPrefix(ref, "/") || strings.Contains(ref, "\\") || previewScheme.MatchString(ref) {
				continue
			}
			full := path.Join(dir, ref)
			if full == ".." || strings.HasPrefix(full, "../") {
				continue
			}
			out = append(out, full)
		}
	}
	return out
}

var (
	previewRefAttr = regexp.MustCompile(`(?i)\b(?:src|href|poster)\s*=\s*["']?([^"'\s>]+)`)
	previewRefURL  = regexp.MustCompile(`(?i)url\(\s*["']?([^"')\s]+)`)
	previewRefImp  = regexp.MustCompile(`(?i)@import\s+["']([^"']+)`)
	previewScheme  = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

var previewTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8",
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".json": "application/json",
	".svg": "image/svg+xml", ".txt": "text/plain; charset=utf-8", ".ico": "image/x-icon",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
}

func previewTypeOf(ext string) (ct string, textual, ok bool) {
	ext = strings.ToLower(ext)
	if ct, ok := api.ViewImageType(ext); ok {
		return ct, false, true
	}
	ct, ok = previewTypes[ext]
	return ct, !strings.HasPrefix(ct, "font/"), ok
}

// SnapshotHTML copies an html file and what it points at inside its own folder, so a page with a style sheet, a script
// and a few pictures works. A reference that leaves the folder, or that names a type that is not a web file, is left
// broken rather than followed.
func SnapshotHTML(worktree, rel string, contain Contain) (PreviewSnapshot, error) {
	b := &snapBuilder{root: filepath.FromSlash(worktree), contain: contain, seen: map[string]bool{}}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	join := func(from, ref string) (key, full string, ok bool) {
		if i := strings.IndexAny(ref, "?#"); i >= 0 {
			ref = ref[:i]
		}
		if ref == "" || strings.HasPrefix(ref, "/") || strings.Contains(ref, "\\") || previewScheme.MatchString(ref) {
			return "", "", false
		}
		full = path.Join(from, ref)
		switch {
		case dir == "" && !strings.HasPrefix(full, ".."):
			key = full
		case dir != "" && strings.HasPrefix(full, dir+"/"):
			key = strings.TrimPrefix(full, dir+"/")
		default:
			return "", "", false
		}
		return key, full, true
	}
	if err := b.add(path.Base(rel), rel, previewTypes[".html"], true, PreviewMaxDoc); err != nil {
		return PreviewSnapshot{}, err
	}
	type item struct{ key, full string }
	queue := []item{{path.Base(rel), rel}}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		ext := strings.ToLower(path.Ext(it.full))
		if ext != ".html" && ext != ".htm" && ext != ".css" {
			continue
		}
		var body []byte
		for _, f := range b.files {
			if f.Rel == it.key {
				body = f.Data
			}
		}
		from := path.Dir(it.full)
		var refs []string
		for _, re := range []*regexp.Regexp{previewRefAttr, previewRefURL, previewRefImp} {
			for _, m := range re.FindAllSubmatch(body, -1) {
				refs = append(refs, string(m[1]))
			}
		}
		for _, ref := range refs {
			key, full, ok := join(from, ref)
			if !ok || b.seen[key] {
				continue
			}
			ct, textual, ok := previewTypeOf(path.Ext(full))
			if !ok {
				continue
			}
			if err := b.add(key, full, ct, textual, PreviewMaxFile); err != nil {
				if e, is := err.(*api.DocShareError); is && e.Code == http.StatusNotFound {
					continue
				}
				return PreviewSnapshot{}, err
			}
			queue = append(queue, item{key, full})
		}
	}
	return PreviewSnapshot{Kind: "html", Path: rel, Title: path.Base(rel), Files: b.files}, nil
}

// SnapshotFile copies one pdf, picture or text file, served on the share as it is. Text and SVG are held to the secret
// check.
func SnapshotFile(worktree, rel string, contain Contain) (PreviewSnapshot, error) {
	b := &snapBuilder{root: filepath.FromSlash(worktree), contain: contain, seen: map[string]bool{}}
	ext := strings.ToLower(path.Ext(rel))
	ct, textual, limit := "text/plain; charset=utf-8", true, int64(PreviewMaxDoc)
	switch api.PageKind(ext) {
	case "pdf":
		ct, textual, limit = "application/pdf", false, PreviewMaxFile
	case "image":
		if t, ok := api.ViewImageType(ext); ok {
			ct, textual, limit = t, false, PreviewMaxFile
		} else {
			ct = "image/svg+xml"
		}
	case "text":
	default:
		return PreviewSnapshot{}, DocShareErr(http.StatusBadRequest, "%s is not a pdf, image or text file", rel)
	}
	if err := b.add(path.Base(rel), rel, ct, textual, limit); err != nil {
		return PreviewSnapshot{}, err
	}
	return PreviewSnapshot{Kind: "file", Path: rel, Title: path.Base(rel), Files: b.files}, nil
}

// SnapshotDownload copies any other file, served on the share as a download under its own name. A file that reads as
// text is held to the secret check.
func SnapshotDownload(worktree, rel string, contain Contain) (PreviewSnapshot, error) {
	b := &snapBuilder{root: filepath.FromSlash(worktree), contain: contain, seen: map[string]bool{}}
	if err := b.add(path.Base(rel), rel, "application/octet-stream", false, PreviewMaxDownload); err != nil {
		return PreviewSnapshot{}, err
	}
	if data := b.files[0].Data; utf8.Valid(data) {
		if rule := docshare.SecretContent(data); rule != "" {
			return PreviewSnapshot{}, DocShareErr(http.StatusForbidden, "%s (%s)", DocShareSpeedBump, rule)
		}
	}
	return PreviewSnapshot{Kind: "download", Path: rel, Title: path.Base(rel), Files: b.files}, nil
}
