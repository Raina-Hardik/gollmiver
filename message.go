package gollmiver

import "strings"

// Role identifies who wrote a message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is one entry in a conversation.
//
// An assistant message returned in a Response can be appended to the next
// request's Messages unchanged. That keeps reasoning parts, signatures and
// tool calls intact, in the order the provider returned them, which some
// providers require.
type Message struct {
	Role Role

	// Parts is the content, in order. An assistant's tool calls are
	// ToolCall parts.
	Parts []Part

	// ToolCallID links a RoleTool message to the ToolCall it answers.
	ToolCallID string

	// Name optionally names the tool for a RoleTool message.
	Name string
}

// Text returns the message's text parts joined together.
func (m Message) Text() string {
	var b strings.Builder
	for _, p := range m.Parts {
		if t, ok := p.(TextPart); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

// ToolCalls returns the message's tool calls, in order.
func (m Message) ToolCalls() []ToolCall {
	var out []ToolCall
	for _, p := range m.Parts {
		if c, ok := p.(ToolCall); ok {
			out = append(out, c)
		}
	}
	return out
}

// System returns a system message with one text part.
func System(text string) Message {
	return Message{Role: RoleSystem, Parts: []Part{TextPart{Text: text}}}
}

// User returns a user message with one text part.
func User(text string) Message {
	return Message{Role: RoleUser, Parts: []Part{TextPart{Text: text}}}
}

// ToolResult returns a tool message answering the tool call with the given ID.
func ToolResult(callID, content string) Message {
	return Message{Role: RoleTool, ToolCallID: callID, Parts: []Part{TextPart{Text: content}}}
}

// Part is one piece of a message's content: TextPart, ImagePart,
// ReasoningPart or ToolCall.
type Part interface{ part() }

// TextPart is plain text.
type TextPart struct {
	Text string
}

// ImagePart is an image, given either as bytes or as a URL.
type ImagePart struct {
	MediaType string // e.g. "image/png"; required with Data
	Data      []byte
	URL       string

	// Detail is a resolution hint ("low", "high", "auto") for providers
	// that take one. Others ignore it.
	Detail string
}

// ReasoningPart is a model's reasoning, as returned by the provider.
//
// Some providers require reasoning to be sent back on later turns exactly as
// it was received, signature and opaque data included. Callers should pass
// reasoning parts back untouched. A driver drops reasoning parts produced by
// a different driver.
type ReasoningPart struct {
	// Driver is the driver that produced this part.
	Driver string

	// Text is the readable reasoning. It may be empty when the provider
	// returns only opaque data.
	Text string

	// Signature verifies Text, for providers that sign reasoning.
	Signature string

	// Data is opaque reasoning (redacted or encrypted) to send back as is.
	Data string
}

func (TextPart) part()      {}
func (ImagePart) part()     {}
func (ReasoningPart) part() {}
func (ToolCall) part()      {}

// Tool describes a function the model may call.
type Tool struct {
	Name        string
	Description string

	// Parameters is the JSON Schema of the tool's arguments.
	Parameters map[string]any
}

// ToolCall is a model's request to call a tool.
type ToolCall struct {
	ID   string
	Name string

	// Arguments is the raw JSON the model produced. It is never parsed or
	// repaired, so it may be malformed.
	Arguments string

	// Signature is opaque data some providers attach to a call and require
	// back unchanged on later turns (Gemini's thought signatures).
	Signature string
}
