// Package plog writes slog records in the JSON shape go-plugin (and so
// Terraform) parses from a provider's stderr. Plain text lines are logged
// by Terraform at DEBUG whatever their content; these lines keep their
// level, so INFO messages appear with TF_LOG_PROVIDER=INFO.
package plog

import (
	"io"
	"log/slog"
)

// TimestampLayout is the layout go-plugin expects for "@timestamp".
const TimestampLayout = "2006-01-02T15:04:05.000000Z07:00"

// New returns a JSON handler writing hclog-compatible records to w.
func New(w io.Writer, level slog.Leveler) slog.Handler {
	return slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) > 0 {
				return a
			}
			switch a.Key {
			case slog.TimeKey:
				return slog.String("@timestamp", a.Value.Time().Format(TimestampLayout))
			case slog.LevelKey:
				return slog.String("@level", hclogLevel(a.Value.Any()))
			case slog.MessageKey:
				return slog.String("@message", a.Value.String())
			}
			return a
		},
	})
}

func hclogLevel(v any) string {
	l, ok := v.(slog.Level)
	if !ok {
		return "info"
	}
	switch {
	case l < slog.LevelInfo:
		return "debug"
	case l < slog.LevelWarn:
		return "info"
	case l < slog.LevelError:
		return "warn"
	}
	return "error"
}
