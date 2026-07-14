package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/karthikmeduri91/tfwhy/internal/hclmap"
	"github.com/karthikmeduri91/tfwhy/internal/llm"
	"github.com/karthikmeduri91/tfwhy/internal/render"
	"github.com/karthikmeduri91/tfwhy/internal/retrieve"
	"github.com/karthikmeduri91/tfwhy/internal/tf"
)

const contextBudgetBytes = 48 * 1024

var explainCmd = &cobra.Command{
	Use:   "explain [planfile|plan.json|-]",
	Short: "Explain what a plan will do, ranked by risk",
	Long: `Explain a Terraform/OpenTofu plan in plain English.

Input can be:
  (nothing)   run 'plan' in --chdir and explain the result
  tfplan      a saved binary plan file (converted via 'show -json')
  plan.json   the output of 'terraform show -json tfplan'
  -           read plan JSON from stdin`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		plan, err := acquirePlan(args, false)
		if err != nil {
			return err
		}
		return explainPlan(plan, false)
	},
}

// acquirePlan gets plan JSON from the argument, stdin, or by running
// terraform itself, and parses it.
func acquirePlan(args []string, refreshOnly bool) (*tf.Plan, error) {
	var data []byte
	var err error
	switch {
	case len(args) == 1 && args[0] == "-":
		data, err = io.ReadAll(os.Stdin)
		if err != nil {
			return nil, fmt.Errorf("reading stdin: %w", err)
		}
	case len(args) == 1:
		data, err = os.ReadFile(args[0])
		if err != nil {
			return nil, err
		}
		if tf.LooksLikeBinaryPlan(data) {
			runner, rerr := tf.NewRunner(flagChdir, flagBinary)
			if rerr != nil {
				return nil, fmt.Errorf("%s looks like a binary plan file; converting it needs terraform/tofu: %w", args[0], rerr)
			}
			data, err = runner.ShowPlanJSON(args[0])
			if err != nil {
				return nil, err
			}
		}
	default:
		// No arg: if stdin is piped, read it; otherwise run plan ourselves.
		if fi, _ := os.Stdin.Stat(); fi != nil && fi.Mode()&os.ModeCharDevice == 0 {
			data, err = io.ReadAll(os.Stdin)
			if err != nil {
				return nil, fmt.Errorf("reading stdin: %w", err)
			}
		}
		if len(data) == 0 {
			runner, rerr := tf.NewRunner(flagChdir, flagBinary)
			if rerr != nil {
				return nil, rerr
			}
			fmt.Fprintln(os.Stderr, "tfwhy: running plan (this can take a moment)...")
			data, err = runner.PlanJSON(refreshOnly)
			if err != nil {
				return nil, err
			}
		}
	}
	return tf.ParsePlan(data)
}

// explainPlan runs the risk engine + optional LLM narrative and prints.
func explainPlan(plan *tf.Plan, driftMode bool) error {
	var findings []tf.Finding
	if driftMode {
		findings = tf.AnalyzeDrift(plan)
	} else {
		findings = tf.Analyze(plan)
	}

	idx, _ := hclmap.BuildIndex(flagChdir) // best-effort; nil-safe below
	rctx := retrieve.Build(plan, findings, idx, contextBudgetBytes)

	if flagJSON {
		return emitJSON(plan, findings)
	}

	r := render.New(flagNoColor)
	if driftMode {
		r.Header("drift report")
		if len(findings) == 0 {
			r.Findings(nil)
			fmt.Fprintln(r.Out)
			r.Note("No drift detected: real infrastructure matches the state.")
			return nil
		}
	} else {
		r.Header("plan explanation")
		r.Summary(plan.ChangeCounts())
	}

	for _, f := range findings {
		fmt.Fprintf(r.Out, "%s %s\n", r.SeverityTag(f.Severity), f.Title)
		if f.Detail != "" {
			fmt.Fprintf(r.Out, "    %s\n", f.Detail)
		}
		if idx != nil {
			if blk, ok := idx.Lookup(f.Address); ok {
				r.SourceRef(blk.File, blk.Line)
			}
		}
	}
	fmt.Fprintln(r.Out)

	if flagOffline {
		r.Note("(offline mode: risk engine only, no LLM narrative)")
		return nil
	}

	client := llm.Detect(flagProvider, flagModel)
	if !client.Available() {
		r.Note("No LLM configured — set ANTHROPIC_API_KEY / OPENAI_API_KEY, run Ollama locally, or pass --provider. Showing risk engine results only.")
		return nil
	}

	system := planSystemPrompt
	if driftMode {
		system = driftSystemPrompt
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	fmt.Fprintf(os.Stderr, "tfwhy: asking %s (%s)...\n", client.Provider, client.Model)
	answer, err := client.Complete(ctx, system, rctx.RenderPrompt())
	if err != nil {
		r.Note("LLM call failed: " + err.Error())
		r.Note("Risk engine results above are still valid.")
		return nil
	}
	r.Section("What this really means")
	r.Narrative(answer)
	return nil
}

func emitJSON(plan *tf.Plan, findings []tf.Finding) error {
	type finding struct {
		Severity     string   `json:"severity"`
		Address      string   `json:"address"`
		Type         string   `json:"type"`
		Action       string   `json:"action"`
		Title        string   `json:"title"`
		Detail       string   `json:"detail,omitempty"`
		ReplacePaths []string `json:"replace_paths,omitempty"`
		Stateful     bool     `json:"stateful"`
	}
	out := struct {
		Counts   map[tf.Action]int `json:"counts"`
		Findings []finding         `json:"findings"`
	}{Counts: plan.ChangeCounts()}
	for _, f := range findings {
		out.Findings = append(out.Findings, finding{
			Severity: f.Severity.String(), Address: f.Address, Type: f.Type,
			Action: string(f.Action), Title: f.Title, Detail: f.Detail,
			ReplacePaths: f.ReplacePaths, Stateful: f.Stateful,
		})
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

const planSystemPrompt = `You are tfwhy, an expert Terraform/OpenTofu reviewer. You receive a
pre-analyzed plan: a summary, risk findings sorted most-severe first, attribute
diffs, and the HCL blocks involved.

Write a concise plain-English explanation for an engineer about to run apply:
1. Lead with the single most important consequence of this plan (data loss,
   downtime, or "this is routine").
2. For each destroy/replace: say WHY it happens (name the forcing attribute)
   and give the concrete fix or mitigation — lifecycle prevent_destroy,
   create_before_destroy, moved blocks, ignore_changes, or "this is expected".
3. Keep updates/creates to one line each unless risky.
Be specific to the evidence given. Never invent resources not shown. Use
short paragraphs and bullets, no preamble.`

const driftSystemPrompt = `You are tfwhy, an expert Terraform/OpenTofu reviewer. You receive drift
findings: resources whose real-world state changed OUTSIDE of terraform,
with the drifted attributes.

Explain for each: what changed, the most likely cause (manual console edit,
another automation, provider default change), whether the next apply will
revert it, and what to do — accept the drift (update config / ignore_changes)
or revert it (apply). Lead with the riskiest drift. Be concise, no preamble.`
