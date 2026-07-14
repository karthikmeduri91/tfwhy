package retrieve

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/karthikmeduri91/tfwhy/internal/tf"
)

func makePlan(n int) (*tf.Plan, []tf.Finding) {
	p := &tf.Plan{FormatVersion: "1.2"}
	for i := 0; i < n; i++ {
		addr := fmt.Sprintf("aws_db_instance.db%d", i)
		p.ResourceChanges = append(p.ResourceChanges, tf.ResourceChange{
			Address: addr,
			Mode:    "managed",
			Type:    "aws_db_instance",
			Change: &tf.Change{
				Actions:      []string{"delete", "create"},
				Before:       json.RawMessage(`{"engine_version":"14.7"}`),
				After:        json.RawMessage(`{"engine_version":"16.1"}`),
				ReplacePaths: [][]interface{}{{"engine_version"}},
			},
		})
	}
	return p, tf.Analyze(p)
}

func TestBuildIncludesEvidence(t *testing.T) {
	p, findings := makePlan(2)
	ctx := Build(p, findings, nil, 64*1024)
	if len(ctx.Nodes) != 2 || ctx.Truncated != 0 {
		t.Fatalf("nodes=%d truncated=%d", len(ctx.Nodes), ctx.Truncated)
	}
	prompt := ctx.RenderPrompt()
	for _, want := range []string{
		"2 to replace",
		"aws_db_instance.db0",
		"engine_version",
		`"14.7" -> "16.1"`,
		"CRITICAL",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestBuildRespectsBudget(t *testing.T) {
	p, findings := makePlan(100)
	ctx := Build(p, findings, nil, 2048)
	if len(ctx.Nodes) == 0 {
		t.Fatal("budget too tight: at least one node must always be included")
	}
	if ctx.Truncated == 0 {
		t.Fatal("expected truncation with 100 findings and a 2KB budget")
	}
	if len(ctx.Nodes)+ctx.Truncated != 100 {
		t.Errorf("nodes(%d)+truncated(%d) != 100", len(ctx.Nodes), ctx.Truncated)
	}
	if !strings.Contains(ctx.RenderPrompt(), "omitted for brevity") {
		t.Error("prompt should mention omitted findings")
	}
}

func TestCompactValueTruncatesLongValues(t *testing.T) {
	long := json.RawMessage(`"` + strings.Repeat("a", 1000) + `"`)
	got := compactValue(long)
	if len(got) > maxValueLen+10 {
		t.Errorf("value not truncated: len=%d", len(got))
	}
	if compactValue(json.RawMessage(`null`)) != "(null)" {
		t.Error("null rendering wrong")
	}
}
