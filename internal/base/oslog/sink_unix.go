//go:build !windows

package oslog

import (
	"log/slog"
	"log/syslog"
)

type sysSink struct{ w *syslog.Writer }

func (s sysSink) log(l slog.Level, msg string) error {
	switch {
	case l >= slog.LevelError:
		return s.w.Err(msg)
	case l >= slog.LevelWarn:
		return s.w.Warning(msg)
	case l < slog.LevelInfo:
		return s.w.Debug(msg)
	}
	return s.w.Info(msg)
}

func (s sysSink) Close() error { return s.w.Close() }

// openSink is journald on Linux, which reads /dev/log, and the unified log on macOS, which takes syslog. Go reaches
// os_log, and so a subsystem, only through cgo, and releases build with CGO_ENABLED=0.
func openSink() sink {
	w, err := syslog.New(syslog.LOG_INFO|syslog.LOG_DAEMON, "atrium")
	if err != nil {
		return nil
	}
	return sysSink{w}
}
