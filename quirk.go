package gollmiver

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
)

// Quirk is a named rule that adapts requests to a provider's habits, e.g.
// "this model rejects temperature". The matrix assigns quirks to models by
// name.
//
// A quirk returns the changes it made. Gollmiver stamps each change with
// the quirk's name and records it in the Wire report.
type Quirk struct {
	Name string

	// Fallback marks a quirk that changes what the caller asked for:
	// dropping or changing a value they set, or filling one they left
	// unset. With Config.Fallback on, its changes are applied and logged as
	// warnings. With it off, a change it would make fails the call before
	// anything is sent: ErrMissingParam for a filled-in value,
	// ErrUnsupported otherwise.
	//
	// Leave it false only for changes that keep the caller's meaning, like
	// renaming a field.
	Fallback bool

	// Before adjusts a request before it is sent. It must replace fields,
	// not mutate what they point to, because it may run on a copy.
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
// call it before building the request body. See Quirk.Fallback for how
// fallback changes what it does. On error, req is unchanged by the failing
// quirk and the returned adjustments are those already applied.
func ApplyQuirks(req *Request, spec ModelSpec, fallback bool, log *slog.Logger) ([]Adjustment, error) {
	var out []Adjustment
	for _, name := range spec.Quirks {
		q, _ := quirks.get(name)
		if q.Before == nil {
			continue
		}
		if q.Fallback && !fallback {
			trial := *req
			if adj := q.Before(&trial, spec); len(adj) > 0 {
				return out, refuse(q.Name, adj[0])
			}
			continue
		}
		adj := stamp(q.Name, q.Before(req, spec))
		if q.Fallback {
			warn(log, adj)
		}
		out = append(out, adj...)
	}
	return out, nil
}

// refuse turns the change a fallback quirk would make into an error.
func refuse(quirk string, a Adjustment) error {
	kind := ErrUnsupported
	if a.From == nil {
		kind = ErrMissingParam
	}
	return fmt.Errorf("%w: %s: %s (quirk %s; enable fallback to let gollmiver adjust it)", kind, a.Param, a.Reason, quirk)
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

// CheckEffort enforces spec.ReasoningEfforts. An effort the model does not
// accept fails with ErrUnsupported, or, with fallback on, is dropped with a
// warning so the provider's default applies. Drivers call it after
// ApplyQuirks.
func CheckEffort(req *Request, spec ModelSpec, fallback bool, log *slog.Logger) ([]Adjustment, error) {
	r := req.Reasoning
	if r == nil || r.Effort == "" || len(spec.ReasoningEfforts) == 0 || slices.Contains(spec.ReasoningEfforts, r.Effort) {
		return nil, nil
	}
	adj := Adjustment{Quirk: "reasoning-efforts", Param: "reasoning_effort", From: r.Effort,
		Reason: fmt.Sprintf("the model accepts %v", spec.ReasoningEfforts)}
	if !fallback {
		return nil, refuse(adj.Quirk, adj)
	}
	req.Reasoning = &ReasoningConfig{BudgetTokens: r.BudgetTokens}
	warn(log, []Adjustment{adj})
	return []Adjustment{adj}, nil
}
