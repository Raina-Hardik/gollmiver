package gollmiver

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// canonical writes a ModelSpec as text in a fixed order, so the same
// spec always gives the same text.
func canonical(s ModelSpec) string {
	// Sort a COPY: sorting in place would reorder the caller's data.
	efforts := slices.Clone(s.ReasoningEfforts)
	slices.Sort(efforts)

	return fmt.Sprintf(
		"streaming=%t;tools=%t;vision=%t;seed=%t;reasoning=%t;structured=%s;"+
			"max_temp=%s;fixed_temp=%s;max_out=%d;default_effort=%s;style=%s;"+
			"efforts=%s;quirks=%s",
		s.Streaming, s.Tools, s.Vision, s.Seed, s.Reasoning, s.StructuredOutput,
		floatOrUnset(s.MaxTemperature), floatOrUnset(s.FixedTemperature),
		s.MaxOutputTokens, s.DefaultEffort, s.ReasoningStyle,
		strings.Join(efforts, ","),  // sorted: order doesn't matter
		strings.Join(s.Quirks, ","), // NOT sorted: order matters
	)
}

// floatOrUnset prints "-" for nil, so "unset" never looks like 0.
func floatOrUnset(p *float64) string {
	if p == nil {
		return "-"
	}
	return strconv.FormatFloat(*p, 'g', -1, 64)
}

// encoderVersions is bumped by hand when a driver's encoder changes what
// it sends for the same request. A driver not listed here is version 1.
var encoderVersions = map[string]int{
	"anthropic":         1,
	"gemini":            1,
	"moonshot":          1,
	"ollama":            1,
	"openai":            1,
	"openai-compatible": 1,
	"openrouter":        1,
	"systemone":         1,
	"vllm":              1,
}

func encoderVersion(driver string) int {
	if v, ok := encoderVersions[driver]; ok {
		return v
	}
	return 1
}

// Profile names the wire behavior of one driver and model. It changes
// when the model's resolved spec changes, or when the driver's encoder
// version is bumped.
func Profile(driver, model string, overrides ...*Matrix) (string, error) {
	spec, err := Spec(driver, model, overrides...)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(canonical(spec)))
	return fmt.Sprintf("%s/%d:%s", driver, encoderVersion(driver), hex.EncodeToString(sum[:6])), nil
}
