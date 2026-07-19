package decode

import (
	"strings"
	"testing"
)

func TestScrubSecrets(t *testing.T) {
	cases := []struct {
		name  string
		input string
		leak  string // must not survive
		keep  string // must survive
	}{
		{"aws access key", "Error: InvalidClientTokenId: key AKIAIOSFODNN7EXAMPLE rejected", "AKIAIOSFODNN7EXAMPLE", "InvalidClientTokenId"},
		{"github token", "cloning https://x.com: auth ghp_abcdefghijklmnopqrstuvwxyz0123456789 failed", "ghp_abcdef", "cloning"},
		{"password assignment", `Error: provider config invalid: password = "hunter2secret" rejected by server`, "hunter2secret", "provider config invalid"},
		{"bearer", "request had header Bearer abcdef1234567890abcdef, retry", "abcdef1234567890abcdef", "retry"},
		{"jwt", "token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJVadQssw5c expired", "SflKxwRJ", "expired"},
		{"url credentials", "fetching https://admin:s3cr3tpw@registry.example.com/mod failed", "s3cr3tpw", "registry.example.com"},
		{"pem key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----\nhandshake failed", "MIIEowIBAAKCAQEA", "handshake failed"},
		{"slack token", "webhook auth xoxb-123456789012-abcdefghij failed", "xoxb-123456789012", "webhook"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ScrubSecrets(c.input)
			if strings.Contains(got, c.leak) {
				t.Errorf("secret survived scrubbing:\n%s", got)
			}
			if !strings.Contains(got, c.keep) {
				t.Errorf("legitimate content %q lost:\n%s", c.keep, got)
			}
			if !strings.Contains(got, "[REDACTED-SECRET]") {
				t.Errorf("no redaction marker:\n%s", got)
			}
		})
	}
}

func TestScrubSecretsLeavesNormalErrorsAlone(t *testing.T) {
	input := `Error: creating EC2 Instance: InvalidAMIID.NotFound
  on main.tf line 12, in resource "aws_instance" "web":
  instance_type = "t3.small"`
	if got := ScrubSecrets(input); got != input {
		t.Errorf("normal diagnostics were mangled:\n%s", got)
	}
}
