package mcpserver

import "testing"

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
