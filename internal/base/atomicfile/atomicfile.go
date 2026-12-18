// Package atomicfile replaces a file through a unique temp file beside it and a rename, so a reader sees the old file
// or the new one and never half of either.
package atomicfile

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Write replaces path with data at mode perm. The folder must exist.
func Write(path string, data []byte, perm os.FileMode) error {
	return WriteFrom(path, bytes.NewReader(data), perm)
}

// WriteFrom is Write with the bytes read from r, for a body too big to hold in memory.
func WriteFrom(path string, r io.Reader, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, perm)
	}
	if err == nil {
		err = renameRetrying(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// renameRetrying retries a refusal because Windows denies a replace while another process has the target open
// without delete sharing, which a reader of the file does for a moment.
func renameRetrying(tmp, target string) error {
	var err error
	for i := 0; i < 10; i++ {
		if err = os.Rename(tmp, target); err == nil {
			return nil
		}
		time.Sleep(time.Duration(i+1) * 20 * time.Millisecond)
	}
	return err
}
