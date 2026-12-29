package docshare

import (
	"bytes"
	"path"
	"regexp"
	"strings"
)

// The secret checks a hub document passes before it is stored. They catch the unambiguous shapes only, for the accident
// of a model that pastes `.env` into a report. They are not a guarantee.
//
// SecretFileName checks the resolved target of a path, because a link `notes.md -> .env` passes a check on the name
// that was asked for. SecretContent checks every way in, because an agent can read `.env` and send it as content.

// Rule names, as the API answers them. Part of the contract with the board.
const (
	RuleFileName = "secret-file-name"
	RulePEM      = "pem-private-key"
	RuleGitHub   = "github-token"
	RuleAWS      = "aws-access-key"
	RuleSlack    = "slack-token"
	RuleJWT      = "jwt"
	RuleZrok     = "zrok-token"
)

type contentRule struct {
	name string
	// hint is a literal every match contains. Checked first, because a regular
	// expression over twenty megabytes of image is the slow way to say no.
	hints [][]byte
	re    *regexp.Regexp
}

var contentRules = []contentRule{
	{RulePEM, [][]byte{[]byte("PRIVATE KEY")},
		regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----`)},
	{RuleGitHub, [][]byte{[]byte("gh"), []byte("github_pat_")},
		regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{22,}`)},
	{RuleAWS, [][]byte{[]byte("AKIA")}, regexp.MustCompile(`AKIA[0-9A-Z]{16}`)},
	{RuleSlack, [][]byte{[]byte("xox")}, regexp.MustCompile(`xox[abeoprs]-[A-Za-z0-9-]{10,}`)},
	{RuleJWT, [][]byte{[]byte("eyJ")},
		regexp.MustCompile(`eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}`)},
	// A zrok token has no shape of its own: an account token and a share token are
	// both twelve letters and digits, which is every English word's cousin. What is
	// recognisable is where one is put, so this names the places. That is why the
	// rule is weaker than the others, and said so in the notes.
	{RuleZrok, caseVariants("zrok"),
		regexp.MustCompile(`(?i)zrok\s+(?:enable|access\s+private|reserve\s+private)\s+(?:--\S+\s+)*[A-Za-z0-9]{8,}` +
			`|(?i:zrok[_-]?(?:account[_-]?|admin[_-]?|api[_-]?|share[_-]?)?token)["']?\s*[=:]\s*["']?[A-Za-z0-9]{8,}` +
			`|--zrok-private[ =]+[A-Za-z0-9]{8,}`)},
}

// caseVariants is every upper and lower case spelling of a literal, so a hint can be matched
// with bytes.Contains and still agree with a (?i) pattern. A hint that is case-sensitive while its
// pattern is not would let `ZROK_TOKEN=...` skip the check.
func caseVariants(lit string) [][]byte {
	out := [][]byte{nil}
	for _, r := range lit {
		lo, up := strings.ToLower(string(r)), strings.ToUpper(string(r))
		var next [][]byte
		for _, p := range out {
			next = append(next, append(append([]byte{}, p...), lo...))
			if up != lo {
				next = append(next, append(append([]byte{}, p...), up...))
			}
		}
		out = next
	}
	return out
}

// SecretContent names the first rule the bytes break, or "".
func SecretContent(b []byte) string {
	for _, r := range contentRules {
		hit := false
		for _, h := range r.hints {
			if bytes.Contains(b, h) {
				hit = true
				break
			}
		}
		if hit && r.re.Match(b) {
			return r.name
		}
	}
	return ""
}

// secretDirs are directories whose every file is refused, at any depth, lower case. Each holds
// credentials by design: git's, ssh's, zrok's environment, the cloud CLIs', gpg's and docker's.
var secretDirs = map[string]bool{
	".git": true, ".ssh": true, ".zrok": true, ".zrok2": true,
	".aws": true, ".kube": true, ".gnupg": true, ".docker": true,
}

// secretNames are exact names, lower case.
var secretNames = map[string]bool{
	".npmrc": true, ".netrc": true, ".pgpass": true, ".git-credentials": true, ".htpasswd": true,
	// Atrium's own, from the hub's key directory.
	"zrok-share": true, "room.json": true, "hub.db": true, "ca.key": true, "ca.crt": true,
}

// windowsName is a path segment as Windows reads it: cut at the first `:` (an NTFS stream, `a.pem::$DATA`,
// `.env:alt`), then trailing dots and spaces dropped (`key.pem.` and `key.pem ` open `key.pem`). Done on every
// platform, because a card's files can be read on a Windows machine whatever the hub runs on.
func windowsName(seg string) string {
	if i := strings.IndexByte(seg, ':'); i >= 0 {
		seg = seg[:i]
	}
	return strings.TrimRight(seg, ". \t")
}

// SecretFileName reports whether a path is refused by name. The caller has already resolved it through symlinks and
// made it relative to the card. It ignores case, matches directories (`.git/`, `.ssh/`) on every segment, and matches
// files on the last.
func SecretFileName(rel string) bool {
	rel = strings.ReplaceAll(rel, `\`, "/")
	segs := strings.Split(rel, "/")
	for i, seg := range segs {
		seg = windowsName(strings.ToLower(seg))
		if seg == "" {
			continue
		}
		if i < len(segs)-1 {
			if secretDirs[seg] {
				return true
			}
			continue
		}
		if secretDirs[seg] || secretNames[seg] {
			return true
		}
		switch {
		case strings.HasPrefix(seg, ".env"),
			strings.HasPrefix(seg, "id_rsa"),
			strings.HasPrefix(seg, "id_ed25519"),
			strings.HasPrefix(seg, "id_ecdsa"),
			strings.HasPrefix(seg, "id_dsa"),
			strings.HasPrefix(seg, "credentials"),
			strings.HasSuffix(seg, ".pem"),
			strings.HasSuffix(seg, ".key"),
			strings.HasSuffix(seg, ".p12"),
			strings.HasSuffix(seg, ".pfx"),
			strings.HasSuffix(seg, ".kdbx"),
			strings.HasSuffix(seg, ".token"):
			return true
		}
		// `.env.local` and `prod.env` are both the shape. A trailing `.env` is
		// the second.
		if path.Ext(seg) == ".env" {
			return true
		}
	}
	return false
}
