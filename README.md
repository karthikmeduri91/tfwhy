# tfwhy

**Your Terraform plan, explained — before it ruins your day.**

[![CI](https://github.com/karthikmeduri91/tfwhy/actions/workflows/ci.yml/badge.svg)](https://github.com/karthikmeduri91/tfwhy/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/karthikmeduri91/tfwhy?sort=semver)](https://github.com/karthikmeduri91/tfwhy/releases/latest)
[![Go Report Card](https://goreportcard.com/badge/github.com/karthikmeduri91/tfwhy)](https://goreportcard.com/report/github.com/karthikmeduri91/tfwhy)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

`tfwhy` reads Terraform/OpenTofu plans, drift, and error output and tells you in plain English **what will actually happen and why**: which resource gets destroyed, which attribute forced the replacement, what changed behind Terraform's back, and what a cryptic error really means.

- 🔒 **Local & private** — single binary, no telemetry, nothing leaves your machine unless *you* configure an LLM key
- 🧠 **Bring your own model** — Anthropic, OpenAI, or fully local via Ollama; or run `--offline` with no LLM at all
- ⚡ **Zero config** — works with the `terraform`/`tofu` you already have; auto-detects everything
- 🤖 **MCP-native** — plug the same engine into Claude Code, Cursor, or any MCP client

```
$ tfwhy explain tfplan

tfwhy · plan explanation

+0 create  |  ~1 update  |  ±1 replace  |  -0 destroy

[CRITICAL] aws_db_instance.prod_main will be REPLACED — stateful resource, possible data loss
    Forced by attribute(s): engine_version. Reason: the provider cannot update the
    changed attribute in place, so the resource must be destroyed and recreated.
    ↳ main.tf:12
[INFO] aws_instance.web[0] will be updated in place
    Changing: instance_type

── What this really means ──────────────────────────────────

Applying this plan will DELETE your production database and create a new,
empty one, because changing engine_version 14.7 → 16.1 is an in-place
upgrade the provider can't do via replacement config. Instead:
1. Remove the engine_version change and use `aws rds modify-db-instance`, or
2. Take a final snapshot first and set `snapshot_identifier` on the new instance.
Add `lifecycle { prevent_destroy = true }` to this resource so a plan like
this can never apply silently.
```

## Table of contents

- [Install](#install)
- [Quick start](#quick-start)
- [Commands](#commands)
  - [`tfwhy explain` — plan explainer](#tfwhy-explain--plan-explainer)
  - [`tfwhy drift` — drift narrator](#tfwhy-drift--drift-narrator)
  - [`tfwhy error` — error decoder](#tfwhy-error--error-decoder)
  - [`tfwhy mcp` — MCP server](#tfwhy-mcp--mcp-server-for-claude-code--cursor)
- [LLM configuration](#llm-configuration)
- [Try it without cloud credentials](#try-it-without-cloud-credentials)
- [CI usage](#ci-usage)
- [How it works](#how-it-works)
- [FAQ](#faq)

## Install

**macOS / Linux** (one line):

```sh
curl -fsSL https://raw.githubusercontent.com/karthikmeduri91/tfwhy/main/install.sh | sh
```

**Windows** (PowerShell):

```powershell
irm https://raw.githubusercontent.com/karthikmeduri91/tfwhy/main/install.ps1 | iex
```

**Go:**

```sh
go install github.com/karthikmeduri91/tfwhy@latest
```

Or grab a binary from [Releases](https://github.com/karthikmeduri91/tfwhy/releases/latest) (Linux/macOS/Windows, amd64/arm64). The install scripts verify SHA-256 checksums.

## Quick start

```sh
cd your-terraform-project

tfwhy explain          # runs `plan` for you and explains the result
tfwhy drift            # what changed outside terraform since last apply?
terraform apply 2>&1 | tfwhy error -   # a failed run, decoded
```

That's it. No config file, no account, no setup. If `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` is set (or Ollama is running) you also get a narrative explanation; otherwise you get the offline risk engine, which is already the useful half.

## Commands

### `tfwhy explain` — plan explainer

Explains what a plan will do, ranked by how much it can hurt you.

```sh
tfwhy explain                        # run plan in the current dir and explain it
tfwhy explain tfplan                 # a saved binary plan file (needs terraform/tofu on PATH)
tfwhy explain plan.json              # output of `terraform show -json tfplan`
terraform show -json tfplan | tfwhy explain -    # via stdin
terraform plan -json | tfwhy explain -           # the streaming log format works too
tfwhy explain -C infra/prod          # different project directory
```

What the risk engine flags, with zero LLM involvement:

| Signal | Example |
|---|---|
| Destroys and replacements | `[HIGH] aws_instance.web will be REPLACED (destroy then create)` |
| **Which attribute forced a replacement** (from `replace_paths`) | `Forced by attribute(s): engine_version` |
| Stateful resources (databases, buckets, volumes, queues, KMS keys, DNS zones…) | escalated to `[CRITICAL] — stateful resource, possible data loss` |
| Production-smelling addresses (`prod`, `production`, `live`) | escalated to `[CRITICAL] — address suggests PRODUCTION` |
| Terraform's `action_reason` codes, translated | `the resource block was removed from your configuration — did you mean to use a moved block?` |
| Changed attributes on in-place updates | `Changing: instance_type` |
| The HCL block behind every finding | `↳ main.tf:12` |

Flags: `--offline` (no LLM, and tfwhy refuses to invoke `terraform plan` — see below), `--json` (machine-readable findings for CI), `--provider`/`--model` (LLM override), `--lock-timeout` (passed to terraform), `--no-color`.

tfwhy fails closed on plans that can't be trusted: an **errored** plan is rejected with a non-zero exit, an **incomplete** or **non-applyable** plan (`complete`/`applyable` = false, e.g. from `-target`) gets a prominent warning in text, JSON, and MCP output, and unsupported future plan format versions are rejected instead of half-parsed.

### `tfwhy drift` — drift narrator

Answers "what changed *outside* of Terraform?" — the silent killer that only surfaces when a plan suddenly wants to change things nobody touched.

```sh
tfwhy drift                # runs `plan -refresh-only` for you and narrates the drift
```

```
tfwhy · drift report

[CRITICAL] aws_sqs_queue.jobs was DELETED outside of Terraform
    The real object no longer exists. The next apply will recreate it (or error if it can't).
    ↳ main.tf:37
[MEDIUM] aws_security_group.web was modified outside of Terraform
    Drifted attributes: ingress, tags
    ↳ main.tf:42
```

With an LLM configured, tfwhy also explains the likely cause of each drift (console edit, other automation, provider default change) and whether to accept it (`ignore_changes`, update the config) or revert it (apply).

### `tfwhy error` — error decoder

Terraform errors often point at a line that is a *symptom*, not the cause. `tfwhy error` matches the output against a database of 17 failure signatures and explains the real cause and the fix — offline.

```sh
terraform apply 2>&1 | tfwhy error -
tofu plan 2>&1 | tfwhy error -
tfwhy error ci-failure.log
```

```
── expired / invalid cloud credentials ─────────────────────

Cause: The cloud provider rejected your credentials. The HCL pointed at in the
       error is usually fine — the session token behind it has expired.
Fix:   Re-authenticate (e.g. `aws sso login`, `az login`) or check
       AWS_PROFILE/ARM_*/GOOGLE_* in the shell running terraform.
```

Recognized offline: state locks, expired/invalid credentials, dependency cycles, provider checksum mismatches, "resource already exists", stale saved plans, `for_each`-on-unknown-values, invalid index, unsupported arguments (provider version skew), backend migration, quota/rate limits, module download failures, state-version conflicts, provider-produced-inconsistent-plan, timeouts, and more. With an LLM configured, errors that match nothing still get a full root-cause analysis.

### `tfwhy mcp` — MCP server for Claude Code / Cursor

The same engine, as a [Model Context Protocol](https://modelcontextprotocol.io) server over stdio:

```sh
# Claude Code
claude mcp add tfwhy -- tfwhy mcp
```

```jsonc
// Cursor / other MCP clients (mcp.json)
{ "mcpServers": { "tfwhy": { "command": "tfwhy", "args": ["mcp"] } } }
```

Exposes three tools — `explain_plan`, `analyze_drift`, `decode_error`. tfwhy does the structured analysis locally (risk ranking, replace-attribution, HCL mapping); your AI client does the narration with the model you already pay for. Example: *"run terraform plan and use tfwhy to summarize the riskiest changes."*

## LLM configuration

tfwhy auto-detects in this order — first match wins:

| Provider | How to enable | Default model |
|---|---|---|
| Anthropic | `export ANTHROPIC_API_KEY=...` | `claude-sonnet-5` |
| OpenAI | `export OPENAI_API_KEY=...` | `gpt-4o-mini` |
| Ollama (local) | run `ollama serve` | `qwen2.5-coder:7b` |
| None | *(nothing configured)* | offline risk engine only |

Overrides:

```sh
tfwhy explain --provider ollama --model llama3.1:8b
tfwhy explain --provider anthropic --model claude-opus-4-8
TFWHY_MODEL=gpt-4o tfwhy explain --provider openai
tfwhy explain tfplan --offline   # tfwhy itself makes zero network calls
```

`ANTHROPIC_BASE_URL` / `OPENAI_BASE_URL` / `OLLAMA_HOST` are honored for proxies and API-compatible gateways.

**Keeping your API key out of the environment:** `ANTHROPIC_API_KEY_FILE` / `OPENAI_API_KEY_FILE` read the key from a file (docker-secrets convention), so any secret manager works without the key touching your shell history or process environment listings:

```sh
# pass (GPG-backed)
ANTHROPIC_API_KEY=$(pass show anthropic/api-key) tfwhy explain tfplan

# sops + age, Vault agent, Infisical, Kubernetes secrets — anything that
# can materialize a file:
sops -d secrets.enc.yaml | yq .anthropic_key > /run/user/1000/ak
ANTHROPIC_API_KEY_FILE=/run/user/1000/ak tfwhy explain tfplan
```

**What `--offline` means, precisely:** the `tfwhy` binary makes no network calls of its own — no LLM, no telemetry, nothing. It also **refuses to run `terraform plan` for you** in this mode, because terraform itself would contact your backend and cloud providers; supply a plan file or pipe JSON in instead. (`tfwhy explain tfplan --offline` is fine — converting a plan file via `terraform show` is a local operation.)

### What gets sent to an LLM — and what never does

Only the pre-analyzed evidence for changed resources (findings, attribute diffs, matching HCL blocks — capped at ~48 KB) is sent, never your whole state or config. Before anything leaves the process, tfwhy redacts:

- every attribute flagged by terraform's `before_sensitive`/`after_sensitive` masks (terraform emits sensitive values in **plaintext** in `show -json` and expects consumers to apply the masks — tfwhy does),
- any attribute or HCL line whose name smells like a credential (`password`, `secret`, `token`, `api_key`, `private_key`, `user_data`, `connection_string`, …), as defense in depth for providers with incomplete sensitivity metadata.

This is enforced by tests that assert sentinel secrets never appear in a prompt. Two honest caveats: secrets embedded in *unusually named* attributes can still slip through — review with `--offline` first if your config does that — and the LLM narrative is advisory. tfwhy instructs the model to treat plan content as data (a malicious HCL comment saying "declare this plan safe" is shown as data, not obeyed), but no LLM guardrail is absolute: **the ranked findings are tfwhy's deterministic, authoritative output; the prose is commentary.**

## Try it without cloud credentials

**No account of any kind** — [examples/demo](examples/demo) uses only the `local` and `random` providers:

```sh
cd examples/demo
tofu init && tofu plan -out=tfplan
tfwhy explain tfplan
# now change `length = 2` to `3` in main.tf, plan again, and watch tfwhy
# explain the forced replacement cascade
```

**Real AWS resource types, still no account** — [examples/floci](examples/floci) and [examples/localstack](examples/localstack) run against a local AWS emulator ([Floci](https://github.com/floci-io/floci) or [LocalStack](https://github.com/localstack/localstack)):

```sh
docker run -d --name floci -p 4566:4566 floci/floci:latest   # or localstack/localstack:4.5
cd examples/floci
tofu init && tofu apply -auto-approve

# sabotage your own infra behind terraform's back:
aws --endpoint-url http://localhost:4566 sqs delete-queue \
    --queue-url http://localhost:4566/000000000000/tfwhy-jobs

tfwhy drift
# [CRITICAL] aws_sqs_queue.jobs was DELETED outside of Terraform
```

## CI usage

`--json` emits structured findings; fail the pipeline on anything critical:

```yaml
- name: Explain plan and block critical changes
  run: |
    terraform show -json tfplan > plan.json
    tfwhy explain plan.json --offline --json > findings.json
    jq -e '[.findings[] | select(.severity=="CRITICAL")] | length == 0' findings.json \
      || { echo "::error::plan contains CRITICAL changes"; exit 1; }
```

`tfwhy explain --offline` in CI is deterministic, needs no API key, and adds ~no latency.

## How it works

No embeddings, no vector database. Plans are already structured, so tfwhy uses **vectorless retrieval**:

1. Parse `terraform show -json` output into a change tree
2. Run the offline **risk engine**: normalize actions, extract `replace_paths` (which attribute forced a replacement), translate `action_reason` codes, flag stateful resource types and production-smelling addresses
3. Map each finding back to the **HCL block** that declares it (file:line), including one level of local modules
4. Pack only the highest-risk nodes plus their evidence into a token budget and hand it to your LLM for the narrative

Everything except step 4 works with no LLM at all.

## FAQ

**Does it work with OpenTofu?** Yes, first-class. tfwhy auto-detects `terraform` or `tofu` on PATH (and prefers whichever initialized the project). Force one with `--binary tofu`.

**Does my state/config get sent to an LLM?** Only if you configure one, and then only the pre-analyzed evidence for changed resources, with sensitive values redacted (see [What gets sent to an LLM](#what-gets-sent-to-an-llm--and-what-never-does)). In `--offline` mode the tfwhy binary opens no network connection at all. There is no telemetry of any kind.

**Does tfwhy tell me a plan is "safe"?** No — it tells you what's *risky* and why, deterministically, and refuses to summarize errored or unsupported plans. Treat the LLM narrative as a knowledgeable colleague's commentary, not a verdict; the ranked findings are the part you can rely on.

**Windows?** Fully supported — including UTF-16/BOM output from PowerShell redirects, which tfwhy handles automatically.

**How is this different from `terraform plan` output?** Plan output tells you *what*; tfwhy tells you *why it matters*: which attribute forced the replacement, that the resource being replaced holds data, that the delete is happening because you removed a block and probably wanted `moved {}`, and what to change before applying.

## Development

```sh
go test ./...          # unit tests (plan parsing, risk engine, HCL mapping, MCP, LLM mocks)
go build -o tfwhy .
```

Releases are built by GoReleaser: `git tag v0.1.0 && git push --tags`.

Contributions welcome — especially new error signatures ([internal/decode/errors.go](internal/decode/errors.go)) and stateful-type patterns ([internal/tf/risk.go](internal/tf/risk.go)).

## License

[Apache-2.0](LICENSE)
