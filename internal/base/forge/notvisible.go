package forge

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// NotVisible is true when err is the forge saying it has no such repository. GitHub answers that, not a 403, for a
// private repository the login cannot see, so it is read as "this login cannot see it".
func NotVisible(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	for _, s := range []string{"could not resolve to a repository", "repository not found"} {
		if strings.Contains(low, s) {
			return true
		}
	}
	return strings.Contains(low, "http 404") && repoItself.MatchString(low)
}

// repoItself is a REST path naming only a repository. A 404 on repos/o/r/pulls/9 is a missing pull request on a
// repository the login can see.
var repoItself = regexp.MustCompile(`(^|[\s/])repos/[^/\s:()]+/[^/\s:()]+([\s:)]|$)`)

// NotVisibleRepo is NotVisible for a link that names its repository. A row with no org and repo has none to explain.
func NotVisibleRepo(err error, vars map[string]string) bool {
	return vars["org"] != "" && vars["repo"] != "" && NotVisible(err)
}

// NotVisibleSay is the sentence for a NotVisible fetch. login is the forge login, "" when it could not be read, and
// where is the room or "the hub" whose gh ran the fetch.
func NotVisibleSay(org, repo, login, where string) string {
	who := "the login gh uses on " + where
	if login != "" {
		who = login + ", " + who
	}
	return fmt.Sprintf("%s/%s is private or does not exist for %s. give that login's token access to the "+
		"repository, or open the link from a room whose login can see it", org, repo, who)
}

// Logins is each host's forge login, read once and kept, so explaining a NotVisible fetch spawns nothing per paste.
type Logins struct {
	mu  sync.Mutex
	got map[string]string
}

// Of is host's login, "" when the forge has none to say or the read failed. Only a login is kept, so a failed read is
// tried again, and the read runs outside the lock so one slow host holds no other.
func (l *Logins) Of(ctx context.Context, host string, pick func(host string) (Forge, error)) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		host = "github.com"
	}
	l.mu.Lock()
	v := l.got[host]
	l.mu.Unlock()
	if v != "" {
		return v
	}
	login := ""
	if f, err := pick(host); err == nil {
		if vr, ok := f.(ViewerReader); ok {
			login, _ = vr.Viewer(ctx, Ref{Host: host})
		}
	}
	if login == "" {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.got == nil {
		l.got = map[string]string{}
	}
	l.got[host] = login
	return login
}
