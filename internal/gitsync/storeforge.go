package gitsync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dovholuknf/atrium/internal/base/gitexec"
	"github.com/dovholuknf/atrium/internal/base/text"
)

// A forge's branch in the hub's store, fetched when a card asks for it. See docs/fabric/hub-forge-design.md 3.5.
//
// A BRANCH NEITHER THE STORE NOR A ROOM HAS is fetched from the repository's forge (the URL the main seed reads) into
// `refs/forge/<branch>`, a namespace of its own. Never refs/heads: a room's pushed work and main are never written over,
// and a room may still push a branch of the same name, which then wins. The store's fetch route advertises the forge's
// copy under `refs/heads/<branch>` as well, when no pushed branch of that name is there (forgeAdvert), so
// `git fetch hub <branch>` just works, and `git fetch hub forge/<branch>` always names the forge's copy.
//
// MAIN FOLLOWS ITS FORGE. The seed (store.go) fetches the forge's default branch into main once, and main went stale
// behind it: a card fetched tlsuv's main 18 commits behind GitHub's. So on the same refresh the forge's default branch
// (its HEAD, whatever the seed took) is fetched into refs/forge/<default>, where no push can reach, and main is moved
// to it when main is the forge's. TELLING A SEEDED MAIN FROM PUSHED WORK: a room's card can never push main (3.2's
// rules, isMainRef), so pushed work on main is only ever the operator's, and the push log records every operator
// push. An adopted mirror (KindAdopted) is the operator's and is never touched. For a made repository:
//   - the forge's tip descends from main: main fast-forwards to it. Nothing anyone pushed is lost, whoever pushed it;
//   - it does not (the forge rewrote its history, or the operator pushed commits the forge lacks): main follows only
//     when the push log has no operator push of main, so main has only ever been the seed's (or a PR base's, which is
//     the forge's too). With an operator push, or no push log to ask, main is ambiguous and stays as pushed. The
//     forge's tip is then still served, as `git fetch hub forge/<default>`, from refs/forge/<default>;
//   - main is empty (a private repository the seed could not read): nothing, the operator pushes it.
// The move is update-ref with main's old value, under the repository's lock, so an operator push in flight wins. The
// default's copy is kept whatever ForgeBranchMax says, because main is read from it.
//
// WHAT TRIGGERS IT. The lookup (atrium_git_url with a branch) fetches a branch the first time. The fetch route cannot:
// a protocol v0 fetch names no branch before the hub has advertised its refs, and v2 is not spoken. So the route only
// refreshes the forge branches the store already holds and main, before it advertises them, so a colleague's new
// commits arrive. The lookup does the same refresh before it reads the store, so the main it answers is current.
//
// BOUNDED: one fetch per branch at a time (a second ask waits for the first and takes its answer), the seed's timeout
// on every fetch, forgeRefreshWait on the route's refresh, at most ForgeBranchMax branches per repository, and a refresh
// at most once per forgeFreshFor. READ-ONLY: every transfer is a fetch from the forge, and nothing is pushed to one.
//
// CREDENTIALS are the PR head fetch's (storepr.go): the forge CLI's helper for this one command (Hub.ForgeHelper), and
// none for a public repository. A private one with no helper is answered "the hub has no credential for <repo>".

// ForgeRefPrefix is where the store keeps the forge's branches.
const ForgeRefPrefix = "refs/forge/"

const (
	// ForgeBranchMax is the most forge branches the store holds for one repository.
	ForgeBranchMax = 100
	// forgeFreshFor is how long the route trusts what it last read of the forge.
	forgeFreshFor = 10 * time.Second
	// forgeRefreshWait bounds the route's refresh, so a slow forge holds up a fetch by this much at most. What the
	// store already has is served when it runs out.
	forgeRefreshWait = 20 * time.Second
)

// ErrNoForgeBranch is a forge that answered, and has no branch of that name.
var ErrNoForgeBranch = errors.New("the forge has no branch of that name")

