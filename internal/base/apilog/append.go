package apilog

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Append writes v as one line to path, for a short-lived process that cannot hold a file open. Past max bytes the
// file becomes path.1 first (Max when max is not positive). It never panics and a failure is dropped, because a log
// must not fail what it records.
func Append(path string, max int64, v any) {
	defer func() { _ = recover() }()
	if max <= 0 {
		max = Max
	}
	b, err := json.Marshal(v)
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() >= max {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.Write(append(b, '\n'))
}
