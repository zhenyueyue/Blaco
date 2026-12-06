package comfy

import (
	"encoding/json"
	"testing"
)

func TestParseAndPatchWorkflow(t *testing.T) {
	tpl := BuiltinTemplates()[0]
	fields, err := ParseWorkflowFields(tpl.GraphJSON)
	if err != nil {
		t.Fatalf("ParseWorkflowFields failed: %v", err)
	}
	if len(fields) < 5 {
		t.Fatalf("expected at least 5 parsed fields, got %d", len(fields))
	}

	patched, resolved, err := PatchWorkflow(tpl.GraphJSON, map[string]any{
		"6.text":  "serene cedar tea house",
		"3.steps": float64(18),
		"3.seed":  float64(-1),
	})
	if err != nil {
		t.Fatalf("PatchWorkflow failed: %v", err)
	}
	seedVal, ok := resolved["3.seed"].(float64)
	if !ok || seedVal < 1 {
		t.Fatalf("expected random positive seed, got %v", resolved["3.seed"])
	}

	var graph map[string]map[string]any
	if err := json.Unmarshal([]byte(patched), &graph); err != nil {
		t.Fatalf("patched JSON invalid: %v", err)
	}
	inputs6 := graph["6"]["inputs"].(map[string]any)
	if inputs6["text"] != "serene cedar tea house" {
		t.Fatalf("prompt patch not applied: %v", inputs6["text"])
	}
}
