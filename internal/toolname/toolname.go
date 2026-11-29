// Package toolname maps tool names to the characters providers accept
// ([a-zA-Z0-9_-]) and back, so callers can use names like "fs.read".
package toolname

import (
	"regexp"
	"strconv"

	"github.com/agnisys/gollmiver"
)

var invalid = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// Names maps one request's tool names.
type Names struct {
	toWire   map[string]string
	toCaller map[string]string
}

// For builds the mapping for req's tools. It is nil when no name needs
// changing.
func For(req gollmiver.Request) *Names {
	var n *Names
	taken := map[string]bool{}
	for _, t := range req.Tools {
		taken[t.Name] = true
	}
	for _, t := range req.Tools {
		if !invalid.MatchString(t.Name) {
			continue
		}
		if n == nil {
			n = &Names{toWire: map[string]string{}, toCaller: map[string]string{}}
		}
		w := invalid.ReplaceAllString(t.Name, "_")
		for i := 2; taken[w]; i++ {
			w = invalid.ReplaceAllString(t.Name, "_") + "_" + strconv.Itoa(i)
		}
		taken[w] = true
		n.toWire[t.Name], n.toCaller[w] = w, t.Name
	}
	return n
}

// Wire returns req with tool names mapped for the provider: tool
// definitions, the tool choice and tool calls in the history.
func (n *Names) Wire(req gollmiver.Request) gollmiver.Request {
	if n == nil {
		return req
	}
	tools := make([]gollmiver.Tool, len(req.Tools))
	for i, t := range req.Tools {
		t.Name = n.wire(t.Name)
		tools[i] = t
	}
	req.Tools = tools
	if tc := req.ToolChoice; tc != nil && tc.Name != "" {
		req.ToolChoice = &gollmiver.ToolChoice{Mode: tc.Mode, Name: n.wire(tc.Name)}
	}
	msgs := make([]gollmiver.Message, len(req.Messages))
	for i, m := range req.Messages {
		msgs[i] = m
		if len(m.ToolCalls()) == 0 {
			continue
		}
		parts := make([]gollmiver.Part, len(m.Parts))
		for j, p := range m.Parts {
			if c, ok := p.(gollmiver.ToolCall); ok {
				c.Name = n.wire(c.Name)
				p = c
			}
			parts[j] = p
		}
		msgs[i].Parts = parts
	}
	req.Messages = msgs
	return req
}

// Caller maps a name from the provider back to the caller's.
func (n *Names) Caller(name string) string {
	if n != nil {
		if c, ok := n.toCaller[name]; ok {
			return c
		}
	}
	return name
}

// Response maps tool call names in r back to the caller's, in place.
func (n *Names) Response(r *gollmiver.Response) {
	if n == nil || r == nil {
		return
	}
	for i, p := range r.Message.Parts {
		if c, ok := p.(gollmiver.ToolCall); ok {
			c.Name = n.Caller(c.Name)
			r.Message.Parts[i] = c
		}
	}
}

// Stream maps tool names in s back to the caller's.
func (n *Names) Stream(s gollmiver.Stream) gollmiver.Stream {
	if n == nil {
		return s
	}
	return func(yield func(gollmiver.Chunk, error) bool) {
		for c, err := range s {
			if c.ToolCall != nil && c.ToolCall.Name != "" {
				d := *c.ToolCall
				d.Name = n.Caller(d.Name)
				c.ToolCall = &d
			}
			n.Response(c.Response)
			if !yield(c, err) {
				return
			}
		}
	}
}

func (n *Names) wire(name string) string {
	if w, ok := n.toWire[name]; ok {
		return w
	}
	return name
}
