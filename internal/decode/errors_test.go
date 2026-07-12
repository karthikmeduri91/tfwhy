package decode

import (
	"strings"
	"testing"
)

func TestDecodeKnownSignatures(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		pattern string
	}{
		{"state lock", "Error acquiring the state lock\nLock Info:\n  ID: 1234", "state lock"},
		{"expired aws creds", "Error: error validating provider credentials: ExpiredToken: The security token included in the request is expired", "expired / invalid cloud credentials"},
		{"cycle", "Error: Cycle: aws_security_group.a, aws_security_group.b", "cycle error"},
		{"unsupported argument", `Error: Unsupported argument\n  on main.tf line 47: An argument named "instance_typ" is not expected here.`, "unsupported/unexpected attribute"},
		{"checksum", "Error: Failed to install provider\n... does not match any of the checksums recorded in the dependency lock file", "provider registry / checksum"},
		{"already exists", "Error: creating S3 Bucket (acme-logs): BucketAlreadyExists ... already exists", "resource already exists"},
		{"stale plan", "Error: Saved plan is stale", "saved plan is stale"},
		{"for_each unknown", `Error: Invalid for_each argument ... will be known only after apply`, "invalid for_each argument"},
		{"inconsistent final plan", "Error: Provider produced inconsistent final plan", "provider produced inconsistent final plan"},
		{"quota", "Error: creating EC2 Instance: VcpuLimitExceeded: You have requested more vCPU capacity", "quota / limit exceeded"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			matches := Decode(c.input)
			found := false
			for _, m := range matches {
				if m.Pattern == c.pattern {
					found = true
					if m.Cause == "" || m.Fix == "" {
						t.Error("match has empty cause or fix")
					}
				}
			}
			if !found {
				t.Errorf("expected pattern %q, got %v", c.pattern, matches)
			}
		})
	}
}

func TestDecodeNoMatch(t *testing.T) {
	if got := Decode("everything is fine, apply complete"); len(got) != 0 {
		t.Errorf("unexpected matches: %v", got)
	}
}

func TestExtractDiagnostics(t *testing.T) {
	log := strings.Join([]string{
		"aws_instance.web: Creating...",
		"aws_instance.web: Still creating... [10s elapsed]",
		"",
		"Error: creating EC2 Instance: InvalidAMIID.NotFound",
		"",
		"  on main.tf line 12, in resource \"aws_instance\" \"web\":",
		"  12: resource \"aws_instance\" \"web\" {",
		"",
		"",
		"",
		"unrelated trailing noise line",
	}, "\n")
	got := ExtractDiagnostics(log)
	if !strings.Contains(got, "InvalidAMIID.NotFound") || !strings.Contains(got, "main.tf line 12") {
		t.Errorf("diagnostics missing content:\n%s", got)
	}
	if strings.Contains(got, "Still creating") || strings.Contains(got, "trailing noise") {
		t.Errorf("diagnostics kept noise:\n%s", got)
	}
}

func TestExtractDiagnosticsStripsANSI(t *testing.T) {
	log := "\x1b[31mError: boom\x1b[0m\n  detail line"
	got := ExtractDiagnostics(log)
	if strings.Contains(got, "\x1b[") {
		t.Errorf("ANSI codes not stripped: %q", got)
	}
	if !strings.Contains(got, "Error: boom") {
		t.Errorf("lost error text: %q", got)
	}
}

func TestExtractDiagnosticsFallsBackToTail(t *testing.T) {
	log := strings.Repeat("x", 5000) + "FINAL"
	got := ExtractDiagnostics(log)
	if len(got) > 4100 || !strings.HasSuffix(got, "FINAL") {
		t.Errorf("tail fallback wrong: len=%d", len(got))
	}
}
