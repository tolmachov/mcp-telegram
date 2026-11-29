// Package logging builds the process slog handler. In JSON mode it emits the
// GCP structured-logging shape (severity/timestamp/message, GCP severity
// values, and Error-Reporting fields on errors) so mcp-telegram logs read
// consistently alongside other services in the same Cloud project; in text
// mode it is the plain human-readable handler used for stdio/local runs.
//
// The MCP SDK accepts only a *slog.Logger, so this is a slog handler rather
// than a port of the org's zerolog helper — the field conventions are matched
// deliberately (see the GCP field constants below), not the implementation.
package logging

import (
	"context"
	"io"
	"log/slog"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// Format is a validated log output format accepted by NewHandler and --log-format.
type Format string

// Log format names accepted by NewHandler and the --log-format flag.
const (
	FormatJSON Format = "json"
	FormatText Format = "text"
)

// ParseFormat maps a format name to a Format. An empty name yields "" so the
// caller can apply its transport-specific default; any other unrecognised value
// returns an error instead of silently falling back to text.
func ParseFormat(name string) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "":
		return "", nil
	case string(FormatJSON):
		return FormatJSON, nil
	case string(FormatText):
		return FormatText, nil
	default:
		return "", &formatError{name}
	}
}

type formatError struct{ name string }

func (e *formatError) Error() string {
	return "unknown log format: " + strconv.Quote(e.name) + " (expected json or text)"
}

// GCP structured-logging field names. Cloud Logging maps these special keys
// into the LogEntry (severity, timestamp) and Error Reporting groups errors
// carrying the reported-error @type. Mirrors the org's pkg/log/fields.go.
const (
	fieldTime           = "timestamp"
	fieldSeverity       = "severity"
	fieldMessage        = "message"
	fieldServiceContext = "serviceContext"
	fieldSourceLocation = "logging.googleapis.com/sourceLocation"
	fieldType           = "@type"

	// reportedErrorType flags a log entry as a ReportedErrorEvent so it shows
	// up in GCP Error Reporting. GCP additionally requires a sourceLocation.
	reportedErrorType = "type.googleapis.com/google.devtools.clouderrorreporting.v1beta1.ReportedErrorEvent"
)

// ParseLevel maps a level name to a slog.Level, defaulting to Info for the
// empty string and reporting an error for anything unrecognised.
func ParseLevel(name string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		var zero slog.Level
		return zero, &parseError{name}
	}
}

type parseError struct{ name string }

func (e *parseError) Error() string { return "unknown log level: " + strconv.Quote(e.name) }

// NewHandler builds the slog handler for the given format. service/version are
// attached to every JSON record as serviceContext so Error Reporting can group
// by service; they are ignored in text mode.
func NewHandler(w io.Writer, format Format, level slog.Leveler, service, version string) slog.Handler {
	if format == FormatJSON {
		base := slog.NewJSONHandler(w, &slog.HandlerOptions{
			Level:       level,
			ReplaceAttr: gcpReplaceAttr,
		})
		return &gcpHandler{
			root: base.WithAttrs([]slog.Attr{
				slog.Group(fieldServiceContext,
					slog.String("service", service),
					slog.String("version", version),
				),
			}),
		}
	}
	return slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})
}

// gcpReplaceAttr renames the built-in top-level slog keys to the GCP special
// keys and maps slog levels to GCP severity strings. Nested group attributes
// are left untouched.
func gcpReplaceAttr(groups []string, a slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return a
	}
	switch a.Key {
	case slog.TimeKey:
		a.Key = fieldTime
	case slog.MessageKey:
		a.Key = fieldMessage
	case slog.LevelKey:
		a.Key = fieldSeverity
		if lvl, ok := a.Value.Any().(slog.Level); ok {
			a.Value = slog.StringValue(gcpSeverity(lvl))
		}
	}
	return a
}

// gcpSeverity maps a slog level to the closest GCP severity value.
func gcpSeverity(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return "ERROR"
	case l >= slog.LevelWarn:
		return "WARNING"
	case l >= slog.LevelInfo:
		return "INFO"
	default:
		return "DEBUG"
	}
}

// groupFrame captures one WithGroup level together with the WithAttrs added
// while that group was the innermost active group, so nested WithGroup calls
// never shift earlier attributes into deeper groups.
type groupFrame struct {
	name  string
	attrs []slog.Attr
}

// gcpHandler wraps the JSON handler so serviceContext (pre-attached on root)
// and, for error-level records, the Error-Reporting @type plus sourceLocation
// always land at the JSON root — even when callers use WithGroup.
type gcpHandler struct {
	root   slog.Handler
	groups []groupFrame
}

func (h *gcpHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.root.Enabled(ctx, level)
}

func (h *gcpHandler) Handle(ctx context.Context, r slog.Record) error {
	out := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	if r.Level >= slog.LevelError {
		out.AddAttrs(slog.String(fieldType, reportedErrorType))
		if loc := sourceLocation(r.PC); loc.file != "" {
			out.AddAttrs(slog.Group(fieldSourceLocation,
				slog.String("file", loc.file),
				slog.Int("line", loc.line),
				slog.String("function", loc.function),
			))
		}
	}
	if len(h.groups) == 0 {
		r.Attrs(func(a slog.Attr) bool {
			out.AddAttrs(a)
			return true
		})
	} else {
		var recordAttrs []any
		r.Attrs(func(a slog.Attr) bool {
			recordAttrs = append(recordAttrs, a)
			return true
		})
		var nested *slog.Attr
		for i := len(h.groups) - 1; i >= 0; i-- {
			frame := h.groups[i]
			items := make([]any, 0, len(frame.attrs)+len(recordAttrs)+1)
			for _, a := range frame.attrs {
				items = append(items, a)
			}
			if i == len(h.groups)-1 {
				items = append(items, recordAttrs...)
			} else if nested != nil {
				items = append(items, *nested)
			}
			if len(items) > 0 {
				g := slog.Group(frame.name, items...)
				nested = &g
			} else {
				nested = nil
			}
		}
		if nested != nil {
			out.AddAttrs(*nested)
		}
	}
	//nolint:wrapcheck // pass the underlying handler's error through unchanged.
	return h.root.Handle(ctx, out)
}

func (h *gcpHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	if len(h.groups) == 0 {
		return &gcpHandler{root: h.root.WithAttrs(attrs)}
	}
	groups := slices.Clone(h.groups)
	last := len(groups) - 1
	groups[last].attrs = append(slices.Clip(groups[last].attrs), attrs...)
	return &gcpHandler{
		root:   h.root,
		groups: groups,
	}
}

func (h *gcpHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &gcpHandler{
		root:   h.root,
		groups: append(slices.Clip(h.groups), groupFrame{name: name}),
	}
}

type srcLoc struct {
	file     string
	line     int
	function string
}

// sourceLocation resolves the call site recorded on the slog.Record so Error
// Reporting can point at the emitting code. The file is trimmed to its base
// name and the function to its final path segment, matching the org convention.
func sourceLocation(pc uintptr) srcLoc {
	if pc == 0 {
		return srcLoc{}
	}
	fs := runtime.CallersFrames([]uintptr{pc})
	f, _ := fs.Next()
	if f.File == "" {
		return srcLoc{}
	}
	fn := f.Function
	if i := strings.LastIndex(fn, "."); i >= 0 {
		fn = fn[i+1:]
	}
	return srcLoc{file: path.Base(f.File), line: f.Line, function: fn}
}
