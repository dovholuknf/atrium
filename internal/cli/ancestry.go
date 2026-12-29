package cli

// Shared by every ancestry_*.go, so the list of runners and the bound on the
// walk cannot drift between platforms.

// runnerNames are the process names a runner session runs under, without an extension. opencode runs its hooks inside
// its own process, so without it the walk goes past to whatever started the room.
var runnerNames = map[string]bool{"claude": true, "node": true, "opencode": true}

// maxHops bounds the walk. A hook is two or three processes below its runner,
// and a bound means a corrupt or cyclic parent chain cannot spin here.
const maxHops = 6
