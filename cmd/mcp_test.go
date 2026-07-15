package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func callTool(t *testing.T, name string, args map[string]string) map[string]any {
	t.Helper()
	params, _ := json.Marshal(map[string]any{"name": name, "arguments": args})
	result, rpcErr := handleToolCall(params)
	if rpcErr != nil {
		t.Fatalf("rpc error: %+v", rpcErr)
	}
	return result
}

func resultText(t *testing.T, result map[string]any) string {
	t.Helper()
	content, ok := result["content"].([]map[string]any)
	if !ok || len(content) == 0 {
		t.Fatalf("bad content shape: %+v", result)
	}
	return content[0]["text"].(string)
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "internal", "tf", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMCPExplainPlan(t *testing.T) {
	result := callTool(t, "explain_plan", map[string]string{"plan_json": fixture(t, "plan_replace.json")})
	text := resultText(t, result)
	for _, want := range []string{"aws_db_instance.prod_main", "engine_version", "CRITICAL"} {
		if !strings.Contains(text, want) {
			t.Errorf("explain_plan output missing %q", want)
		}
	}
}

func TestMCPAnalyzeDrift(t *testing.T) {
	result := callTool(t, "analyze_drift", map[string]string{"plan_json": fixture(t, "plan_drift.json")})
	text := resultText(t, result)
	if !strings.Contains(text, "DELETED outside of Terraform") {
		t.Errorf("drift output missing deletion finding:\n%s", text)
	}

	// Empty drift reports cleanly.
	noDrift := `{"format_version":"1.2","resource_changes":[],"resource_drift":[]}`
	result = callTool(t, "analyze_drift", map[string]string{"plan_json": noDrift})
	if !strings.Contains(resultText(t, result), "No drift detected") {
		t.Error("empty drift should say so")
	}
}

func TestMCPDecodeError(t *testing.T) {
	result := callTool(t, "decode_error", map[string]string{
		"error_text": "Error acquiring the state lock\nLock Info:\n  ID: abc-123",
	})
	text := resultText(t, result)
	if !strings.Contains(text, "state lock") || !strings.Contains(text, "force-unlock") {
		t.Errorf("decode_error output wrong:\n%s", text)
	}
}

func TestMCPRejectsErroredPlan(t *testing.T) {
	errored := `{"format_version":"1.2","errored":true,"resource_changes":[]}`
	result := callTool(t, "explain_plan", map[string]string{"plan_json": errored})
	if isErr, _ := result["isError"].(bool); !isErr {
		t.Fatal("errored plan must return isError, not a normal summary")
	}
	if !strings.Contains(resultText(t, result), "ERRORED") {
		t.Error("error text should say the plan errored")
	}
}

func TestMCPBadInputs(t *testing.T) {
	result := callTool(t, "explain_plan", map[string]string{"plan_json": "not json"})
	if isErr, _ := result["isError"].(bool); !isErr {
		t.Error("garbage plan_json should return isError")
	}
	result = callTool(t, "decode_error", map[string]string{"error_text": "  "})
	if isErr, _ := result["isError"].(bool); !isErr {
		t.Error("empty error_text should return isError")
	}
	if _, rpcErr := handleToolCall(json.RawMessage(`{"name":"nope","arguments":{}}`)); rpcErr == nil {
		t.Error("unknown tool should return rpc error")
	}
}

func TestMCPToolSchemas(t *testing.T) {
	tools := mcpTools()
	if len(tools) != 3 {
		t.Fatalf("tools = %d, want 3", len(tools))
	}
	for _, tool := range tools {
		if tool["name"] == "" || tool["description"] == "" || tool["inputSchema"] == nil {
			t.Errorf("tool missing fields: %+v", tool)
		}
	}
}
