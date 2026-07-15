package tf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadFixture(t *testing.T, name string) *Plan {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParsePlan(data)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParsePlanShowJSON(t *testing.T) {
	p := loadFixture(t, "plan_replace.json")
	if p.TerraformVersion != "1.9.0" {
		t.Errorf("terraform_version = %q", p.TerraformVersion)
	}
	if len(p.ResourceChanges) != 6 {
		t.Fatalf("resource_changes = %d, want 6", len(p.ResourceChanges))
	}
}

func TestNormalizedAction(t *testing.T) {
	cases := []struct {
		actions []string
		want    Action
	}{
		{[]string{"delete", "create"}, ActionReplace},
		{[]string{"create", "delete"}, ActionReplace},
		{[]string{"create"}, ActionCreate},
		{[]string{"delete"}, ActionDelete},
		{[]string{"update"}, ActionUpdate},
		{[]string{"no-op"}, ActionNoop},
		{nil, ActionNoop},
	}
	for _, c := range cases {
		got := (&Change{Actions: c.actions}).NormalizedAction()
		if got != c.want {
			t.Errorf("NormalizedAction(%v) = %s, want %s", c.actions, got, c.want)
		}
	}
}

func TestChangeCountsSkipsDataAndNoop(t *testing.T) {
	p := loadFixture(t, "plan_replace.json")
	counts := p.ChangeCounts()
	if counts[ActionCreate] != 1 || counts[ActionUpdate] != 1 ||
		counts[ActionReplace] != 1 || counts[ActionDelete] != 1 {
		t.Errorf("counts = %v", counts)
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	if total != 4 {
		t.Errorf("total counted changes = %d, want 4 (data reads and no-ops excluded)", total)
	}
}

func TestReplacePathStrings(t *testing.T) {
	c := &Change{ReplacePaths: [][]interface{}{{"engine_version"}, {"network", float64(0), "subnet_id"}}}
	got := c.ReplacePathStrings()
	if len(got) != 2 || got[0] != "engine_version" || got[1] != "network.[0].subnet_id" {
		t.Errorf("ReplacePathStrings = %v", got)
	}
}

func TestParsePlanStream(t *testing.T) {
	stream := `{"@level":"info","@message":"Terraform 1.9.0","type":"version"}
{"@level":"info","@message":"aws_instance.web: Plan to replace","type":"planned_change","change":{"resource":{"addr":"aws_instance.web","resource_type":"aws_instance","resource_name":"web"},"action":"replace","reason":"cannot_update"}}
{"@level":"info","@message":"aws_s3_bucket.x: Drift detected (update)","type":"resource_drift","change":{"resource":{"addr":"aws_s3_bucket.x","resource_type":"aws_s3_bucket","resource_name":"x"},"action":"update"}}
{"@level":"error","@message":"Error: boom","type":"diagnostic","diagnostic":{"severity":"error","summary":"boom"}}`
	p, err := ParsePlan([]byte(stream))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ResourceChanges) != 1 || p.ResourceChanges[0].Change.NormalizedAction() != ActionReplace {
		t.Errorf("stream resource_changes = %+v", p.ResourceChanges)
	}
	if len(p.ResourceDrift) != 1 {
		t.Errorf("stream resource_drift = %+v", p.ResourceDrift)
	}
	if !p.Errored {
		t.Error("expected Errored=true from error diagnostic")
	}
}

func TestParsePlanHandlesBOM(t *testing.T) {
	base := `{"format_version":"1.2","resource_changes":[{"address":"a.b","mode":"managed","type":"a","name":"b","change":{"actions":["create"]}}]}`
	utf8bom := append([]byte{0xEF, 0xBB, 0xBF}, []byte(base)...)
	utf16le := []byte{0xFF, 0xFE}
	for _, r := range base {
		utf16le = append(utf16le, byte(r), byte(r>>8))
	}
	for name, data := range map[string][]byte{"utf8-bom": utf8bom, "utf16-le": utf16le} {
		p, err := ParsePlan(data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(p.ResourceChanges) != 1 {
			t.Errorf("%s: resource_changes = %d", name, len(p.ResourceChanges))
		}
	}
}

func TestParsePlanRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "not json", `{"foo": 1}`} {
		if _, err := ParsePlan([]byte(bad)); err == nil {
			t.Errorf("ParsePlan(%q) should fail", bad)
		}
	}
}

func TestAnalyzeSeveritiesAndOrder(t *testing.T) {
	p := loadFixture(t, "plan_replace.json")
	findings := Analyze(p)
	if len(findings) != 4 {
		t.Fatalf("findings = %d, want 4", len(findings))
	}
	// Sorted most severe first.
	for i := 1; i < len(findings); i++ {
		if findings[i].Severity > findings[i-1].Severity {
			t.Errorf("findings not sorted: %s after %s", findings[i].Severity, findings[i-1].Severity)
		}
	}
	byAddr := map[string]Finding{}
	for _, f := range findings {
		byAddr[f.Address] = f
	}

	db := byAddr["aws_db_instance.prod_main"]
	if db.Severity != SeverityCritical {
		t.Errorf("stateful+prod replace severity = %s, want CRITICAL", db.Severity)
	}
	if len(db.ReplacePaths) != 1 || db.ReplacePaths[0] != "engine_version" {
		t.Errorf("replace paths = %v", db.ReplacePaths)
	}

	bucket := byAddr["aws_s3_bucket.logs"]
	if bucket.Severity != SeverityCritical {
		t.Errorf("stateful destroy severity = %s, want CRITICAL", bucket.Severity)
	}
	if bucket.Detail == "" || bucket.Detail == "Reason: delete_because_no_resource_config" {
		t.Errorf("action_reason not translated: %q", bucket.Detail)
	}

	web := byAddr["aws_instance.web[0]"]
	if web.Severity != SeverityInfo {
		t.Errorf("update severity = %s, want INFO", web.Severity)
	}
	if len(web.ChangedKeys) != 1 || web.ChangedKeys[0] != "instance_type" {
		t.Errorf("changed keys = %v, want [instance_type]", web.ChangedKeys)
	}
}

