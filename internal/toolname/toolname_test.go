package toolname_test

import (
	"testing"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/internal/toolname"
)

func TestRoundTrip(t *testing.T) {
	req := gollmiver.Request{
		Tools:      []gollmiver.Tool{{Name: "fs.read"}, {Name: "fs_read"}, {Name: "ok"}},
		ToolChoice: &gollmiver.ToolChoice{Mode: gollmiver.ToolChoiceTool, Name: "fs.read"},
		Messages: []gollmiver.Message{{Role: gollmiver.RoleAssistant, Parts: []gollmiver.Part{
			gollmiver.ToolCall{ID: "1", Name: "fs.read"},
		}}},
	}
	n := toolname.For(req)
	w := n.Wire(req)
	if w.Tools[0].Name != "fs_read_2" || w.Tools[1].Name != "fs_read" || w.ToolChoice.Name != "fs_read_2" {
		t.Errorf("wire tools = %+v, choice %+v", w.Tools, w.ToolChoice)
	}
	if c := w.Messages[0].ToolCalls()[0]; c.Name != "fs_read_2" {
		t.Errorf("history call = %+v", c)
	}
	if req.Tools[0].Name != "fs.read" || req.Messages[0].ToolCalls()[0].Name != "fs.read" {
		t.Error("the caller's request was modified")
	}
	r := &gollmiver.Response{Message: gollmiver.Message{Parts: []gollmiver.Part{gollmiver.ToolCall{Name: "fs_read_2"}, gollmiver.ToolCall{Name: "fs_read"}}}}
	n.Response(r)
	if got := r.Message.ToolCalls(); got[0].Name != "fs.read" || got[1].Name != "fs_read" {
		t.Errorf("restored = %+v", got)
	}
	if toolname.For(gollmiver.Request{Tools: []gollmiver.Tool{{Name: "ok"}}}) != nil {
		t.Error("valid names need no mapping")
	}
}
