package cli

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dovholuknf/atrium/internal/link/conn"
)

// The binaries a hub can hand out, one per platform: its own, and any named for a platform in a builds directory.

// buildsIn reads a directory of per-platform binaries.
func buildsIn(dir, version string) ([]conn.Build, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []conn.Build
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		goos, arch, ok := platformOf(e.Name())
		if !ok {
			log.Printf("[hub] skipping %s: a build is named atrium_<os>_<arch>", e.Name())
			continue
		}
		b, err := conn.Describe(filepath.Join(dir, e.Name()), version, goos, arch)
		if err != nil {
			log.Printf("[hub] skipping %s: %v", e.Name(), err)
			continue
		}
		out = append(out, b)
	}
	return out, nil
}

// platformOf reads `atrium_linux_amd64` or `atrium_windows_amd64.exe`, and the older `atrium2_` names.
func platformOf(name string) (goos, arch string, ok bool) {
	name = strings.TrimSuffix(name, ".exe")
	parts := strings.Split(name, "_")
	if len(parts) != 3 || (parts[0] != "atrium" && parts[0] != "atrium2") || parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// hubBuilds is everything this hub can offer: the directory it was pointed at,
// plus its own binary for any platform that directory did not cover.
func hubBuilds(dir, version string) []conn.Build {
	var out []conn.Build
	if strings.TrimSpace(dir) != "" {
		got, err := buildsIn(dir, version)
		if err != nil {
			log.Printf("[hub] cannot read %s, so only this machine's build is offered: %v", dir, err)
		}
		out = got
	}
	for _, b := range out {
		if b.OS == runtime.GOOS && b.Arch == runtime.GOARCH {
			// The directory has one for this platform already, and a release
			// somebody put there beats whatever happens to be running.
			return out
		}
	}
	self, err := conn.Offered(version)
	if err != nil {
		log.Printf("[hub] cannot describe this binary, so rooms like this one are offered nothing: %v", err)
		return out
	}
	return append(out, self)
}

// saysWhatItHas is the startup line, because "upgrades are configured" is a
// thing to be able to see rather than infer from a room's behaviour later.
func saysWhatItHas(builds []conn.Build) string {
	if len(builds) == 0 {
		return ""
	}
	names := make([]string, 0, len(builds))
	for _, b := range builds {
		names = append(names, fmt.Sprintf("%s/%s", b.OS, b.Arch))
	}
	return strings.Join(names, ", ")
}