func TestAnalyzeDrift(t *testing.T) {
	p := loadFixture(t, "plan_drift.json")
	findings := AnalyzeDrift(p)
	if len(findings) != 2 {
		t.Fatalf("drift findings = %d, want 2", len(findings))
	}
	// Deleted-outside-terraform must rank first (critical).
	if findings[0].Address != "aws_db_instance.reports" || findings[0].Severity != SeverityCritical {
		t.Errorf("first drift finding = %+v", findings[0])
	}
	if findings[1].Severity != SeverityMedium {
		t.Errorf("modified drift severity = %s, want MEDIUM", findings[1].Severity)
	}
	if len(findings[1].ChangedKeys) != 1 || findings[1].ChangedKeys[0] != "ingress" {
		t.Errorf("drifted keys = %v", findings[1].ChangedKeys)
	}
}

func TestUnsupportedFormatVersionRejected(t *testing.T) {
	input := `{"format_version":"2.0","resource_changes":[{"address":"a.b","mode":"managed","type":"a","name":"b","change":{"actions":["create"]}}]}`
	if _, err := ParsePlan([]byte(input)); err == nil {
		t.Fatal("format_version 2.0 must be rejected")
	}
}

func TestStatusWarnings(t *testing.T) {
	f := false
	if w := (&Plan{Complete: &f}).StatusWarnings(); len(w) != 1 {
		t.Errorf("complete=false warnings = %v", w)
	}
	if w := (&Plan{Applyable: &f}).StatusWarnings(); len(w) != 1 {
		t.Errorf("applyable=false warnings = %v", w)
	}
	if w := (&Plan{}).StatusWarnings(); len(w) != 0 {
		t.Errorf("absent fields must not warn: %v", w)
	}
}

func TestSensitiveTopLevelKeys(t *testing.T) {
	c := &Change{
		BeforeSensitive: []byte(`{"password":true,"name":false}`),
		AfterSensitive:  []byte(`{"credentials":{"inner":true},"tags":false}`),
	}
	keys := c.SensitiveTopLevelKeys()
	if !keys["password"] || !keys["credentials"] {
		t.Errorf("keys = %v, want password and credentials", keys)
	}
	if keys["name"] || keys["tags"] {
		t.Errorf("false-masked keys marked sensitive: %v", keys)
	}
	if len((&Change{BeforeSensitive: []byte(`false`)}).SensitiveTopLevelKeys()) != 0 {
		t.Error("scalar false mask must yield no keys")
	}
}

func TestSecretLikeKey(t *testing.T) {
	for _, k := range []string{"password", "master_password", "api_key", "client_secret", "user_data", "connection_string"} {
		if !SecretLikeKey(k) {
			t.Errorf("SecretLikeKey(%s) = false", k)
		}
	}
	for _, k := range []string{"instance_type", "tags", "engine_version"} {
		if SecretLikeKey(k) {
			t.Errorf("SecretLikeKey(%s) = true", k)
		}
	}
}

func TestLooksProdSegments(t *testing.T) {
	prod := []string{"aws_db_instance.prod_main", "module.production.aws_s3_bucket.x", "aws_instance.live-web"}
	for _, a := range prod {
		if !looksProd(a) {
			t.Errorf("looksProd(%s) = false", a)
		}
	}
	notProd := []string{"aws_s3_bucket.product_catalog", "aws_sqs_queue.delivery_queue", "aws_instance.reproduce_bug"}
	for _, a := range notProd {
		if looksProd(a) {
			t.Errorf("looksProd(%s) = true (substring false positive)", a)
		}
	}
}

func TestUpdateEscalations(t *testing.T) {
	p := &Plan{FormatVersion: "1.2", ResourceChanges: []ResourceChange{{
		Address: "aws_db_instance.x", Mode: "managed", Type: "aws_db_instance",
		Change: &Change{
			Actions: []string{"update"},
			Before:  []byte(`{"deletion_protection":true,"publicly_accessible":false}`),
			After:   []byte(`{"deletion_protection":false,"publicly_accessible":true}`),
		},
	}}}
	findings := Analyze(p)
	if len(findings) != 1 {
		t.Fatalf("findings = %d", len(findings))
	}
	if findings[0].Severity != SeverityHigh {
		t.Errorf("risky update severity = %s, want HIGH", findings[0].Severity)
	}
	for _, want := range []string{"deletion protection", "PUBLICLY ACCESSIBLE"} {
		if !containsStr(findings[0].Title, want) {
			t.Errorf("title missing %q: %s", want, findings[0].Title)
		}
	}
}

func containsStr(h, n string) bool {
	return len(h) >= len(n) && strings.Contains(h, n)
}

func TestStatefulType(t *testing.T) {
	stateful := []string{"aws_db_instance", "aws_s3_bucket", "google_sql_database_instance", "azurerm_storage_account", "aws_ebs_volume", "aws_dynamodb_table"}
	for _, s := range stateful {
		if !StatefulType(s) {
			t.Errorf("StatefulType(%s) = false, want true", s)
		}
	}
	stateless := []string{"aws_iam_role", "aws_security_group", "null_resource", "local_file"}
	for _, s := range stateless {
		if StatefulType(s) {
			t.Errorf("StatefulType(%s) = true, want false", s)
		}
	}
}
