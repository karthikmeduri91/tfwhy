package tf

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Runner locates and invokes the terraform or tofu binary.
type Runner struct {
	Binary string // resolved executable path or name
	Dir    string // working directory (the terraform project)
}

// NewRunner finds terraform or tofu on PATH (preferring whichever the
// project's lock file suggests) rooted at dir. An explicit binary
// (from --binary) wins.
func NewRunner(dir, explicit string) (*Runner, error) {
	if dir == "" {
		dir = "."
	}
	if explicit != "" {
		path, err := exec.LookPath(explicit)
		if err != nil {
			return nil, fmt.Errorf("binary %q not found on PATH", explicit)
		}
		return &Runner{Binary: path, Dir: dir}, nil
	}
	candidates := []string{"terraform", "tofu"}
	// If the project was initialized with OpenTofu, prefer tofu.
	if data, err := os.ReadFile(filepath.Join(dir, ".terraform", "terraform.tfstate")); err == nil {
		if strings.Contains(string(data), "opentofu") {
			candidates = []string{"tofu", "terraform"}
		}
	}
	for _, c := range candidates {
		if path, err := exec.LookPath(c); err == nil {
			return &Runner{Binary: path, Dir: dir}, nil
		}
	}
	return nil, fmt.Errorf("neither terraform nor tofu found on PATH (install one, or pass --binary)")
}

// run executes the binary with args and returns stdout; stderr is
// included in the error on failure.
func (r *Runner) run(args ...string) ([]byte, error) {
	cmd := exec.Command(r.Binary, args...)
	cmd.Dir = r.Dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		return stdout.Bytes(), fmt.Errorf("%s %s failed: %w\n%s",
			filepath.Base(r.Binary), strings.Join(args, " "), err, stderr.String())
	}
	return stdout.Bytes(), nil
}

// ShowPlanJSON runs `show -json <planfile>` and returns the JSON.
func (r *Runner) ShowPlanJSON(planfile string) ([]byte, error) {
	return r.run("show", "-json", planfile)
}

// PlanJSON creates a plan and returns its full JSON representation.
// refreshOnly narrates drift instead of config changes. State locking
// stays ENABLED (a review tool must not plan against state that
// another operation is mutating); lockTimeout, when non-empty, is
// passed through as -lock-timeout.
// It writes the plan to a temp file, converts via show -json, and
// removes the temp file.
func (r *Runner) PlanJSON(refreshOnly bool, lockTimeout string) ([]byte, error) {
	tmp, err := os.CreateTemp("", "tfwhy-*.tfplan")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	args := []string{"plan", "-input=false", "-out=" + tmpPath}
	if lockTimeout != "" {
		args = append(args, "-lock-timeout="+lockTimeout)
	}
	if refreshOnly {
		args = append(args, "-refresh-only")
	}
	if _, err := r.run(args...); err != nil {
		return nil, err
	}
	return r.ShowPlanJSON(tmpPath)
}

// LooksLikeBinaryPlan sniffs whether a file is a binary .tfplan
// (a zip archive) rather than JSON/text.
func LooksLikeBinaryPlan(data []byte) bool {
	return len(data) >= 4 && data[0] == 'P' && data[1] == 'K'
}
