package decode

import "regexp"

// Terraform error output can echo credential material: a provider
// rejecting a password may quote it, URLs can embed tokens, and TRACE
// logs can dump request headers. Everything LLM-bound passes through
// ScrubSecrets first. Patterns favor precision over recall — the
// structured plan path has its own mask-based redaction; this is the
// last line of defense for free-form text.
var secretPatterns = []*regexp.Regexp{
	// PEM private keys / certificates (multi-line)
	regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*(?:PRIVATE KEY|CERTIFICATE)-----.*?-----END [A-Z ]*(?:PRIVATE KEY|CERTIFICATE)-----`),
	// AWS access key IDs and (heuristic) secret keys
	regexp.MustCompile(`\b(?:AKIA|ASIA|AGPA|AIDA|AROA|ANPA)[0-9A-Z]{16}\b`),
	regexp.MustCompile(`(?i)aws_secret_access_key\s*[=:]\s*\S+`),
	// GitHub / GitLab / Slack / OpenAI / Anthropic tokens
	regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{36,}\b`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}\b`),
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`),
	// JWTs
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
	// Authorization headers and bearer tokens
	regexp.MustCompile(`(?i)\b(?:authorization|x-api-key)\s*[=:]\s*\S(?:.*\S)?`),
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{16,}`),
	// key=value / key: "value" assignments for credential-smelling keys.
	// ':' requires a quoted value so AWS error codes like
	// "ExpiredToken: The security token..." stay readable.
	regexp.MustCompile(`(?i)\b[A-Za-z0-9_.-]*(?:password|passwd|secret|token|api_key|apikey|private_key|credential|client_secret|access_key|connection_string)[A-Za-z0-9_.-]*["']?\s*(?:=\s*\S+|:\s*["']\S+)`),
	// credentials embedded in URLs (user:pass@host)
	regexp.MustCompile(`\b[a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:[^/\s@]+@`),
}

// ScrubSecrets replaces recognizable credential material in free-form
// text with a redaction marker.
func ScrubSecrets(text string) string {
	for _, re := range secretPatterns {
		text = re.ReplaceAllString(text, "[REDACTED-SECRET]")
	}
	return text
}
