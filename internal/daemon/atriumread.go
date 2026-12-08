package daemon

import (
	"strings"
)

// The built-in read-only list: atrium subcommands that only read, approved at the standing-rule step after every
// human rule, so a rule the human wrote still wins. Only a lone `atrium <verb> ...` matches. Anything that could chain,
// pipe, redirect or substitute is refused, because the approval is for the atrium command and nothing beside it.

const decidedByAtriumRead = "atrium-read"

const atriumReadReason = "a read-only atrium command, approved by atrium's built-in list"

// atriumReadVerb is one read-only verb. subs, when set, are the sub-verbs it allows, with "" for none given.
// denyFlags are the flags that make the verb write. maxArgs, when set, is the most words it reads with, as alias is a
// read with a card and a write with an alias after it.
type atriumReadVerb struct {
	subs      map[string]bool
	denyFlags []string
	maxArgs   int
}

var atriumReadVerbs = map[string]atriumReadVerb{
	"version":      {},
	"peers":        {},
	"status":       {},
	"task":         {denyFlags: []string{"--dismiss"}},
	"resources":    {subs: map[string]bool{"": true}},
	"capabilities": {subs: map[string]bool{"": true, "list": true, "room": true, "which": true, "declared": true}, denyFlags: []string{"--set"}},
	"ci":           {subs: map[string]bool{"runs": true, "run": true, "artifacts": true}},
	"reports":      {subs: map[string]bool{"": true, "list": true, "read": true}},
	"alias":        {denyFlags: []string{"--clear"}, maxArgs: 1},
	"worktree":     {subs: map[string]bool{"list": true, "audit": true}},
	"deploy":       {subs: map[string]bool{"status": true}},
	"drop":         {subs: map[string]bool{"ls": true}},
	"prompt":       {},
	"flow":         {subs: map[string]bool{"roles": true, "items": true, "item": true, "mock-reviews": true, "checks": true, "epoch": true, "deploys": true}},
}

var atriumShellTools = map[string]bool{"Bash": true, "PowerShell": true}

func atriumReadOnly(tool, command string) bool {
	if !atriumShellTools[tool] || strings.ContainsAny(command, ";&|<>`$(){}\r\n") {
		return false
	}
	words, ok := atriumWords(command)
	if !ok || len(words) < 2 || !isAtriumExe(words[0]) {
		return false
	}
	verb, ok := atriumReadVerbs[words[1]]
	if !ok {
		return false
	}
	sub, n := "", 0
	for _, w := range words[2:] {
		for _, f := range verb.denyFlags {
			if w == f || strings.HasPrefix(w, f+"=") {
				return false
			}
		}
		if !strings.HasPrefix(w, "-") {
			if n++; sub == "" {
				sub = w
			}
		}
	}
	if verb.maxArgs > 0 && n > verb.maxArgs {
		return false
	}
	return verb.subs == nil || verb.subs[sub]
}

// atriumWords splits a command on blanks, with a quoted word kept whole. A quote that does not close, or one inside a
// word, is not a word this list reads.
func atriumWords(command string) ([]string, bool) {
	var words []string
	for rest := strings.TrimSpace(command); rest != ""; rest = strings.TrimLeft(rest, " \t") {
		if q := rest[0]; q == '"' || q == '\'' {
			end := strings.IndexByte(rest[1:], q)
			if end < 0 || (len(rest) > end+2 && rest[end+2] != ' ' && rest[end+2] != '\t') {
				return nil, false
			}
			words = append(words, rest[1:end+1])
			rest = rest[end+2:]
			continue
		}
		end := strings.IndexAny(rest, " \t")
		if end < 0 {
			end = len(rest)
		}
		if strings.ContainsAny(rest[:end], `"'`) {
			return nil, false
		}
		words = append(words, rest[:end])
		rest = rest[end:]
	}
	return words, true
}

func isAtriumExe(w string) bool {
	w = strings.ToLower(w)
	if i := strings.LastIndexAny(w, `/\`); i >= 0 {
		w = w[i+1:]
	}
	return strings.TrimSuffix(w, ".exe") == "atrium"
}
