// Package retrieve implements vectorless retrieval over a terraform
// plan: instead of embedding anything, it builds a tree of the plan's
// changes, ranks nodes by risk, and packs only the most relevant nodes
// (plus their HCL source) into a token budget for the LLM.
package retrieve

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/karthikmeduri91/tfwhy/internal/hclmap"
	"github.com/karthikmeduri91/tfwhy/internal/tf"
)

// Node is one packed context node: a finding plus its evidence.
type Node struct {
	Finding tf.Finding
	Diff    string // compact before/after diff of changed attributes
	HCL     string // source block, if located
	HCLFile string
	HCLLine int
}

// Context is what gets handed to the LLM.
type Context struct {
	Summary   string   // one-line counts summary
	Warnings  []string // plan status warnings (incomplete, not applyable)
	Nodes     []Node
	Truncated int // findings dropped to fit the budget
}

// maxValueLen truncates long attribute values in diffs.
const maxValueLen = 200

// compactValue renders a raw JSON value as a short single-line string.
func compactValue(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return "(null)"
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxValueLen {
		s = s[:maxValueLen] + "…"
	}
	return s
}

// RedactHCL masks the value of any credential-smelling attribute in an
// HCL source block before it is shown or sent anywhere.
var hclSecretLineRe = regexp.MustCompile(`(?m)^(\s*[A-Za-z0-9_]*(?i:password|passwd|secret|token|private_key|api_key|apikey|credential|client_secret|access_key|connection_string|user_data)[A-Za-z0-9_]*\s*=\s*).+$`)

func RedactHCL(src string) string {
	return hclSecretLineRe.ReplaceAllString(src, `${1}"(redacted)"`)
}

// diffChange renders a compact attribute-level diff for a change,
// limited to attributes that actually changed. Values flagged by
// terraform's sensitivity masks — or with credential-smelling names —
// are redacted, never rendered.
func diffChange(c *tf.Change, keys []string) string {
	if c == nil || len(keys) == 0 {
		return ""
	}
	var before, after map[string]json.RawMessage
	_ = json.Unmarshal(c.Before, &before)
	_ = json.Unmarshal(c.After, &after)
	var unknown map[string]json.RawMessage
	_ = json.Unmarshal(c.AfterUnknown, &unknown)
	sensitive := c.SensitiveTopLevelKeys()

	var sb strings.Builder
	for _, k := range keys {
		if sensitive[k] || tf.SecretLikeKey(k) {
			fmt.Fprintf(&sb, "  %s: (sensitive value redacted)\n", k)
			continue
		}
		bv, hasB := before[k]
		av, hasA := after[k]
		afterStr := "(known after apply)"
		if hasA {
			afterStr = compactValue(av)
		} else if u, ok := unknown[k]; ok && strings.TrimSpace(string(u)) == "true" {
			afterStr = "(known after apply)"
		}
		beforeStr := "(none)"
		if hasB {
			beforeStr = compactValue(bv)
		}
		fmt.Fprintf(&sb, "  %s: %s -> %s\n", k, beforeStr, afterStr)
	}
	return sb.String()
}

// Build assembles the LLM context from a plan, its findings, and an
// optional HCL index. budgetBytes caps the packed evidence size
// (a rough proxy for tokens: ~4 bytes/token).
func Build(p *tf.Plan, findings []tf.Finding, idx *hclmap.Index, budgetBytes int) Context {
	counts := p.ChangeCounts()
	ctx := Context{
		Summary: fmt.Sprintf("Plan: %d to create, %d to update, %d to replace, %d to destroy.",
			counts[tf.ActionCreate], counts[tf.ActionUpdate], counts[tf.ActionReplace], counts[tf.ActionDelete]),
		Warnings: p.StatusWarnings(),
	}

	// Index changes by address for diff lookup.
	byAddr := map[string]*tf.ResourceChange{}
	for i := range p.ResourceChanges {
		byAddr[p.ResourceChanges[i].Address] = &p.ResourceChanges[i]
	}
	for i := range p.ResourceDrift {
		if _, ok := byAddr[p.ResourceDrift[i].Address]; !ok {
			byAddr[p.ResourceDrift[i].Address] = &p.ResourceDrift[i]
		}
	}

	used := 0
	for _, f := range findings {
		node := Node{Finding: f}
		if rc := byAddr[f.Address]; rc != nil {
			node.Diff = diffChange(rc.Change, f.ChangedKeys)
		}
		if idx != nil {
			if blk, ok := idx.Lookup(f.Address); ok {
				node.HCL = RedactHCL(blk.Source)
				node.HCLFile = blk.File
				node.HCLLine = blk.Line
			}
		}
		cost := len(node.Diff) + len(node.HCL) + len(f.Title) + len(f.Detail) + 64
		if used+cost > budgetBytes && len(ctx.Nodes) > 0 {
			// Budget exhausted: keep counting what we dropped. Severe
			// findings come first (findings are pre-sorted), so the
			// tail is the least important.
			ctx.Truncated++
			continue
		}
		used += cost
		ctx.Nodes = append(ctx.Nodes, node)
	}
	return ctx
}

// RenderPrompt serializes the context as the evidence section of an
// LLM prompt.
func (c Context) RenderPrompt() string {
	var sb strings.Builder
	sb.WriteString(c.Summary)
	sb.WriteString("\n")
	for _, w := range c.Warnings {
		sb.WriteString("WARNING: " + w + "\n")
	}
	sb.WriteString("\n")
	for i, n := range c.Nodes {
		fmt.Fprintf(&sb, "### Change %d [%s] %s\n", i+1, n.Finding.Severity, n.Finding.Title)
		if n.Finding.Detail != "" {
			sb.WriteString(n.Finding.Detail + "\n")
		}
		if len(n.Finding.ReplacePaths) > 0 {
			fmt.Fprintf(&sb, "Replacement forced by: %s\n", strings.Join(n.Finding.ReplacePaths, ", "))
		}
		if n.Finding.ActionReason != "" {
			fmt.Fprintf(&sb, "Action reason: %s\n", tf.ActionReasonText(n.Finding.ActionReason))
		}
		if n.Diff != "" {
			sb.WriteString("Attribute diff:\n" + n.Diff)
		}
		if n.HCL != "" {
			fmt.Fprintf(&sb, "Declared at %s:%d\n```hcl\n%s\n```\n", n.HCLFile, n.HCLLine, n.HCL)
		}
		sb.WriteString("\n")
	}
	if c.Truncated > 0 {
		fmt.Fprintf(&sb, "(%d lower-severity changes omitted for brevity)\n", c.Truncated)
	}
	return sb.String()
}
