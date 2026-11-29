package gollmiver

// Request is a chat request.
//
// Optional fields are pointers or nil-able. A nil field is not sent, so the
// provider's own default applies. Gollmiver never fills in a value the caller
// left unset. If a provider requires a field that is unset, the call fails
// with ErrMissingParam, unless fallback is enabled and a quirk supplies it.
//
// Set optional fields with new:
//
//	req.Temperature = new(0.2)
//	req.MaxTokens = new(1024)
//
// What reaches the provider is decided in this order:
//  1. the typed fields below,
//  2. quirks, which may adjust them (each change is recorded in Wire),
//  3. Extra, which is applied last and as is.
type Request struct {
	// Model overrides Config.Model when set.
	Model string

	Messages []Message

	Tools      []Tool
	ToolChoice *ToolChoice

	Temperature *float64
	TopP        *float64
	MaxTokens   *int
	Seed        *int64
	Stop        []string

	ResponseFormat *ResponseFormat
	Reasoning      *ReasoningConfig

	// Extra holds provider-specific body fields, merged into the request
	// body last. It overrides typed fields and quirks.
	Extra map[string]any
}

// ToolChoiceMode says whether and how the model must call tools.
type ToolChoiceMode string

const (
	ToolChoiceAuto     ToolChoiceMode = "auto"
	ToolChoiceNone     ToolChoiceMode = "none"
	ToolChoiceRequired ToolChoiceMode = "required"
	ToolChoiceTool     ToolChoiceMode = "tool" // call the tool named in Name
)

// ToolChoice controls tool calling.
type ToolChoice struct {
	Mode ToolChoiceMode
	Name string // with ToolChoiceTool
}

// ResponseFormat asks for JSON output.
type ResponseFormat struct {
	// Schema is the JSON Schema the reply must match. Nil asks for any
	// JSON object.
	Schema map[string]any

	// Name names the schema, for providers that want one.
	Name string

	// Strict asks the provider to enforce Schema exactly.
	Strict bool
}

// ReasoningConfig controls a model's reasoning.
type ReasoningConfig struct {
	// Effort is e.g. "none", "low", "medium" or "high". Allowed values
	// depend on the provider.
	Effort string

	// BudgetTokens caps reasoning tokens, for providers that take a budget.
	BudgetTokens *int
}
