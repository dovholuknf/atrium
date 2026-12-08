//go:build windows

package oslog

import (
	"log/slog"

	"golang.org/x/sys/windows/svc/eventlog"
)

type eventSink struct{ l *eventlog.Log }

func (e eventSink) log(l slog.Level, msg string) error {
	switch {
	case l >= slog.LevelError:
		return e.l.Error(1, msg)
	case l >= slog.LevelWarn:
		return e.l.Warning(1, msg)
	}
	return e.l.Info(1, msg)
}
func (e eventSink) Close() error { return e.l.Close() }

// openSink is the Application log under source "atrium". Registering the source needs admin: without it, the file
// still has everything.
func openSink() sink {
	_ = eventlog.InstallAsEventCreate("atrium", eventlog.Info|eventlog.Warning|eventlog.Error)
	l, err := eventlog.Open("atrium")
	if err != nil {
		return nil
	}
	return eventSink{l}
}
