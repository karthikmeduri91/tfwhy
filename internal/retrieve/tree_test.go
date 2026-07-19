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

func TestSensitiveValuesNeverReachPrompt(t *testing.T) {
	p := &tf.Plan{FormatVersion: "1.2", ResourceChanges: []tf.ResourceChange{{
		Address: "aws_db_instance.main", Mode: "managed", Type: "aws_db_instance",
		Change: &tf.Change{
			Actions:         []string{"update"},
			Before:          json.RawMessage(`{"password":"OLD_SECRET_123","instance_class":"db.t3.small"}`),
			After:           json.RawMessage(`{"password":"NEW_SECRET_456","instance_class":"db.t3.large"}`),
			BeforeSensitive: json.RawMessage(`{"password":true}`),
			AfterSensitive:  json.RawMessage(`{"password":true}`),
		},
	}}}
	ctx := Build(p, tf.Analyze(p), nil, 64*1024)
	prompt := ctx.RenderPrompt()
	for _, secret := range []string{"OLD_SECRET_123", "NEW_SECRET_456"} {
		if strings.Contains(prompt, secret) {
			t.Fatalf("SENSITIVE VALUE LEAKED into prompt: %s\n%s", secret, prompt)
		}
	}
	if !strings.Contains(prompt, "(sensitive value redacted)") {
		t.Errorf("prompt should mark redaction:\n%s", prompt)
	}
	if !strings.Contains(prompt, "db.t3.large") {
		t.Errorf("non-sensitive values should survive:\n%s", prompt)
	}
}

func TestSecretLikeKeyRedactedWithoutMask(t *testing.T) {
	// Provider forgot to mark it sensitive; the key name alone triggers redaction.
	p := &tf.Plan{FormatVersion: "1.2", ResourceChanges: []tf.ResourceChange{{
		Address: "helm_release.app", Mode: "managed", Type: "helm_release",
		Change: &tf.Change{
			Actions: []string{"update"},
			Before:  json.RawMessage(`{"api_key":"UNMASKED_SECRET_789"}`), // gitleaks:allow — deliberate test sentinel
			After:   json.RawMessage(`{"api_key":"UNMASKED_SECRET_000"}`), // gitleaks:allow — deliberate test sentinel
		},
	}}}
	prompt := Build(p, tf.Analyze(p), nil, 64*1024).RenderPrompt()
	if strings.Contains(prompt, "UNMASKED_SECRET") {
		t.Fatalf("secret-like key leaked without mask:\n%s", prompt)
	}
}

func TestRedactHCL(t *testing.T) {
	src := `resource "aws_db_instance" "x" {
  password        = "hunter2"
  master_password = var.db_pass
  api_key         = "abc123"
  instance_class  = "db.t3.small"
}`
	got := RedactHCL(src)
	for _, leak := range []string{"hunter2", "abc123", "var.db_pass"} {
		if strings.Contains(got, leak) {
			t.Errorf("RedactHCL leaked %q:\n%s", leak, got)
		}
	}
	if !strings.Contains(got, `instance_class  = "db.t3.small"`) {
		t.Errorf("non-secret attribute mangled:\n%s", got)
	}
}

func TestWarningsInPrompt(t *testing.T) {
	f := false
	p, findings := makePlan(1)
	p.Complete = &f
	prompt := Build(p, findings, nil, 64*1024).RenderPrompt()
	if !strings.Contains(prompt, "WARNING") || !strings.Contains(prompt, "INCOMPLETE") {
		t.Errorf("incomplete-plan warning missing from prompt:\n%s", prompt)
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
