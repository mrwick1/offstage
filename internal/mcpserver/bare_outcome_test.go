package mcpserver

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestBareReportFailureIsToolError(t *testing.T) {
	for _, value := range []string{"FAILED not_found: no element matches text=Ready", `{"ok":false,"failure":{"kind":"not_found"}}`} {
		r := plain(value)
		normalizeBareResult("step", r)
		if !r.IsError {
			t.Fatal("native failure reported as success", value)
		}
	}
	for _, tc := range []struct{ name, text string }{{"snapshot", "FAILED is page text"}, {"network", "GET /submit 500"}, {"step", "ok (2 ms)"}, {"step", `{"ok":true}`}} {
		r := plain(tc.text)
		normalizeBareResult(tc.name, r)
		if r.IsError {
			t.Fatal("non-failure misclassified", tc)
		}
	}
}

func TestBareReceiptTextStaysVisible(t *testing.T) {
	receipt := "ok (12 ms)\nact diff:\n- button \"Save\"\n+ text \"Saved\"\nscript errors: none"
	r := plain(receipt)
	normalizeBareResult("act", r)
	if got := textResultText(r); got != receipt {
		t.Fatalf("text content changed: %q", got)
	}
	sc, ok := r.StructuredContent.(map[string]any)
	if !ok {
		t.Fatal("no structured content")
	}
	if sc["text"] != receipt || sc["ok"] != true || sc["result_source"] != "bare_report" {
		t.Fatalf("structured content lost the receipt or the timeline keys: %v", sc)
	}
}

// Bare's act already sends a status object as structured content. Clients
// that read only the structured content must still get the diff text.
func TestBareActDiffReachesStructuredContent(t *testing.T) {
	receipt := "clicked button \"Save\"\nact diff:\n- button \"Save\"\n+ text \"Saved\""
	r := plain(receipt)
	r.StructuredContent = map[string]any{"action_status": "completed", "verification": "passed"}
	normalizeBareResult("act", r)
	sc := r.StructuredContent.(map[string]any)
	if sc["text"] != receipt || sc["action_status"] != "completed" || sc["verification"] != "passed" {
		t.Fatalf("structured content lost the diff or the status: %v", sc)
	}
	r = plain(receipt)
	r.StructuredContent = map[string]any{"text": "kept"}
	normalizeBareResult("act", r)
	if r.StructuredContent.(map[string]any)["text"] != "kept" {
		t.Fatal("an existing text field was replaced")
	}
}

func TestBareActDropsJSONCopyBlock(t *testing.T) {
	receipt := "clicked button \"Save\""
	r := plain(receipt)
	r.Content = append(r.Content, &mcp.TextContent{Text: `{"action_status":"completed","verification":"passed"}`})
	r.StructuredContent = map[string]any{"action_status": "completed", "verification": "passed"}
	normalizeBareResult("act", r)
	if len(r.Content) != 1 || textResultText(r) != receipt {
		t.Fatalf("content: %v", r.Content)
	}
	sc := r.StructuredContent.(map[string]any)
	if sc["action_status"] != "completed" || sc["text"] != receipt {
		t.Fatalf("structured content: %v", sc)
	}
}
