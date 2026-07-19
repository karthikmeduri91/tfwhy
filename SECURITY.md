# Security Policy

## Reporting a vulnerability

Please report vulnerabilities privately via
[GitHub private vulnerability reporting](https://github.com/karthikmeduri91/tfwhy/security/advisories/new)
rather than opening a public issue. You should receive a response within a few
days. Please include a reproduction if you can.

## What tfwhy does with your data

- **No telemetry.** tfwhy never phones home.
- **Network calls** are made only to the LLM provider you configure
  (Anthropic, OpenAI, or a local Ollama). With `--offline`, or with no
  provider configured, the tfwhy binary opens no network connection —
  and `--offline` also refuses to invoke `terraform plan` on your behalf,
  since terraform itself would contact your backend and providers.
- **Sensitive values**: terraform's `before_sensitive`/`after_sensitive`
  masks are applied before any value is rendered or sent anywhere;
  credential-smelling attribute names and HCL lines are redacted as
  defense in depth; and all LLM-bound free-form text (including error
  diagnostics, which can echo secrets) passes through a secret-pattern
  scrubber (AWS keys, GitHub/Slack/OpenAI tokens, JWTs, PEM blocks,
  bearer headers, `password=...` assignments, credentials in URLs).
  Tests assert sentinel secrets never appear in prompts.
- **API keys** are read from environment variables, or from files via
  `ANTHROPIC_API_KEY_FILE` / `OPENAI_API_KEY_FILE` (docker-secrets
  convention) so a secret manager can supply them without putting the
  key in the environment or shell history. Keys are sent only as
  request headers to the configured provider and are never logged.

## Threat model notes

- The LLM narrative is advisory. tfwhy instructs models to treat plan
  content as data (prompt-injection resistance), but no LLM guardrail
  is absolute; the deterministic ranked findings are the authoritative
  output.
- Release binaries are built by GoReleaser in GitHub Actions from the
  tagged source; `checksums.txt` accompanies every release and both
  install scripts fail closed if a checksum is missing or mismatched.
- CI runs `govulncheck` and `gitleaks` on every push; GitHub Actions
  are pinned to commit SHAs; Dependabot watches Go modules and actions.

## Supported versions

Only the latest release receives fixes.
