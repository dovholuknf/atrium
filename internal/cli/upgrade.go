package cli

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/dovholuknf/atrium/internal/link/conn"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

// Installing a build a room took from its hub: put the verified file where the running one is, and stop, so whatever
// starts this room starts the new one. See internal/link/upgrade.go.

// installUpgrade puts the fetched binary in place of the running one.
func installUpgrade(path string, o wire.Offer) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		return err
	}
	if filepath.Dir(path) != filepath.Dir(self) {
		// A rename across volumes is a copy, which can fail with the old binary already moved aside.
		return fmt.Errorf("the download landed in %s and the binary is in %s",
			filepath.Dir(path), filepath.Dir(self))
	}

	dir := filepath.Dir(self)
	base := strings.TrimSuffix(filepath.Base(self), exeSuffix())
	aside := filepath.Join(dir, base+".old"+exeSuffix())

	// On Windows an open file cannot be deleted, and then the rename below is refused with the old binary untouched, so
	// say why.
	if err := os.Remove(aside); err != nil && !os.IsNotExist(err) {
		log.Printf("[link] %s is still there and could not be removed: %v", aside, err)
		log.Printf("[link] something is probably still running it. this upgrade will not go in")
	}
	if err := os.Rename(self, aside); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(path, self); err != nil {
		// Put it back, or nothing is left at that name.
		_ = os.Rename(aside, self)
		return err
	}
	log.Printf("[link] installed %s at %s. the previous one is %s",
		o.Version, self, filepath.Base(aside))
	log.Printf("[link] stopping so it can be started again on the new binary")

	// Not os.Exit: the wind-down has to close the agents, terminals and database.
	if serviceRestart != nil {
		serviceRestart()
	}
	askToStop()
	return nil
}

// acceptUpgrades is the operator's standing answer, set by `--accept-upgrades`. Off by default, and the hub cannot turn
// it on.
var acceptUpgrades bool

// selfSHA is what this binary hashes to, so a room can recognise an offer of the program it runs. Empty turns the check
// off, which costs only a pointless fetch.
func selfSHA(version string) string {
	b, err := conn.Offered(version)
	if err != nil {
		log.Printf("[link] cannot hash this binary, so an offer of it looks new: %v", err)
		return ""
	}
	return b.SHA256
}

// selfDir is where the running binary lives, which is where a download has to
// land for the swap to be a rename rather than a copy.
func selfDir() string {
	self, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	return filepath.Dir(self)
}
