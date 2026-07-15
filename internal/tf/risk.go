package tf

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Severity ranks how dangerous a planned change is.
type Severity int

const (
	SeverityInfo Severity = iota
	SeverityLow
	SeverityMedium
	SeverityHigh
	SeverityCritical
)

func (s Severity) String() string {
	switch s {
	case SeverityCritical:
		return "CRITICAL"
	case SeverityHigh:
		return "HIGH"
	case SeverityMedium:
		return "MEDIUM"
	case SeverityLow:
		return "LOW"
	default:
		return "INFO"
	}
}

// Finding is one risk-engine observation about a planned change.
type Finding struct {
	Severity     Severity
	Address      string
	Type         string
	Action       Action
	Title        string
	Detail       string
	ReplacePaths []string
	ActionReason string
	Stateful     bool
	// ChangedKeys lists top-level attributes whose value differs
	// between before and after (updates/replaces only).
	ChangedKeys []string
}

// statefulPatterns match resource types that hold data or long-lived
// identity, where destroy means data loss or an outage rather than a
// quick re-create. Matched as substrings of the resource type.
var statefulPatterns = []string{
	// databases
	"db_instance", "rds_", "database", "sql_", "_sql", "aurora", "dynamodb",
	"cosmosdb", "spanner", "bigtable", "redshift", "documentdb", "neptune",
	"elasticache", "memorystore", "memcache", "redis",
	// storage
	"s3_bucket", "storage_bucket", "storage_account", "storage_container",
	"blob", "ebs_volume", "managed_disk", "persistent_disk", "efs_", "fsx",
	"filestore", "netapp", "disk",
	// stateful compute / clusters
	"kafka", "msk_", "kinesis", "eventhub", "pubsub_topic",
	"elasticsearch", "opensearch",
	// identity / networking with sticky identity
	"eip", "static_ip", "public_ip", "kms_key", "key_vault", "secret",
	"certificate", "zone", "hosted_zone", "dns",
}

// StatefulType reports whether a resource type looks like it holds
// state (data) that a destroy would lose.
func StatefulType(resourceType string) bool {
	t := strings.ToLower(resourceType)
	for _, p := range statefulPatterns {
		if strings.Contains(t, p) {
			return true
		}
	}
	return false
}

// prodHints flag addresses/names that smell like production. Matched
// against whole word segments, not substrings, so "product_catalog"
// and "delivery_queue" do not read as production.
var prodHints = map[string]bool{"prod": true, "production": true, "live": true, "prd": true}

var segmentRe = regexp.MustCompile(`[a-z0-9]+`)

func looksProd(address string) bool {
	for _, seg := range segmentRe.FindAllString(strings.ToLower(address), -1) {
		if prodHints[seg] {
			return true
		}
	}
	return false
}

// updateEscalations inspects the changed attributes of an in-place
// update for security- and safety-relevant transitions that deserve
// more than INFO.
func updateEscalations(c *Change, keys []string) []string {
	var before, after map[string]json.RawMessage
	_ = json.Unmarshal(c.Before, &before)
	_ = json.Unmarshal(c.After, &after)
	val := func(m map[string]json.RawMessage, k string) string {
		return strings.TrimSpace(string(m[k]))
	}
	var reasons []string
	for _, k := range keys {
		lk := strings.ToLower(k)
		b, a := val(before, k), val(after, k)
		switch {
		case strings.Contains(lk, "deletion_protection") && b == "true" && a == "false":
			reasons = append(reasons, "deletion protection is being DISABLED")
		case strings.Contains(lk, "force_destroy") && a == "true":
			reasons = append(reasons, "force_destroy is being enabled (a later destroy will not be blocked by contents)")
		case (strings.Contains(lk, "encrypt") || lk == "kms_key_id") && b == "true" && a == "false":
			reasons = append(reasons, "encryption is being DISABLED")
		case strings.Contains(lk, "publicly_accessible") && a == "true":
			reasons = append(reasons, "the resource is being made PUBLICLY ACCESSIBLE")
		case (strings.Contains(a, `"0.0.0.0/0"`) || strings.Contains(a, `"::/0"`)) &&
			!(strings.Contains(b, `"0.0.0.0/0"`) || strings.Contains(b, `"::/0"`)):
			reasons = append(reasons, fmt.Sprintf("%s now allows the whole internet (0.0.0.0/0 or ::/0)", k))
		}
	}
	return reasons
}

// actionReasonText maps terraform action_reason values to plain English.
var actionReasonText = map[string]string{
	"replace_because_tainted":        "the resource is marked as tainted, so Terraform will destroy and recreate it",
	"replace_because_cannot_update":  "the provider cannot update the changed attribute in place, so the resource must be destroyed and recreated",
	"replace_by_request":             "replacement was explicitly requested (e.g. -replace on the command line)",
	"delete_because_no_resource_config": "the resource block was removed from (or renamed in) your configuration — did you mean to use a `moved` block?",
	"delete_because_no_module":       "the module call that contained this resource was removed from your configuration",
	"delete_because_wrong_repetition": "the resource's count/for_each keying changed (e.g. switching between count and for_each) — a `moved` block can often preserve the object",
	"delete_because_count_index":     "the count for this resource shrank, so this index is being destroyed",
	"delete_because_each_key":        "this for_each key no longer exists in the map/set, so this instance is being destroyed",
	"read_because_dependency_pending": "a dependency has pending changes, so this data source will be read during apply",
}

// ActionReasonText translates an action_reason code to plain English,
// falling back to the raw code.
func ActionReasonText(reason string) string {
	if t, ok := actionReasonText[reason]; ok {
		return t
	}
	return reason
}

// changedTopLevelKeys diffs the before/after JSON objects of a change and
// returns the sorted top-level keys whose values differ.
func changedTopLevelKeys(c *Change) []string {
	if c == nil {
		return nil
	}
	var before, after map[string]json.RawMessage
	_ = json.Unmarshal(c.Before, &before)
	_ = json.Unmarshal(c.After, &after)
	if before == nil || after == nil {
		return nil
	}
	keys := map[string]bool{}
	for k, bv := range before {
		av, ok := after[k]
		if !ok || string(bv) != string(av) {
			keys[k] = true
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			keys[k] = true
		}
	}
	out := make([]string, 0, len(keys))
	for k := range keys {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Analyze runs the offline risk engine over a plan and returns findings
// sorted most-severe first.
func Analyze(p *Plan) []Finding {
	var findings []Finding
	for i := range p.ResourceChanges {
		rc := &p.ResourceChanges[i]
		if rc.Mode == "data" {
			continue
		}
		action := rc.Change.NormalizedAction()
		if action == ActionNoop || action == ActionRead {
			continue
		}

		f := Finding{
			Address:      rc.Address,
			Type:         rc.Type,
			Action:       action,
			ReplacePaths: rc.Change.ReplacePathStrings(),
			ActionReason: rc.ActionReason,
			Stateful:     StatefulType(rc.Type),
			ChangedKeys:  changedTopLevelKeys(rc.Change),
		}

		switch action {
		case ActionDelete:
			f.Severity = SeverityHigh
			f.Title = fmt.Sprintf("%s will be DESTROYED", rc.Address)
			if f.Stateful {
				f.Severity = SeverityCritical
				f.Title += " — stateful resource, possible data loss"
			}
			if rc.ActionReason != "" {
				f.Detail = "Reason: " + ActionReasonText(rc.ActionReason)
			}
		case ActionReplace:
			f.Severity = SeverityHigh
			f.Title = fmt.Sprintf("%s will be REPLACED (destroy then create)", rc.Address)
			if f.Stateful {
				f.Severity = SeverityCritical
				f.Title = fmt.Sprintf("%s will be REPLACED — stateful resource, possible data loss", rc.Address)
			}
			var parts []string
			if len(f.ReplacePaths) > 0 {
				parts = append(parts, fmt.Sprintf("Forced by attribute(s): %s.", strings.Join(f.ReplacePaths, ", ")))
			}
			if rc.ActionReason != "" {
				parts = append(parts, "Reason: "+ActionReasonText(rc.ActionReason)+".")
			}
			f.Detail = strings.Join(parts, " ")
		case ActionCreate:
			f.Severity = SeverityLow
			f.Title = fmt.Sprintf("%s will be created", rc.Address)
		case ActionUpdate:
			f.Severity = SeverityInfo
			f.Title = fmt.Sprintf("%s will be updated in place", rc.Address)
			if len(f.ChangedKeys) > 0 {
				f.Detail = "Changing: " + strings.Join(f.ChangedKeys, ", ")
			}
			if reasons := updateEscalations(rc.Change, f.ChangedKeys); len(reasons) > 0 {
				f.Severity = SeverityHigh
				f.Title = fmt.Sprintf("%s will be updated — %s", rc.Address, strings.Join(reasons, "; "))
			}
		case ActionForget:
			f.Severity = SeverityMedium
			f.Title = fmt.Sprintf("%s will be removed from state (not destroyed)", rc.Address)
		case ActionImport:
			f.Severity = SeverityLow
			f.Title = fmt.Sprintf("%s will be imported", rc.Address)
		default:
			f.Severity = SeverityInfo
			f.Title = fmt.Sprintf("%s: %s", rc.Address, action)
		}

		// Production-smelling destroy/replace escalates to critical.
		if (action == ActionDelete || action == ActionReplace) &&
			f.Severity < SeverityCritical && looksProd(rc.Address) {
			f.Severity = SeverityCritical
			f.Title += " — address suggests PRODUCTION"
		}

		findings = append(findings, f)
	}

	sort.SliceStable(findings, func(i, j int) bool {
		return findings[i].Severity > findings[j].Severity
	})
	return findings
}

// AnalyzeDrift produces findings for resource_drift entries
// (changes made outside of Terraform).
func AnalyzeDrift(p *Plan) []Finding {
	var findings []Finding
	for i := range p.ResourceDrift {
		rc := &p.ResourceDrift[i]
		action := rc.Change.NormalizedAction()
		if action == ActionNoop {
			continue
		}
		f := Finding{
			Address:     rc.Address,
			Type:        rc.Type,
			Action:      action,
			Stateful:    StatefulType(rc.Type),
			ChangedKeys: changedTopLevelKeys(rc.Change),
		}
		switch action {
		case ActionDelete:
			f.Severity = SeverityCritical
			f.Title = fmt.Sprintf("%s was DELETED outside of Terraform", rc.Address)
			f.Detail = "The real object no longer exists. The next apply will recreate it (or error if it can't)."
		case ActionUpdate:
			f.Severity = SeverityMedium
			f.Title = fmt.Sprintf("%s was modified outside of Terraform", rc.Address)
			if len(f.ChangedKeys) > 0 {
				f.Detail = "Drifted attributes: " + strings.Join(f.ChangedKeys, ", ")
			}
		default:
			f.Severity = SeverityLow
			f.Title = fmt.Sprintf("%s drifted (%s)", rc.Address, action)
		}
		findings = append(findings, f)
	}
	sort.SliceStable(findings, func(i, j int) bool {
		return findings[i].Severity > findings[j].Severity
	})
	return findings
}