// forgeState is the store's fetches in flight and the time of each repository's last refresh.
type forgeState struct {
	mu      sync.Mutex
	flights map[string]*forgeFlight
	at      map[string]time.Time
	// now is the clock for freshness. Nil is time.Now.
	now func() time.Time
}

func (fs *forgeState) clock() time.Time {
	if fs.now != nil {
		return fs.now()
	}
	return time.Now()
}

type forgeFlight struct {
	done chan struct{}
	sha  string
	err  error
}

// once runs f for key unless a run for it is in flight, in which case it waits for that run and answers its result.
func (fs *forgeState) once(ctx context.Context, key string, f func() (string, error)) (string, error) {
	fs.mu.Lock()
	if fl, ok := fs.flights[key]; ok {
		fs.mu.Unlock()
		select {
		case <-fl.done:
			return fl.sha, fl.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if fs.flights == nil {
		fs.flights = map[string]*forgeFlight{}
	}
	fl := &forgeFlight{done: make(chan struct{})}
	fs.flights[key] = fl
	fs.mu.Unlock()
	fl.sha, fl.err = f()
	fs.mu.Lock()
	delete(fs.flights, key)
	fs.mu.Unlock()
	close(fl.done)
	return fl.sha, fl.err
}

// due says whether a repository's forge branches were last read more than forgeFreshFor ago, and if so marks them read.
func (fs *forgeState) due(key string) bool {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if at, ok := fs.at[key]; ok && fs.clock().Sub(at) < forgeFreshFor {
		return false
	}
	if fs.at == nil {
		fs.at = map[string]time.Time{}
	}
	fs.at[key] = fs.clock()
	return true
}

// forgeBranchOK says whether a branch name may be asked of a forge: one git takes under refs/heads, that is no option.
func (s *Store) forgeBranchOK(ctx context.Context, branch string) bool {
	if branch == "" || len(branch) > 200 || strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, " \t\r\n\x00:") {
		return false
	}
	_, err := s.git(ctx, "", gitexec.CheckRefFormat{Name: headsPrefix + branch})
	return err == nil
}

// helper is the credential helper for a repository's forge, or "" for none.
func (s *Store) helper(ref Ref) string {
	if s.h.ForgeHelper == nil {
		return ""
	}
	return s.h.ForgeHelper(forgeHost(ref))
}

func (s *Store) forgeBound() time.Duration {
	if s.SeedTimeout > 0 {
		return s.SeedTimeout
	}
	return 2 * time.Minute
}

// credConfig sets helper for one command, after every configured helper is reset.
func credConfig(helper string) []string {
	if helper == "" {
		return nil
	}
	return []string{"credential.helper=", "credential.helper=" + helper}
}

// forgeHeads asks the forge for the tips of branches, by one ls-remote. A branch it does not have is not in the answer.
func (s *Store) forgeHeads(ctx context.Context, ref Ref, helper string, branches []string) (map[string]string, error) {
	ls := gitexec.LsRemote{Heads: true, Remote: s.forgeURL(ref)}
	for _, b := range branches {
		ls.Refs = append(ls.Refs, headsPrefix+b)
	}
	out, err := s.gitc(ctx, "", credConfig(helper), ls)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, b := range branches {
		want[b] = true
	}
	got := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		sha, name, ok := strings.Cut(strings.TrimSpace(l), "\t")
		b, isHead := strings.CutPrefix(name, headsPrefix)
		// ls-remote's patterns match on a tail, so only the exact names asked for are taken.
		if ok && isHead && isHex40(sha) && want[b] {
			got[b] = sha
		}
	}
	return got, nil
}

// HasForgeBranch asks the forge whether a repository the store may not hold yet has a branch. It is how the lookup
// decides to make a repository for a first ask, so a typo makes nothing.
func (s *Store) HasForgeBranch(ctx context.Context, ref Ref, branch string) (bool, error) {
	if !s.forgeBranchOK(ctx, branch) {
		return false, refuse("%s is not a branch name git will take", shown(branch))
	}
	ctx, cancel := context.WithTimeout(ctx, s.forgeBound())
	defer cancel()
	helper := s.helper(ref)
	got, err := s.forgeHeads(ctx, ref, helper, []string{branch})
	if err != nil {
		return false, s.forgeFailed(ref, helper, err)
	}
	_, ok := got[branch]
	return ok, nil
}

