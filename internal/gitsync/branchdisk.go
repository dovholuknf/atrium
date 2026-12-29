package gitsync

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/dovholuknf/atrium/internal/base/text"
)

// A BRANCH PASS OUTLIVES A RESTART. What a pass learned of main and of each branch commit is kept in
// `<hub dir>/git-branches/<hash of the name>.json`, keyed by main's tip and each branch's tip, so a hub start reads only
// what moved while it was down and not every commit of main. A commit never changes, so a kept fact is never stale, and
// a kept own list or rule 3 answer is used only while main is still at the tip it was read against.

const branchDiskDir = "git-branches"

type branchDisk struct {
	Repo    string               `json:"repo"`
	MainTip string               `json:"main_tip"`
	PIDs    []string             `json:"pids"`
	Subj    map[string][]string  `json:"subj"`
	Facts   map[string]diskFacts `json:"facts"`
	Own     map[string][]string  `json:"own"`
	Added   map[string][]string  `json:"added"`
	Sig     string               `json:"sig"`
	Last    RepoBranches         `json:"last"`
}

type diskFacts struct {
	PID     string   `json:"p,omitempty"`
	Subject string   `json:"s"`
	Files   []string `json:"f,omitempty"`
}

func (s *Store) branchDiskPath(name string) string {
	if s.h.Dir == "" {
		return ""
	}
	f := fnv.New64a()
	_, _ = f.Write([]byte(canonical(name)))
	return filepath.Join(s.h.Dir, branchDiskDir, fmt.Sprintf("%016x.json", f.Sum64()))
}

// branchPrint is a hash of the repository's ref files, read with no git. 0 when the hub does not hold it.
func (s *Store) branchPrint(name string) uint64 {
	dir, err := s.bareFor(name)
	if err != nil || dir == "" {
		return 0
	}
	f := fnv.New64a()
	refFilesPrint(f, dir)
	return f.Sum64()
}

// branchStateOf is the state the passes of name share, read from the disk the first time it is asked for.
func (s *Store) branchStateOf(name string) *branchState {
	c := &s.branches
	c.mu.Lock()
	defer c.mu.Unlock()
	if st := c.st[name]; st != nil {
		return st
	}
	if c.st == nil {
		c.st = map[string]*branchState{}
	}
	st := &branchState{}
	s.loadBranchState(name, st)
	c.st[name] = st
	return st
}

func (s *Store) loadBranchState(name string, st *branchState) {
	path := s.branchDiskPath(name)
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var d branchDisk
	if json.Unmarshal(b, &d) != nil || d.Repo != canonical(name) || d.MainTip == "" {
		return
	}
	st.mainTip, st.sig, st.last, st.own, st.added = d.MainTip, d.Sig, d.Last, d.Own, d.Added
	st.mainPIDs = make(map[string]bool, len(d.PIDs))
	for _, p := range d.PIDs {
		st.mainPIDs[p] = true
	}
	st.mainSubj = make(map[string]map[string]bool, len(d.Subj))
	for subj, keys := range d.Subj {
		st.mainSubj[subj] = make(map[string]bool, len(keys))
		for _, k := range keys {
			st.mainSubj[subj][k] = true
		}
	}
	st.facts = make(map[string]commitFacts, len(d.Facts))
	for c, f := range d.Facts {
		st.facts[c] = commitFacts{pid: f.PID, subject: f.Subject, files: f.Files, key: strings.Join(f.Files, "\x00")}
	}
}

// saveBranchState writes the state when a pass changed it. A failed write costs only the git a restart then asks.
func (s *Store) saveBranchState(name string, st *branchState) {
	path := s.branchDiskPath(name)
	if path == "" || !st.dirty || st.mainTip == "" {
		return
	}
	d := branchDisk{Repo: canonical(name), MainTip: st.mainTip, Subj: make(map[string][]string, len(st.mainSubj)),
		Facts: make(map[string]diskFacts, len(st.facts)), Own: st.own, Added: st.added, Sig: st.sig, Last: st.last}
	for p := range st.mainPIDs {
		d.PIDs = append(d.PIDs, p)
	}
	for subj, keys := range st.mainSubj {
		for k := range keys {
			d.Subj[subj] = append(d.Subj[subj], k)
		}
	}
	for c, f := range st.facts {
		d.Facts[c] = diskFacts{PID: f.pid, Subject: f.subject, Files: f.files}
	}
	b, err := json.Marshal(d)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o755)
	}
	if err == nil {
		err = writeHeld(path, b)
	}
	if err != nil {
		log.Printf("[hub] could not keep the branch pass of %s: %v", text.LogLine(name), err)
		return
	}
	st.dirty = false
}
