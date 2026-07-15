// Package decode recognizes common terraform/tofu error signatures and
// explains their real cause — which is often not the line the error
// points at. It works fully offline; the LLM (when configured) adds a
// narrative on top.
package decode

import (
	"regexp"
	"strings"
)

// Explanation is one decoded error.
type Explanation struct {
	Pattern string // human name of the matched signature
	Cause   string
	Fix     string
	// Broad marks signatures whose pattern can also match unrelated
	// failures; presented as "likely" rather than certain.
	Broad bool
}

type rule struct {
	name string
	re   *regexp.Regexp
	cause,
	fix string
	broad bool
}

// broadRules lists signatures whose regexes are wide enough to
// misdiagnose; their explanations carry a confidence caveat.
var broadRules = map[string]bool{
	"resource already exists":       true,
	"timeout waiting for resource":  true,
	"quota / limit exceeded":        true,
	"invalid index / element count": true,
	"invalid for_each argument":     true,
}

var rules = []rule{
	{
		name: "state lock",
		re:   regexp.MustCompile(`(?i)Error acquiring the state lock|state blob is already locked|ConditionalCheckFailedException`),
		cause: "Another terraform process (or a crashed one) holds the state lock. The lock info in the error shows who/when.",
		fix:   "If the other run is genuinely finished/crashed, run `terraform force-unlock <LOCK_ID>` with the ID from the error. Never force-unlock while a real apply is running.",
	},
	{
		name: "provider produced inconsistent final plan",
		re:   regexp.MustCompile(`(?i)Provider produced inconsistent final plan`),
		cause: "A provider bug: the value the provider returned at apply time differs from what it promised at plan time. This is not caused by your configuration.",
		fix:   "Usually re-running `terraform apply` succeeds. If it persists, upgrade the provider; check its GitHub issues for the attribute named in the error.",
	},
	{
		name: "cycle error",
		re:   regexp.MustCompile(`(?i)Error: Cycle:`),
		cause: "Two or more resources reference each other, directly or through depends_on, forming a dependency loop. The cycle list in the error is the loop.",
		fix:   "Break the loop: remove a depends_on, or split the mutual reference (e.g. attach a security-group rule with a separate aws_security_group_rule resource instead of inline rules).",
	},
	{
		name: "unsupported/unexpected attribute",
		re:   regexp.MustCompile(`(?i)Unsupported argument|An argument named "[^"]+" is not expected here`),
		cause: "The argument doesn't exist in this provider/module version's schema — often the docs you read are for a newer (or older) version than the one your lock file pins.",
		fix:   "Check the pinned version in .terraform.lock.hcl against the registry docs for that exact version; upgrade with `terraform init -upgrade` if the argument is newer.",
	},
	{
		name: "unsupported block type",
		re:   regexp.MustCompile(`(?i)Blocks of type "[^"]+" are not expected here|Unsupported block type`),
		cause: "The nested block isn't valid at this position for this provider version — or it's an attribute that should use `=` (attribute syntax) rather than block syntax.",
		fix:   "Compare against the provider docs for your pinned version; some fields switched between block and attribute syntax across major provider versions (e.g. many AWS v3→v4 changes).",
	},
	{
		name: "reference to undeclared resource/variable",
		re:   regexp.MustCompile(`(?i)Reference to undeclared (resource|input variable|module|local value)`),
		cause: "Something references a name that isn't declared in this module. Terraform configs are directory-scoped: a variable declared in another folder doesn't exist here.",
		fix:   "Declare the missing variable/resource in this module, pass it in via module arguments, or fix the typo in the reference.",
	},
	{
		name: "backend initialization / migration",
		re:   regexp.MustCompile(`(?i)Backend initialization required|Backend configuration changed|Error: Initial configuration of the requested backend`),
		cause: "The backend block changed (or the working directory was never initialized), so terraform's local metadata doesn't match the configuration.",
		fix:   "Run `terraform init` — add `-migrate-state` to move existing state to the new backend, or `-reconfigure` to switch without migrating (careful: -reconfigure abandons the old state location).",
	},
	{
		name: "provider registry / checksum",
		re:   regexp.MustCompile(`(?i)Failed to query available provider packages|does not match any of the checksums|Failed to install provider`),
		cause: "Provider download or verification failed — network/proxy issues, a registry outage, or a lock file created on a different OS/architecture that lacks hashes for this platform.",
		fix:   "For checksum mismatches run `terraform providers lock -platform=linux_amd64 -platform=darwin_arm64 ...` (list every platform your team/CI uses) and commit the updated lock file.",
	},
	{
		name: "expired / invalid cloud credentials",
		re:   regexp.MustCompile(`(?i)ExpiredToken|InvalidClientTokenId|no valid credential sources|AuthorizationFailed|invalid_grant|credentials.*(expired|not found)|error validating provider credentials`),
		cause: "The cloud provider rejected your credentials. The HCL pointed at in the error is usually fine — the session token/profile behind it has expired or isn't visible to terraform.",
		fix:   "Re-authenticate (e.g. `aws sso login`, `az login`, `gcloud auth application-default login`) or check AWS_PROFILE/ARM_*/GOOGLE_* environment variables in the shell running terraform.",
	},
	{
		name: "resource already exists",
		re:   regexp.MustCompile(`(?i)(already exists|EntityAlreadyExists|Conflict.*exists|A resource with the ID .* already exists)`),
		cause: "The real object exists in the cloud but is not in this workspace's state, so terraform tried to create it again. Common after a failed apply, a state file loss, or when two configs manage the same name.",
		fix:   "Import it: add an `import` block (Terraform >=1.5) or run `terraform import <address> <id>` — or delete the stray object if it's genuinely unmanaged.",
	},
	{
		name: "inconsistent dependency lock file",
		re:   regexp.MustCompile(`(?i)Inconsistent dependency lock file|to update the locked dependency`),
		cause: "required_providers version constraints changed but .terraform.lock.hcl still pins the old selection.",
		fix:   "Run `terraform init -upgrade` and commit the refreshed .terraform.lock.hcl.",
	},
	{
		name: "saved plan is stale",
		re:   regexp.MustCompile(`(?i)Saved plan is stale|plan file can no longer be applied`),
		cause: "The state changed between `terraform plan -out` and `terraform apply <planfile>` — someone/something else applied first.",
		fix:   "Re-run plan and apply the fresh plan file. In CI, keep plan and apply in the same job or protect them with state locking and short gaps.",
	},
	{
		name: "invalid for_each argument",
		re:   regexp.MustCompile(`(?i)Invalid for_each argument|will be known only after apply`),
		cause: "for_each/count depends on a value that isn't known until after apply (e.g. an ID of a resource being created in the same run), and terraform must know instance keys at plan time.",
		fix:   "Key for_each on values known at plan time (names/tags you define, not generated IDs), or split into two applies with `-target` as a last resort.",
	},
	{
		name: "invalid index / element count",
		re:   regexp.MustCompile(`(?i)Invalid index|The given key does not identify an element|index out of range`),
		cause: "An expression indexes a list/map element that doesn't exist — often after count shrank, a for_each key was removed, or a data source returned fewer results than expected.",
		fix:   "Guard with try()/lookup() with defaults, or fix the upstream count/for_each so the element exists.",
	},
	{
		name: "timeout waiting for resource",
		re:   regexp.MustCompile(`(?i)timeout while waiting for|context deadline exceeded|Error waiting for.*(create|delete|update)`),
		cause: "The cloud operation didn't reach the expected status within the provider's timeout — slow provisioning, a dependency not ready, or the operation actually failed asynchronously in the cloud.",
		fix:   "Check the resource's real status in the cloud console first. If it just needs longer, add a `timeouts {}` block; if it failed, the cloud-side event log has the real error.",
	},
	{
		name: "quota / limit exceeded",
		re:   regexp.MustCompile(`(?i)LimitExceeded|QuotaExceeded|quota.*exceeded|VcpuLimitExceeded|TooManyRequests|throttl`),
		cause: "The cloud account hit a service quota or API rate limit — nothing is wrong with the HCL.",
		fix:   "Request a quota increase for the named limit, or add -parallelism=<n> to slow terraform's API call rate.",
	},
	{
		name: "unreadable module source",
		re:   regexp.MustCompile(`(?i)Failed to download module|Could not download module|Unreadable module directory`),
		cause: "The module source can't be fetched — bad relative path, missing git credentials/SSH key, or a moved/renamed repository.",
		fix:   "Verify the source path/URL, and that the shell running terraform can `git clone` it directly. Re-run `terraform init` after fixing.",
	},
	{
		name: "state schema newer than binary",
		re:   regexp.MustCompile(`(?i)state snapshot was created by Terraform v|which is newer than current|unsupported state file format`),
		cause: "Someone ran a newer terraform/tofu version against this state; state format is forward-incompatible, so your older binary refuses it.",
		fix:   "Upgrade your local binary to at least the version in the error, and pin a shared version for the team (required_version + tenv/tfenv or a container image).",
	},
}