// FetchForgeBranch fetches one branch of a repository the store holds from its forge into refs/forge/<branch>, and
// answers its sha. A branch the store already has at the forge's tip is not fetched again. ErrNoForgeBranch is a forge
// that has no such branch, and then a copy the store held is removed. A *FetchError with Auth is a credential the hub
// does not have, or one the forge did not take.
func (s *Store) FetchForgeBranch(ctx context.Context, name, branch string) (string, error) {
	ref, err := ParseName(name)
	if err != nil {
		return "", err
	}
	if !s.forgeBranchOK(ctx, branch) {
		return "", refuse("%s is not a branch name git will take", shown(branch))
	}
	dir, ok := (&Receiver{h: s.h}).dir(ref)
	if !ok {
		return "", refuse("the store does not hold %s", ref.Name())
	}
	if markerKind(dir) == KindAdopted {
		return "", refuse("%s is a mirror the hub serves as it is, so nothing is fetched into it", ref.Name())
	}
	// ONE CARD'S CANCEL DOES NOT FAIL ANOTHER'S WAIT: the fetch runs on its own deadline.
	run := context.WithoutCancel(ctx)
	return s.forge.once(ctx, strings.ToLower(ref.Name())+"\x00"+branch, func() (string, error) {
		run, cancel := context.WithTimeout(run, s.forgeBound())
		defer cancel()
		return s.fetchForge(run, ref, dir, branch)
	})
}

func (s *Store) fetchForge(ctx context.Context, ref Ref, dir, branch string) (string, error) {
	helper := s.helper(ref)
	held, err := listRefs(ctx, s.h.runner(), dir, ForgeRefPrefix)
	if err != nil {
		return "", err
	}
	dst := ForgeRefPrefix + branch
	// THE FORGE IS ASKED FIRST, with no lock held, so a branch already at its tip costs a push nothing.
	got, err := s.forgeHeads(ctx, ref, helper, []string{branch})
	if err != nil {
		return "", s.forgeFailed(ref, helper, err)
	}
	sha, ok := got[branch]
	if !ok {
		if _, had := held[dst]; had {
			_ = s.forgeUpdate(ctx, ref, dir, helper, nil, []string{branch})
		}
		return "", ErrNoForgeBranch
	}
	if held[dst] == sha {
		return sha, nil
	}
	if _, had := held[dst]; !had {
		for r := range held {
			// NTFS keeps a loose ref as a file, so `Fix` and `fix` would be one.
			if strings.EqualFold(r, dst) {
				return "", refuse("the hub holds %s from the forge already, and a disk that ignores case would make "+
					"them one", strings.TrimPrefix(r, "refs/"))
			}
		}
		if len(held) >= ForgeBranchMax {
			return "", refuse("the hub holds %d of %s's forge branches already, which is as many as it keeps",
				len(held), ref.Name())
		}
	}
	if err := s.forgeUpdate(ctx, ref, dir, helper, []string{branch}, nil); err != nil {
		return "", err
	}
	out, err := s.git(ctx, dir, gitexec.RevParseVerify{Rev: dst + "^{commit}", Quiet: true})
	if err != nil {
		return "", &FetchError{Msg: "the fetch finished and " + dst + " is not there"}
	}
	return strings.TrimSpace(out), nil
}

// forgeUpdate fetches branches from the forge into refs/forge/, and removes the copies of gone ones, under the
// repository's lock, so no push is mid-way through moving a ref. The forge may force-push its own branches, and the
// copy follows, because refs/forge/ is nobody's work but the forge's.
func (s *Store) forgeUpdate(ctx context.Context, ref Ref, dir, helper string, fetch, gone []string) error {
	l := s.h.lock("store:" + strings.ToLower(ref.Name()))
	l.Lock()
	defer s.h.holding(l, "a forge fetch")()
	if len(fetch) > 0 {
		specs := make([]string, 0, len(fetch))
		for _, b := range fetch {
			specs = append(specs, "+"+headsPrefix+b+":"+ForgeRefPrefix+b)
		}
		config, fetchOp := prFetch(s.forgeURL(ref), helper, specs)
		if _, err := s.gitc(ctx, dir, config, fetchOp); err != nil {
			return s.forgeFailed(ref, helper, err)
		}
		s.h.audit("", "git-store-forge", ref.Name()+" "+strings.Join(fetch, " "))
	}
	for _, b := range gone {
		if _, err := s.git(ctx, dir, gitexec.DeleteRef{Ref: ForgeRefPrefix + b}); err == nil {
			s.h.audit("", "git-store-forge-gone", ref.Name()+" "+b)
		}
	}
	return nil
}

// refreshForge brings what the store holds from the forge up to the forge's tips, before the route advertises it and
// before the lookup answers: the forge branches under refs/forge/, and main (see MAIN FOLLOWS ITS FORGE above). A
// branch a room pushed under the same name is served instead, so its copy is not refreshed. It is best effort: a forge
// that cannot be asked leaves what the store has, and the fetch goes on.
func (s *Store) refreshForge(ctx context.Context, ref Ref, dir string) {
	if markerKind(dir) == KindAdopted {
		return
	}
	held, err := listRefs(ctx, s.h.runner(), dir, ForgeRefPrefix)
	if err != nil {
		return
	}
	main := s.tip(ctx, dir)
	if len(held) == 0 && main == "" {
		return
	}
	key := strings.ToLower(ref.Name()) + "\x00*"
	if !s.forge.due(key) {
		return
	}
	heads, _ := listRefs(ctx, s.h.runner(), dir, headsPrefix)
	var branches []string
	for r := range held {
		b := strings.TrimPrefix(r, ForgeRefPrefix)
		if _, pushed := heads[headsPrefix+b]; !pushed {
			branches = append(branches, b)
		}
	}
	if len(branches) == 0 && main == "" {
		return
	}
	sort.Strings(branches)
	run, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.forgeRefreshWithin())
	defer cancel()
	_, err = s.forge.once(ctx, key, func() (string, error) {
		helper := s.helper(ref)
		got, def, err := s.forgeTips(run, ref, helper, main != "", branches)
		if err != nil {
			return "", err
		}
		var fetch, gone []string
		for _, b := range branches {
			switch sha, ok := got[b]; {
			case !ok:
				gone = append(gone, b)
			case sha != held[ForgeRefPrefix+b]:
				fetch = append(fetch, b)
			}
		}
		// THE DEFAULT BRANCH is copied to refs/forge/<default> whatever a room pushed, because main is read from there.
		if def.branch != "" && !forgeClash(held, def.branch) {
			if held[ForgeRefPrefix+def.branch] != def.sha && !slices.Contains(fetch, def.branch) {
				fetch = append(fetch, def.branch)
			}
		} else {
			def = forgeDefault{}
		}
		if len(fetch) > 0 || len(gone) > 0 {
			if err := s.forgeUpdate(run, ref, dir, helper, fetch, gone); err != nil {
				return "", err
			}
		}
		if def.branch != "" {
			s.followMain(run, ref, dir, def.branch)
		}
		return "", nil
	})
	// A refresh that fails is best effort, and the route then serves what it holds: the audit says it was this.
	if err != nil {
		err = errors.New(s.scrub(err.Error()))
	}
	s.h.auditFailure("", "git-store-forge-refresh", "forge-refresh:"+key, err)
}

// forgeDefault is the forge's default branch and its tip, from the forge's HEAD.
type forgeDefault struct{ branch, sha string }

// forgeTips is forgeHeads, and with withHead the forge's default branch as well, in the same one ls-remote. A default
// branch with a name a forge branch may not have is answered as none.
func (s *Store) forgeTips(ctx context.Context, ref Ref, helper string, withHead bool,
	branches []string) (map[string]string, forgeDefault, error) {
	if !withHead {
		got, err := s.forgeHeads(ctx, ref, helper, branches)
		return got, forgeDefault{}, err
	}
	ls := gitexec.LsRemote{Symref: true, Remote: s.forgeURL(ref), Refs: []string{"HEAD"}}
	for _, b := range branches {
		ls.Refs = append(ls.Refs, headsPrefix+b)
	}
	out, err := s.gitc(ctx, "", credConfig(helper), ls)
	if err != nil {
		return nil, forgeDefault{}, err
	}
	got := map[string]string{}
	var def forgeDefault
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if m := defaultRe.FindStringSubmatch(l); m != nil {
			def.branch = strings.TrimPrefix(m[1], headsPrefix)
			continue
		}
		sha, name, ok := strings.Cut(l, "\t")
		if !ok || !isHex40(sha) {
			continue
		}
		// ls-remote's patterns match on a tail, so only the exact names asked for are taken.
		if name == "HEAD" {
			def.sha = sha
		} else if b, isHead := strings.CutPrefix(name, headsPrefix); isHead && slices.Contains(branches, b) {
			got[b] = sha
		}
	}
	if def.branch == "" || def.sha == "" || !s.forgeBranchOK(ctx, def.branch) {
		def = forgeDefault{}
	}
	return got, def, nil
}

// forgeClash says whether refs/forge/<b> and a held forge ref of another case would be one ref on NTFS.
func forgeClash(held map[string]string, b string) bool {
	dst := ForgeRefPrefix + b
	for r := range held {
		if r != dst && strings.EqualFold(r, dst) {
			return true
		}
	}
	return false
}

// followMain moves main to refs/forge/<def>, the forge's copy of its default branch, when main is the forge's: by a
// fast-forward always, and past a forge's rewrite only while the push log has no operator push of main. Otherwise main
// is pushed work and stays where it is, and the forge's copy is served as forge/<def>. The move is a compare-and-swap
// under the repository's lock, so a push that moved main in the meantime wins.
func (s *Store) followMain(ctx context.Context, ref Ref, dir, def string) {
	cur := s.tip(ctx, dir)
	out, err := s.git(ctx, dir, gitexec.RevParseVerify{Rev: ForgeRefPrefix + def + "^{commit}", Quiet: true})
	next := strings.TrimSpace(out)
	if cur == "" || err != nil || next == "" || next == cur {
		return
	}
	how := "fast-forward"
	if _, err := s.git(ctx, dir, gitexec.IsAncestor{Commit: cur, Of: next}); err != nil {
		if !s.mainIsSeed(ctx, ref, dir) {
			s.h.audit("", "git-store-forge-main-kept", fmt.Sprintf("%s main %s, forge %s", ref.Name(), text.Shorten(cur, 12), text.Shorten(next, 12)))
			return
		}
		how = "the forge rewrote it, and nobody pushed main"
	}
	l := s.h.lock("store:" + strings.ToLower(ref.Name()))
	l.Lock()
	defer s.h.holding(l, "main following the forge")()
	if _, err := s.git(ctx, dir, gitexec.UpdateRef{Message: "atrium: main follows the forge", Ref: MainRef, New: next,
		Old: cur}); err != nil {
		return
	}
	s.h.audit("", "git-store-forge-main", fmt.Sprintf("%s main %s..%s (%s)", ref.Name(), text.Shorten(cur, 12), text.Shorten(next, 12), how))
}

