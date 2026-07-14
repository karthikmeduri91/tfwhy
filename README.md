# tfwhy

**Your Terraform plan, explained — before it ruins your day.**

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

## Install

**macOS / Linux** (one line):

```sh
curl -fsSL https://raw.githubusercontent.com/rehomesnap/tfwhy/main/install.sh | sh
```

**Windows** (PowerShell):

```powershell
irm https://raw.githubusercontent.com/rehomesnap/tfwhy/main/install.ps1 | iex
```

**Go:**

```sh
go install github.com/rehomesnap/tfwhy@latest
```

## Usage

### Explain a plan

```sh
tfwhy explain                        # runs plan in the current dir and explains it
tfwhy explain tfplan                 # explain a saved binary plan file
terraform show -json tfplan | tfwhy explain -
tfwhy explain --json                 # machine-readable output for CI
```

### Narrate drift

What changed *outside* of Terraform since the last apply:

```sh
tfwhy drift
```

```
[CRITICAL] aws_db_instance.reports was DELETED outside of Terraform
    The real object no longer exists. The next apply will recreate it (or error if it can't).
[MEDIUM] aws_security_group.web was modified outside of Terraform
    Drifted attributes: ingress
```

### Decode an error

```sh
terraform apply 2>&1 | tfwhy error -
tfwhy error crash.log
```

The offline signature database recognizes 17 classes of failure (state locks, expired credentials, dependency cycles, provider checksum mismatches, "already exists", stale plans, for_each-unknown, quotas, …) and explains the *real* cause — which is often not the line the error points at. With an LLM configured it also handles errors it has never seen.

### Use from Claude Code / Cursor (MCP)

```sh
claude mcp add tfwhy -- tfwhy mcp
```

This exposes `explain_plan`, `analyze_drift`, and `decode_error` as tools. tfwhy does the structured analysis locally; your AI client does the narration.

## LLM configuration

tfwhy auto-detects in this order — first match wins:

| Provider | How to enable | Default model |
|---|---|---|
| Anthropic | `export ANTHROPIC_API_KEY=...` | `claude-sonnet-5` |
| OpenAI | `export OPENAI_API_KEY=...` | `gpt-4o-mini` |
| Ollama (local) | run `ollama serve` | `qwen2.5-coder:7b` |
| None | *(nothing configured)* | offline risk engine only |

Override with `--provider`, `--model` (or `TFWHY_MODEL`), and `ANTHROPIC_BASE_URL` / `OPENAI_BASE_URL` / `OLLAMA_HOST` for proxies and compatible APIs. `--offline` guarantees no network call is ever made.

## How it works

No embeddings, no vector database. Plans are already structured, so tfwhy uses **vectorless retrieval**:

1. Parse `terraform show -json` output into a change tree
2. Run an offline **risk engine**: normalize actions, extract `replace_paths` (which attribute forced a replacement), translate `action_reason` codes, flag stateful resource types (databases, buckets, volumes…) and production-smelling addresses
3. Map each finding back to the **HCL block** that declares it (file:line)
4. Pack only the highest-risk nodes plus their evidence into a token budget and hand it to your LLM for the narrative

Everything except step 4 works with no LLM at all.

## Try it without cloud credentials

```sh
cd examples/demo
tofu init && tofu plan -out=tfplan
tfwhy explain tfplan
```

The demo uses only the `local` and `random` providers — no account needed.

Want real AWS resource types? [examples/floci](examples/floci) and [examples/localstack](examples/localstack) run the same flows against a local AWS emulator — [Floci](https://github.com/floci-io/floci) or [LocalStack](https://github.com/localstack/localstack):

```sh
docker run -d --name floci -p 4566:4566 floci/floci:latest   # or localstack/localstack:4.5
cd examples/floci && tofu init && tofu apply -auto-approve
# now delete a queue / retag the bucket behind terraform's back, then:
tfwhy drift
```

## Development

```sh
go test ./...
go build -o tfwhy .
```

Releases are built by GoReleaser from tags (`git tag v0.1.0 && git push --tags`).

## License

Apache-2.0
