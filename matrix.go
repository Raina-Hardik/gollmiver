package gollmiver

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// ModelSpec is what gollmiver knows about one driver and model: its
// capabilities, its limits, and the quirks to apply to its requests.
type ModelSpec struct {
	Capabilities

	// MaxTemperature is the highest temperature the model accepts, if it
	// has a limit.
	MaxTemperature *float64

	// MaxOutputTokens is the most output tokens the model allows, or 0 if
	// unknown.
	MaxOutputTokens int

	// DefaultEffort is the reasoning effort the provider uses when the
	// request sets none, if known.
	DefaultEffort string

	// ReasoningEfforts lists the reasoning efforts the model accepts. Empty
	// means unknown, and any effort is sent.
	ReasoningEfforts []string

	// FixedTemperature is the only temperature the model accepts, if any.
	// Quirks that drop temperature let this exact value through.
	FixedTemperature *float64

	// ReasoningStyle says how a driver expresses reasoning effort when a
	// provider has more than one way: "level" (named levels) or "budget"
	// (a token budget). Empty means the driver's default.
	ReasoningStyle string

	// Quirks names the quirks applied to this model's requests, in order.
	Quirks []string
}

// Matrix holds model specs as TOML: one table per driver, one entry per
// model pattern.
//
//	[openai."*"]
//	streaming = true
//
//	[openai."gpt-6*"]
//	vision = true
//	quirks = ["no-temperature"]
//
// In a pattern, * matches any run of characters, including "/". Patterns
// are case-sensitive, because model IDs are.
//
// When several patterns match a model, they are applied from least to most
// specific (fewest literal characters first), so specific entries win. A
// field left out of an entry keeps the value from less specific entries.
// quirks, when set, replaces the list rather than adding to it.
type Matrix struct {
	drivers map[string]driverSpecs
}

type driverSpecs map[string]specEntry

// specEntry is one matrix entry. Pointers tell "unset" from a zero value.
type specEntry struct {
	Streaming        *bool             `toml:"streaming"`
	Tools            *bool             `toml:"tools"`
	Vision           *bool             `toml:"vision"`
	Seed             *bool             `toml:"seed"`
	Reasoning        *bool             `toml:"reasoning"`
	StructuredOutput *StructuredOutput `toml:"structured_output"`
	MaxTemperature   *float64          `toml:"max_temperature"`
	MaxOutputTokens  *int              `toml:"max_output_tokens"`
	DefaultEffort    *string           `toml:"default_effort"`
	ReasoningStyle   *string           `toml:"reasoning_style"`
	ReasoningEfforts *[]string         `toml:"reasoning_efforts"`
	FixedTemperature *float64          `toml:"fixed_temperature"`
	Quirks           *[]string         `toml:"quirks"`
}

// ParseMatrix parses a TOML matrix. Unknown keys are an error.
func ParseMatrix(data []byte) (*Matrix, error) {
	var raw map[string]driverSpecs
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return nil, fmt.Errorf("gollmiver: parse matrix: %w", err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return nil, fmt.Errorf("gollmiver: parse matrix: unknown key %q", undecoded[0].String())
	}
	for driver, specs := range raw {
		for pattern, e := range specs {
			if e.StructuredOutput != nil {
				switch *e.StructuredOutput {
				case StructuredNone, StructuredJSON, StructuredSchema, StructuredStrict:
				default:
					return nil, fmt.Errorf("gollmiver: parse matrix: %s.%q: unknown structured_output %q", driver, pattern, *e.StructuredOutput)
				}
			}
		}
	}
	return &Matrix{drivers: raw}, nil
}

var defaults = newRegistry[driverSpecs]("matrix defaults for driver")

// RegisterDefaults registers a driver's built-in matrix. Drivers call it
// from init with an embedded TOML file. It panics if the file is invalid
// or a driver's defaults are already registered.
func RegisterDefaults(data []byte) {
	m, err := ParseMatrix(data)
	if err != nil {
		panic(err)
	}
	for driver, specs := range m.drivers {
		defaults.register(driver, specs)
	}
}

// Spec resolves the spec for a driver and model. The driver's built-in
// defaults come first, then each override matrix in order, so later
// overrides win. It fails if a quirk named in the result is not
// registered.
func Spec(driver, model string, overrides ...*Matrix) (ModelSpec, error) {
	var spec ModelSpec
	spec.StructuredOutput = StructuredNone
	if d, ok := defaults.get(driver); ok {
		d.applyTo(&spec, model)
	}
	for _, m := range overrides {
		if m != nil {
			m.drivers[driver].applyTo(&spec, model)
		}
	}
	for _, q := range spec.Quirks {
		if _, ok := quirks.get(q); !ok {
			return ModelSpec{}, fmt.Errorf("gollmiver: %s model %q: unknown quirk %q", driver, model, q)
		}
	}
	return spec, nil
}

func (d driverSpecs) applyTo(spec *ModelSpec, model string) {
	var patterns []string
	for p := range d {
		if matchPattern(p, model) {
			patterns = append(patterns, p)
		}
	}
	slices.SortFunc(patterns, func(a, b string) int {
		return cmp.Or(cmp.Compare(literalLen(a), literalLen(b)), cmp.Compare(a, b))
	})
	for _, p := range patterns {
		d[p].applyTo(spec)
	}
}

func (e specEntry) applyTo(s *ModelSpec) {
	set(&s.Streaming, e.Streaming)
	set(&s.Tools, e.Tools)
	set(&s.Vision, e.Vision)
	set(&s.Seed, e.Seed)
	set(&s.Reasoning, e.Reasoning)
	set(&s.StructuredOutput, e.StructuredOutput)
	set(&s.MaxOutputTokens, e.MaxOutputTokens)
	set(&s.DefaultEffort, e.DefaultEffort)
	set(&s.ReasoningStyle, e.ReasoningStyle)
	if e.ReasoningEfforts != nil {
		s.ReasoningEfforts = slices.Clone(*e.ReasoningEfforts)
	}
	if e.FixedTemperature != nil {
		s.FixedTemperature = new(*e.FixedTemperature)
	}
	if e.MaxTemperature != nil {
		s.MaxTemperature = new(*e.MaxTemperature)
	}
	if e.Quirks != nil {
		s.Quirks = slices.Clone(*e.Quirks)
	}
}

func set[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

func literalLen(pattern string) int {
	return len(pattern) - strings.Count(pattern, "*")
}

// matchPattern reports whether s matches pattern, where * matches any run
// of characters.
func matchPattern(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return strings.HasSuffix(s, last)
}