// Decode scans error text and returns explanations for every matched
// signature, in rule order.
func Decode(text string) []Explanation {
	var out []Explanation
	for _, r := range rules {
		if r.re.MatchString(text) {
			out = append(out, Explanation{Pattern: r.name, Cause: r.cause, Fix: r.fix, Broad: broadRules[r.name]})
		}
	}
	return out
}

// ExtractDiagnostics pulls the "Error:" blocks out of raw terraform
// output so prompts stay small even when fed a full TRACE log.
func ExtractDiagnostics(text string) string {
	lines := strings.Split(text, "\n")
	var kept []string
	capturing := false
	blanks := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(stripANSI(line))
		switch {
		case strings.HasPrefix(trimmed, "Error:") || strings.HasPrefix(trimmed, "│ Error:") ||
			strings.HasPrefix(trimmed, "Warning:") || strings.HasPrefix(trimmed, "╷"):
			capturing = true
			blanks = 0
		case capturing && trimmed == "":
			blanks++
			if blanks > 2 {
				capturing = false
			}
		}
		if capturing {
			kept = append(kept, stripANSI(line))
		}
	}
	if len(kept) == 0 {
		// no structured diagnostics found; return the tail of the log
		const tail = 4000
		if len(text) > tail {
			return text[len(text)-tail:]
		}
		return text
	}
	return strings.Join(kept, "\n")
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }
