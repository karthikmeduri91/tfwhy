// Package render prints tfwhy output to the terminal with minimal,
// dependency-free ANSI styling. Respects NO_COLOR and --no-color.
package render

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/karthikmeduri91/tfwhy/internal/tf"
)

// Renderer writes styled output.
type Renderer struct {
	Out   io.Writer
	Color bool
}

// New builds a renderer; color is off when NO_COLOR is set, when the
// user passed --no-color, or when stdout is not a terminal.
func New(noColorFlag bool) *Renderer {
	color := !noColorFlag && os.Getenv("NO_COLOR") == ""
	if fi, err := os.Stdout.Stat(); err == nil {
		if fi.Mode()&os.ModeCharDevice == 0 {
			color = false
		}
	}
	return &Renderer{Out: os.Stdout, Color: color}
}

const (
	reset   = "\x1b[0m"
	bold    = "\x1b[1m"
	dim     = "\x1b[2m"
	red     = "\x1b[31m"
	green   = "\x1b[32m"
	yellow  = "\x1b[33m"
	magenta = "\x1b[35m"
	cyan    = "\x1b[36m"
	bgRed   = "\x1b[41;97m"
)

func (r *Renderer) c(code, s string) string {
	if !r.Color {
		return s
	}
	return code + s + reset
}

// SeverityTag renders a colored severity label.
func (r *Renderer) SeverityTag(s tf.Severity) string {
	label := fmt.Sprintf("[%s]", s)
	switch s {
	case tf.SeverityCritical:
		return r.c(bgRed, label)
	case tf.SeverityHigh:
		return r.c(red+bold, label)
	case tf.SeverityMedium:
		return r.c(yellow, label)
	case tf.SeverityLow:
		return r.c(green, label)
	default:
		return r.c(dim, label)
	}
}

// Header prints the tool banner line.
func (r *Renderer) Header(text string) {
	fmt.Fprintln(r.Out, r.c(bold+cyan, "tfwhy"), r.c(dim, "· "+text))
	fmt.Fprintln(r.Out)
}

// Summary prints the change-count line.
func (r *Renderer) Summary(counts map[tf.Action]int) {
	parts := []string{
		r.c(green, fmt.Sprintf("+%d create", counts[tf.ActionCreate])),
		r.c(yellow, fmt.Sprintf("~%d update", counts[tf.ActionUpdate])),
		r.c(magenta, fmt.Sprintf("±%d replace", counts[tf.ActionReplace])),
		r.c(red, fmt.Sprintf("-%d destroy", counts[tf.ActionDelete])),
	}
	fmt.Fprintln(r.Out, strings.Join(parts, r.c(dim, "  |  ")))
	fmt.Fprintln(r.Out)
}

// Findings prints the risk-engine findings list.
func (r *Renderer) Findings(findings []tf.Finding) {
	if len(findings) == 0 {
		fmt.Fprintln(r.Out, r.c(green, "✓ No changes — infrastructure matches the configuration."))
		return
	}
	for _, f := range findings {
		fmt.Fprintf(r.Out, "%s %s\n", r.SeverityTag(f.Severity), r.c(bold, f.Title))
		if f.Detail != "" {
			fmt.Fprintf(r.Out, "    %s\n", f.Detail)
		}
	}
	fmt.Fprintln(r.Out)
}

// SourceRef prints a file:line pointer under a finding.
func (r *Renderer) SourceRef(file string, line int) {
	fmt.Fprintf(r.Out, "    %s\n", r.c(dim, fmt.Sprintf("↳ %s:%d", file, line)))
}

// Section prints a section header.
func (r *Renderer) Section(title string) {
	fmt.Fprintln(r.Out, r.c(bold, "── "+title+" "+strings.Repeat("─", max(0, 60-len(title)))))
	fmt.Fprintln(r.Out)
}

// Narrative prints LLM output with light markdown styling (headers
// and bullets), wrapped as-is otherwise.
func (r *Renderer) Narrative(text string) {
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "### "), strings.HasPrefix(trimmed, "## "), strings.HasPrefix(trimmed, "# "):
			fmt.Fprintln(r.Out, r.c(bold+cyan, strings.TrimLeft(trimmed, "# ")))
		case strings.HasPrefix(trimmed, "- "), strings.HasPrefix(trimmed, "* "):
			fmt.Fprintln(r.Out, "  •"+line[strings.Index(line, trimmed)+1:])
		default:
			fmt.Fprintln(r.Out, line)
		}
	}
	fmt.Fprintln(r.Out)
}

// Warning prints a prominent plan-status warning line.
func (r *Renderer) Warning(text string) {
	fmt.Fprintf(r.Out, "%s %s\n\n", r.c(bgRed, "[WARNING]"), r.c(bold, text))
}

// Note prints a dim informational line.
func (r *Renderer) Note(text string) {
	fmt.Fprintln(r.Out, r.c(dim, text))
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
