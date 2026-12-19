package runnersetup

import "github.com/dovholuknf/atrium/internal/base/packlayout"

// PackLayout is packlayout.Layout, which lives in base so the room spec can name it.
type PackLayout = packlayout.Layout

// PackLayoutFor is the layout of a runner's pack, and false for a runner with no pack adapter. Only env's Home and its variables
// are read, never the disk.
func PackLayoutFor(id string, env Env) (PackLayout, bool) {
	return packlayout.For(id, env.Home, env.lookup)
}
