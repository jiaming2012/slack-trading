package telemetry

import (
	"context"

	log "github.com/sirupsen/logrus"
)

// ErrorCountHook increments the error counter for error-level log entries.
// Per ADR-0005, log contents are not stored — the count feeds the error-rate
// alert rule and nothing else.
type ErrorCountHook struct{}

func (ErrorCountHook) Levels() []log.Level {
	return []log.Level{log.PanicLevel, log.FatalLevel, log.ErrorLevel}
}

func (ErrorCountHook) Fire(entry *log.Entry) error {
	ErrorsLogged.Add(context.Background(), 1, Attrs{"level": entry.Level.String()})
	return nil
}
