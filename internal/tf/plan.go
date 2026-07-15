// Package tf parses the machine-readable JSON output of
// `terraform show -json` / `terraform plan -json` (also OpenTofu).
package tf

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Plan is a minimal, dependency-free projection of the Terraform plan
// JSON representation (format_version 1.x). Only the fields tfwhy needs.
type Plan struct {
	FormatVersion    string           `json:"format_version"`
	TerraformVersion string           `json:"terraform_version"`
	ResourceChanges  []ResourceChange `json:"resource_changes"`
	ResourceDrift    []ResourceChange `json:"resource_drift"`
	OutputChanges    map[string]*Change `json:"output_changes"`
	Errored          bool             `json:"errored"`
	// Complete/Applyable are pointers: absent in plans from older
	// terraform versions, which must not read as false.
	Complete  *bool `json:"complete"`
	Applyable *bool `json:"applyable"`
}

// StatusWarnings returns human-readable warnings for plans that must
// not be trusted as a full picture of what apply would do. Consumers
// of the plan JSON format are expected to enforce these (see the
// Terraform JSON format documentation).
func (p *Plan) StatusWarnings() []string {
	var w []string
	if p.Complete != nil && !*p.Complete {
		w = append(w, "This plan is INCOMPLETE (complete=false): terraform deferred some changes (e.g. -target or unknown values). More changes than shown here may be needed.")
	}
	if p.Applyable != nil && !*p.Applyable {
		w = append(w, "This plan is NOT APPLYABLE (applyable=false): terraform reports it cannot be applied as-is.")
	}
	return w
}

// ResourceChange describes the planned change to one resource instance.
type ResourceChange struct {
	Address       string  `json:"address"`
	ModuleAddress string  `json:"module_address"`
	Mode          string  `json:"mode"` // "managed" or "data"
	Type          string  `json:"type"`
	Name          string  `json:"name"`
	ProviderName  string  `json:"provider_name"`
	ActionReason  string  `json:"action_reason"`
	Change        *Change `json:"change"`
}

// Change holds the before/after values and the planned actions.
type Change struct {
	Actions      []string        `json:"actions"`
	Before       json.RawMessage `json:"before"`
	After        json.RawMessage `json:"after"`
	AfterUnknown json.RawMessage `json:"after_unknown"`
	// BeforeSensitive/AfterSensitive mirror before/after but hold
	// true (or structures containing true) where values are secret.
	// terraform show -json emits sensitive values in PLAINTEXT and
	// expects consumers to apply these masks themselves.
	BeforeSensitive json.RawMessage `json:"before_sensitive"`
	AfterSensitive  json.RawMessage `json:"after_sensitive"`
	ReplacePaths    [][]interface{} `json:"replace_paths"`
	Importing       *struct {
		ID string `json:"id"`
	} `json:"importing"`
}

