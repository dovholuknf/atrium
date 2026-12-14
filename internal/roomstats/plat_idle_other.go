//go:build !darwin

package roomstats

// loadIdle has nothing to offer here: the platforms with tick counters use those.
func loadIdle() (float64, bool) { return 0, false }

// StopCPUSampler is nothing here: only macOS keeps a process running to read the CPU.
func StopCPUSampler() {}
