package cmd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/karthikmeduri91/tfwhy/internal/decode"
	"github.com/karthikmeduri91/tfwhy/internal/hclmap"
	"github.com/karthikmeduri91/tfwhy/internal/retrieve"
	"github.com/karthikmeduri91/tfwhy/internal/tf"
)

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Run tfwhy as an MCP server (stdio)",
	Long: `Run tfwhy as a Model Context Protocol server over stdio, exposing
explain_plan, analyze_drift, and decode_error as tools. The structured
analysis is done locally by tfwhy's risk engine; the connected AI client
(Claude, Cursor, ...) does the narration.

Claude Code:  claude mcp add tfwhy -- tfwhy mcp
Cursor/other: command = "tfwhy", args = ["mcp"]`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return serveMCP()
	},
}

// ---- minimal JSON-RPC 2.0 over stdio ----

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func writeResponse(w *bufio.Writer, id json.RawMessage, result any, rpcErr *rpcError) {
	resp := map[string]any{"jsonrpc": "2.0", "id": id}
	if rpcErr != nil {
		resp["error"] = rpcErr
	} else {
		resp["result"] = result
	}
	data, err := json.Marshal(resp)
	if err != nil {
		return
	}
	w.Write(data)
	w.WriteByte('\n')
	w.Flush()
}

func serveMCP() error {
	in := bufio.NewReaderSize(os.Stdin, 16*1024*1024)
	out := bufio.NewWriter(os.Stdout)

	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return nil // EOF: client closed the pipe
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		isNotification := len(req.ID) == 0 || string(req.ID) == "null"

		switch req.Method {
		case "initialize":
			var params struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(req.Params, &params)
			if params.ProtocolVersion == "" {
				params.ProtocolVersion = "2025-06-18"
			}
			writeResponse(out, req.ID, map[string]any{
				"protocolVersion": params.ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "tfwhy", "version": Version},
			}, nil)
		case "notifications/initialized", "notifications/cancelled":
			// notifications: no response
		case "ping":
			writeResponse(out, req.ID, map[string]any{}, nil)
		case "tools/list":
			writeResponse(out, req.ID, map[string]any{"tools": mcpTools()}, nil)
		case "tools/call":
			result, rpcErr := handleToolCall(req.Params)
			writeResponse(out, req.ID, result, rpcErr)
		default:
			if !isNotification {
				writeResponse(out, req.ID, nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method})
			}
		}
	}
}

func mcpTools() []map[string]any {
	planInput := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"plan_json": map[string]any{
				"type":        "string",
				"description": "Output of `terraform show -json <planfile>` (or `terraform plan -json` stream)",
			},
			"config_dir": map[string]any{
				"type":        "string",
				"description": "Optional path to the terraform project, used to point findings at HCL source lines",
			},
		},
		"required": []string{"plan_json"},
	}
	return []map[string]any{
		{
			"name":        "explain_plan",
			"description": "Analyze a Terraform/OpenTofu plan JSON: change counts, risk-ranked findings (destroys, replacements and which attribute forced them, data-loss risk), attribute diffs, and the HCL blocks involved. Use the result to explain the plan to the user.",
			"inputSchema": planInput,
		},
		{
			"name":        "analyze_drift",
			"description": "Analyze the resource_drift section of a Terraform/OpenTofu plan JSON: which resources changed outside of terraform, which attributes drifted, and whether an apply would revert them.",
			"inputSchema": planInput,
		},
		{
			"name":        "decode_error",
			"description": "Decode terraform/tofu error output: extracts the diagnostic blocks and matches them against a database of known failure signatures (state locks, expired credentials, cycles, checksum mismatches, ...) returning cause and fix for each match.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"error_text": map[string]any{
						"type":        "string",
						"description": "Raw output (stdout+stderr) of the failed terraform command",
					},
				},
				"required": []string{"error_text"},
			},
		},
	}
}

func toolText(text string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
}

func toolError(msg string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": msg}},
		"isError": true,
	}
}

func handleToolCall(params json.RawMessage) (map[string]any, *rpcError) {
	var call struct {
		Name      string `json:"name"`
		Arguments struct {
			PlanJSON  string `json:"plan_json"`
			ConfigDir string `json:"config_dir"`
			ErrorText string `json:"error_text"`
		} `json:"arguments"`
	}
	if err := json.Unmarshal(params, &call); err != nil {
		return nil, &rpcError{Code: -32602, Message: "invalid params"}
	}

	switch call.Name {
	case "explain_plan", "analyze_drift":
		plan, err := tf.ParsePlan([]byte(call.Arguments.PlanJSON))
		if err != nil {
			return toolError(err.Error()), nil
		}
		if plan.Errored {
			return toolError("this plan ERRORED: its contents do not reflect what an apply would do. Do not summarize it as applyable changes — fix the underlying error first (decode_error can help)."), nil
		}
		var findings []tf.Finding
		if call.Name == "analyze_drift" {
			findings = tf.AnalyzeDrift(plan)
		} else {
			findings = tf.Analyze(plan)
		}
		var idx *hclmap.Index
		if call.Arguments.ConfigDir != "" {
			idx, _ = hclmap.BuildIndex(call.Arguments.ConfigDir)
		}
		rctx := retrieve.Build(plan, findings, idx, contextBudgetBytes)
		if call.Name == "analyze_drift" && len(findings) == 0 {
			return toolText("No drift detected: real infrastructure matches the terraform state."), nil
		}
		return toolText(rctx.RenderPrompt()), nil

	case "decode_error":
		if strings.TrimSpace(call.Arguments.ErrorText) == "" {
			return toolError("error_text is empty"), nil
		}
		matches := decode.Decode(call.Arguments.ErrorText)
		diagnostics := decode.ScrubSecrets(decode.ExtractDiagnostics(call.Arguments.ErrorText))
		var sb strings.Builder
		if len(matches) == 0 {
			sb.WriteString("No known error signature matched. Extracted diagnostics for analysis:\n\n")
		}
		for _, m := range matches {
			confidence := "high"
			if m.Broad {
				confidence = "medium (broad signature — verify against the diagnostics)"
			}
			fmt.Fprintf(&sb, "## Matched signature: %s\nConfidence: %s\nCause: %s\nFix: %s\n\n", m.Pattern, confidence, m.Cause, m.Fix)
		}
		sb.WriteString("## Extracted diagnostics\n" + diagnostics)
		return toolText(sb.String()), nil
	}
	return nil, &rpcError{Code: -32602, Message: "unknown tool: " + call.Name}
}