// SensitiveTopLevelKeys returns the top-level attribute names flagged
// sensitive by either mask. A key whose mask is `true`, or a nested
// structure containing `true` anywhere, is treated as sensitive in
// full (conservative: masks contain only booleans and structure).
func (c *Change) SensitiveTopLevelKeys() map[string]bool {
	out := map[string]bool{}
	if c == nil {
		return out
	}
	for _, mask := range []json.RawMessage{c.BeforeSensitive, c.AfterSensitive} {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(mask, &m); err != nil {
			continue
		}
		for k, v := range m {
			s := strings.TrimSpace(string(v))
			if s == "true" || ((strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[")) && strings.Contains(s, "true")) {
				out[k] = true
			}
		}
	}
	return out
}

// secretKeyRe flags attribute names that smell like credentials, used
// as defense in depth on top of terraform's sensitivity masks (which
// depend on providers marking fields correctly).
var secretKeyRe = regexp.MustCompile(`(?i)(password|passwd|secret|token|private_key|privatekey|api_key|apikey|credential|client_secret|access_key|connection_string|certificate|user_data)`)

// SecretLikeKey reports whether an attribute name looks like it holds
// a credential regardless of provider sensitivity metadata.
func SecretLikeKey(name string) bool {
	return secretKeyRe.MatchString(name)
}

// Action is the normalized single action for a change.
type Action string

const (
	ActionNoop    Action = "no-op"
	ActionCreate  Action = "create"
	ActionUpdate  Action = "update"
	ActionDelete  Action = "delete"
	ActionReplace Action = "replace"
	ActionRead    Action = "read"
	ActionForget  Action = "forget"
	ActionImport  Action = "import"
)

// NormalizedAction collapses the actions array into one Action.
// ["delete","create"] and ["create","delete"] both mean replace.
func (c *Change) NormalizedAction() Action {
	if c == nil || len(c.Actions) == 0 {
		return ActionNoop
	}
	if len(c.Actions) == 2 {
		has := map[string]bool{}
		for _, a := range c.Actions {
			has[a] = true
		}
		if has["create"] && has["delete"] {
			return ActionReplace
		}
	}
	switch c.Actions[0] {
	case "no-op":
		return ActionNoop
	case "create":
		return ActionCreate
	case "update":
		return ActionUpdate
	case "delete":
		return ActionDelete
	case "read":
		return ActionRead
	case "forget":
		return ActionForget
	}
	return Action(c.Actions[0])
}

// ReplacePathStrings renders replace_paths entries like
// [["engine_version"],["subnet_id"]] as ["engine_version", "subnet_id"].
func (c *Change) ReplacePathStrings() []string {
	if c == nil {
		return nil
	}
	out := make([]string, 0, len(c.ReplacePaths))
	for _, path := range c.ReplacePaths {
		parts := make([]string, 0, len(path))
		for _, seg := range path {
			switch v := seg.(type) {
			case string:
				parts = append(parts, v)
			case float64:
				parts = append(parts, fmt.Sprintf("[%d]", int(v)))
			default:
				parts = append(parts, fmt.Sprintf("%v", v))
			}
		}
		out = append(out, strings.Join(parts, "."))
	}
	return out
}

// decodeBOM strips a UTF-8 BOM or converts UTF-16 (LE/BE) input to
// UTF-8. Windows shells (PowerShell's Out-File in particular) love to
// add these to redirected terraform output.
func decodeBOM(data []byte) []byte {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		return data[3:]
	}
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE { // UTF-16 LE
		u16 := make([]rune, 0, len(data)/2)
		for i := 2; i+1 < len(data); i += 2 {
			u16 = append(u16, rune(uint16(data[i])|uint16(data[i+1])<<8))
		}
		return []byte(string(u16))
	}
	if len(data) >= 2 && data[0] == 0xFE && data[1] == 0xFF { // UTF-16 BE
		u16 := make([]rune, 0, len(data)/2)
		for i := 2; i+1 < len(data); i += 2 {
			u16 = append(u16, rune(uint16(data[i])<<8|uint16(data[i+1])))
		}
		return []byte(string(u16))
	}
	return data
}

// ParsePlan decodes a plan JSON document produced by
// `terraform show -json <planfile>` or a full `terraform plan -json`
// streaming log (JSON lines). It auto-detects which of the two it got.
func ParsePlan(data []byte) (*Plan, error) {
	data = decodeBOM(data)
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, fmt.Errorf("empty input: expected terraform plan JSON")
	}
	// JSON-lines stream from `terraform plan -json`? Those emit one object
	// per line with a "@message"/"type" field and no "format_version" root.
	if strings.HasPrefix(trimmed, "{") {
		var probe map[string]json.RawMessage
		firstLine := trimmed
		if idx := strings.IndexByte(trimmed, '\n'); idx > 0 {
			firstLine = trimmed[:idx]
		}
		if err := json.Unmarshal([]byte(firstLine), &probe); err == nil {
			if _, isStream := probe["@message"]; isStream {
				return parsePlanStream(trimmed)
			}
		}
	}

	var p Plan
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("could not parse plan JSON: %w (is this the output of `terraform show -json tfplan`?)", err)
	}
	if p.FormatVersion == "" && len(p.ResourceChanges) == 0 && len(p.ResourceDrift) == 0 {
		return nil, fmt.Errorf("input parsed as JSON but does not look like a terraform plan (no format_version or resource_changes)")
	}
	if major, _, found := strings.Cut(p.FormatVersion, "."); found || p.FormatVersion != "" {
		if major != "1" {
			return nil, fmt.Errorf("unsupported plan format_version %q: tfwhy understands major version 1 only — a newer tfwhy release may support it", p.FormatVersion)
		}
	}
	return &p, nil
}

// streamEvent is one line of `terraform plan -json` machine-readable UI.
type streamEvent struct {
	Type   string `json:"type"`
	Change *struct {
		Resource struct {
			Addr         string `json:"addr"`
			Module       string `json:"module"`
			Resource     string `json:"resource"`
			ResourceType string `json:"resource_type"`
			ResourceName string `json:"resource_name"`
		} `json:"resource"`
		Action string `json:"action"`
		Reason string `json:"reason"`
	} `json:"change"`
	Diagnostic *Diagnostic `json:"diagnostic"`
}

// Diagnostic is a terraform machine-readable diagnostic (errors/warnings).
type Diagnostic struct {
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
	Detail   string `json:"detail"`
	Range    *struct {
		Filename string `json:"filename"`
		Start    struct {
			Line int `json:"line"`
		} `json:"start"`
	} `json:"range"`
}

// parsePlanStream converts a `terraform plan -json` JSON-lines log into a
// Plan. The stream carries less detail than show -json (no before/after,
// no replace_paths), but enough for a useful explanation.
func parsePlanStream(text string) (*Plan, error) {
	p := &Plan{FormatVersion: "stream"}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var ev streamEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "planned_change", "resource_drift":
			if ev.Change == nil {
				continue
			}
			var actions []string
			switch ev.Change.Action {
			case "replace":
				actions = []string{"delete", "create"}
			case "noop":
				actions = []string{"no-op"}
			default:
				actions = []string{ev.Change.Action}
			}
			rc := ResourceChange{
				Address:       ev.Change.Resource.Addr,
				ModuleAddress: ev.Change.Resource.Module,
				Mode:          "managed",
				Type:          ev.Change.Resource.ResourceType,
				Name:          ev.Change.Resource.ResourceName,
				ActionReason:  ev.Change.Reason,
				Change:        &Change{Actions: actions},
			}
			if ev.Type == "resource_drift" {
				p.ResourceDrift = append(p.ResourceDrift, rc)
			} else {
				p.ResourceChanges = append(p.ResourceChanges, rc)
			}
		case "diagnostic":
			if ev.Diagnostic != nil && ev.Diagnostic.Severity == "error" {
				p.Errored = true
			}
		}
	}
	return p, nil
}

// ChangeCounts tallies changes by normalized action, skipping no-ops
// and data reads.
func (p *Plan) ChangeCounts() map[Action]int {
	counts := map[Action]int{}
	for i := range p.ResourceChanges {
		rc := &p.ResourceChanges[i]
		if rc.Mode == "data" {
			continue
		}
		a := rc.Change.NormalizedAction()
		if a == ActionNoop || a == ActionRead {
			continue
		}
		counts[a]++
	}
	return counts
}
