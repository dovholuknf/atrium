package small

import (
	"sort"
	"strings"
	"sync"
)

// KeyedMutex serializes work that shares a key. A launch holds it from the check that no runner is live on a card to
// the spawn, so two callers cannot both start a runner on one conversation.
//
// A mutex is created on first use and kept. The keys are card ids and resume ids, a bounded set.
type KeyedMutex struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func NewKeyedMutex() *KeyedMutex {
	return &KeyedMutex{locks: map[string]*sync.Mutex{}}
}

// get returns the mutex for a key, making it on first use.
func (k *KeyedMutex) get(key string) *sync.Mutex {
	k.mu.Lock()
	defer k.mu.Unlock()
	m := k.locks[key]
	if m == nil {
		m = &sync.Mutex{}
		k.locks[key] = m
	}
	return m
}

// Lock takes every key's mutex and returns the release. The keys are sorted and deduped, so two callers asking for the
// same two keys cannot deadlock. An empty set is a valid no-op.
func (k *KeyedMutex) Lock(keys ...string) func() {
	seen := map[string]bool{}
	uniq := make([]string, 0, len(keys))
	for _, key := range keys {
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		uniq = append(uniq, key)
	}
	sort.Strings(uniq)

	held := make([]*sync.Mutex, 0, len(uniq))
	for _, key := range uniq {
		m := k.get(key)
		m.Lock()
		held = append(held, m)
	}
	return func() {
		for i := len(held) - 1; i >= 0; i-- {
			held[i].Unlock()
		}
	}
}

// TryLock takes every key's mutex without waiting, or none of them and false.
func (k *KeyedMutex) TryLock(keys ...string) (func(), bool) {
	seen := map[string]bool{}
	uniq := make([]string, 0, len(keys))
	for _, key := range keys {
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		uniq = append(uniq, key)
	}
	sort.Strings(uniq)
	held := make([]*sync.Mutex, 0, len(uniq))
	release := func() {
		for i := len(held) - 1; i >= 0; i-- {
			held[i].Unlock()
		}
	}
	for _, key := range uniq {
		m := k.get(key)
		if !m.TryLock() {
			release()
			return nil, false
		}
		held = append(held, m)
	}
	return release, true
}

// LaunchTaskKey and LaunchResumeKey namespace the two kinds of key so a card id
// and a resume id that happen to be the same string cannot collide on one lock.
func LaunchTaskKey(taskID string) string   { return "task:" + taskID }
func LaunchResumeKey(resume string) string { return "resume:" + resume }

// LaunchKeys is the set of locks a launch or restart must hold across its
// check-then-spawn region: the card it lands on, and the conversation it
// resumes. Either may be empty, which drops out of the set.
func LaunchKeys(taskID, resume string) []string {
	var keys []string
	if id := strings.TrimSpace(taskID); id != "" {
		keys = append(keys, LaunchTaskKey(id))
	}
	if r := strings.TrimSpace(resume); r != "" {
		keys = append(keys, LaunchResumeKey(r))
	}
	return keys
}

// HeldKey is the first key, in sorted order so it does not change between looks, whose mutex is held now, or "".
func (k *KeyedMutex) HeldKey() string {
	if k == nil {
		return ""
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	keys := make([]string, 0, len(k.locks))
	for key := range k.locks {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		m := k.locks[key]
		if !m.TryLock() {
			return key
		}
		m.Unlock()
	}
	return ""
}
