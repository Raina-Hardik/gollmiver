package gollmiver

import (
	"context"
	"log/slog"
)

// Quirk is a named rule that adapts requests to a provider's habits, e.g.
// "this model rejects temperature". The matrix assigns quirks to models by
// name.
//
// A quirk returns the changes it made. Gollmiver stamps each change with
// the quirk's name and records it in the Wire report.
type Quirk struct {
	Name string

	// Fallback makes Before run only when Config.Fallback is on. Use it
	// for quirks that supply a value the caller left unset, like a
	// required max_tokens.
	Fallback bool

	// Before adjusts a request before it is sent.
	Before func(req *Request, spec ModelSpec) []Adjustment

	// Recover adjusts a request the provider rejected, so it can be sent
	// again. It runs only when Config.Fallback is on. Returning no
	// adjustments means it cannot help.
	Recover func(req *Request, spec ModelSpec, rejected *Error) []Adjustment
}

var quirks = newRegistry[Quirk]("quirk")

// RegisterQuirk makes a quirk available to the matrix. It panics if the
// name is empty or taken, or the quirk has neither Before nor Recover.
func RegisterQuirk(q Quirk) {
	if q.Before == nil && q.Recover == nil {
		panic("gollmiver: quirk " + q.Name + " has neither Before nor Recover")
	}
	quirks.register(q.Name, q)
}

// Quirks returns the registered quirk names, sorted.
func Quirks() []string { return quirks.names() }

// ApplyQuirks runs the Before hook of each quirk in spec on req. Drivers
// call it before building the request body. Fallback quirks run only when
// fallback is on, and log a warning for each change.
func ApplyQuirks(req *Request, spec ModelSpec, fallback bool, log *slog.Logger) []Adjustment {
	var out []Adjustment
	for _, name := range spec.Quirks {
		q, _ := quirks.get(name)
		if q.Before == nil || (q.Fallback && !fallback) {
			continue
		}
		adj := stamp(q.Name, q.Before(req, spec))
		if q.Fallback {
			warn(log, adj)
		}
		out = append(out, adj...)
	}
	return out
}

// RecoverQuirks asks each quirk in spec to fix a rejected request. Drivers
// call it after a rejection when fallback is on, and resend the request if
// any adjustments come back. Each change logs a warning.
func RecoverQuirks(req *Request, spec ModelSpec, rejected *Error, log *slog.Logger) []Adjustment {
	var out []Adjustment
	for _, name := range spec.Quirks {
		q, _ := quirks.get(name)
		if q.Recover == nil {
			continue
		}
		adj := stamp(q.Name, q.Recover(req, spec, rejected))
		warn(log, adj)
		out = append(out, adj...)
	}
	return out
}

func stamp(name string, adj []Adjustment) []Adjustment {
	for i := range adj {
		adj[i].Quirk = name
	}
	return adj
}

// warn logs each adjustment. A nil logger means slog.Default(), so
// warnings are never lost by accident.
func warn(log *slog.Logger, adj []Adjustment) {
	if log == nil {
		log = slog.Default()
	}
	for _, a := range adj {
		log.LogAttrs(context.Background(), slog.LevelWarn, "gollmiver: fallback changed the request",
			slog.String("quirk", a.Quirk),
			slog.String("param", a.Param),
			slog.Any("from", a.From),
			slog.Any("to", a.To),
			slog.String("reason", a.Reason),
		)
	}
}