// mainIsSeed says whether main has only ever been the forge's: no land wrote it and the push log has no operator push
// of it. With no push log it cannot be told, and main is taken as pushed work.
func (s *Store) mainIsSeed(ctx context.Context, ref Ref, dir string) bool {
	if s.h.PushLog == nil {
		return false
	}
	if out, err := s.git(ctx, dir, gitexec.ForEachRef{Count: 1, Format: "%(refname)",
		Patterns: []string{LandRefPrefix}}); err != nil || strings.TrimSpace(out) != "" {
		return false
	}
	_, pushed, err := s.h.PushLog.LastOperatorPush(ctx, ref.Name(), MainRef)
	return err == nil && !pushed
}

// forgeFailed says what went wrong with the forge in a sentence that names the hub. A credential the forge wanted is
// Auth, and with no helper to give one it is said plainly: the hub has no credential for the repository.
func (s *Store) forgeFailed(ref Ref, helper string, err error) error {
	if errors.Is(err, ErrStopped) || errors.Is(err, context.Canceled) {
		return err
	}
	var fe *FetchError
	if errors.As(err, &fe) {
		return err
	}
	text := strings.ToLower(err.Error())
	var ge *Error
	if errors.As(err, &ge) {
		text = strings.ToLower(ge.Stderr + " " + ge.Error())
	}
	for _, w := range []string{"could not read username", "could not read password", "unable to get password", "authentication failed",
		"terminal prompts disabled", "returned error: 401", "returned error: 403", "access denied",
		"repository not found", "invalid credentials"} {
		if strings.Contains(text, w) {
			if helper == "" {
				return &FetchError{Auth: true, Msg: "the hub has no credential for " + ref.Name() +
					" (it is private, or the forge has no such repository). the operator can log the hub's forge CLI in"}
			}
			return &FetchError{Auth: true, Msg: "the hub's forge login cannot read " + ref.Name() +
				" (it is private and the login has no access, or the forge has no such repository)"}
		}
	}
	line := err.Error()
	if ge != nil && ge.First() != "" {
		line = ge.First()
	}
	return &FetchError{Msg: "the hub could not fetch from the forge for " + ref.Name() + ": " + s.scrub(line)}
}

// forgeAdvert adds, to an upload-pack ref advertisement of the store, `refs/heads/<b>` for each `refs/forge/<b>` that no
// pushed branch has the name of (without regard to case, for NTFS). git's own upload-pack serves the want, because the
// sha is the tip of refs/forge/<b>, which it advertised itself. An advertisement that does not read is left as it is.
func forgeAdvert(body []byte) []byte {
	if !bytes.Contains(body, []byte(" "+ForgeRefPrefix)) {
		return body
	}
	rest := body
	data, flush, rest, err := readPkt(rest)
	if err != nil || flush || !strings.HasPrefix(string(data), "# service=git-upload-pack") {
		return body
	}
	if _, flush, rest, err = readPkt(rest); err != nil || !flush {
		return body
	}
	heads := map[string]bool{}
	type forged struct{ sha, branch string }
	var forges []forged
	for {
		if len(rest) == 0 {
			return body
		}
		data, flush, next, err := readPkt(rest)
		if err != nil {
			return body
		}
		if flush {
			break
		}
		rest = next
		line := strings.TrimSuffix(string(data), "\n")
		if i := strings.IndexByte(line, 0); i >= 0 {
			line = line[:i]
		}
		sha, name, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		if b, ok := strings.CutPrefix(name, headsPrefix); ok {
			heads[strings.ToLower(b)] = true
		}
		if b, ok := strings.CutPrefix(name, ForgeRefPrefix); ok && isHex40(sha) && b != "" {
			forges = append(forges, forged{sha, b})
		}
	}
	at := len(body) - len(rest)
	var add bytes.Buffer
	for _, f := range forges {
		if !heads[strings.ToLower(f.branch)] {
			heads[strings.ToLower(f.branch)] = true
			add.Write(pktLine(fmt.Sprintf("%s %s%s\n", f.sha, headsPrefix, f.branch)))
		}
	}
	if add.Len() == 0 {
		return body
	}
	out := make([]byte, 0, len(body)+add.Len())
	out = append(out, body[:at]...)
	out = append(out, add.Bytes()...)
	return append(out, body[at:]...)
}
