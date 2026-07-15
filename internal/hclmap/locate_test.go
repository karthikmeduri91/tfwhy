package hclmap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildIndexAndLookup(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.tf"), `resource "aws_db_instance" "main" {
  engine_version = "16.1"
  instance_class = "db.t3.medium"
}

data "aws_ami" "ubuntu" {
  most_recent = true
}

module "network" {
  source = "./modules/network"
}
`)
	writeFile(t, filepath.Join(dir, "modules", "network", "main.tf"), `resource "aws_vpc" "this" {
  cidr_block = "10.0.0.0/16"
}
`)

	idx, err := BuildIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	if idx.Len() != 4 {
		t.Errorf("indexed %d blocks, want 4", idx.Len())
	}

	blk, ok := idx.Lookup("aws_db_instance.main")
	if !ok {
		t.Fatal("aws_db_instance.main not found")
	}
	if blk.Line != 1 || blk.EndLine != 4 {
		t.Errorf("block range = %d-%d, want 1-4", blk.Line, blk.EndLine)
	}
	if want := `engine_version = "16.1"`; !strings.Contains(blk.Source, want) {
		t.Errorf("source missing %q:\n%s", want, blk.Source)
	}

	// Instance keys and module prefixes are stripped.
	if _, ok := idx.Lookup(`module.whatever.aws_db_instance.main[0]`); !ok {
		t.Error("module-prefixed indexed lookup failed")
	}
	if _, ok := idx.Lookup(`data.aws_ami.ubuntu`); !ok {
		t.Error("data source lookup failed")
	}
	if _, ok := idx.Lookup("module.network"); !ok {
		t.Error("module block lookup failed")
	}
	if _, ok := idx.Lookup("aws_vpc.this"); !ok {
		t.Error("local module resource lookup failed")
	}
	if _, ok := idx.Lookup("aws_nonexistent.x"); ok {
		t.Error("nonexistent lookup should fail")
	}
}

func TestAmbiguousBlocksReturnNoMatch(t *testing.T) {
	dir := t.TempDir()
	// The same type.name in two different local modules: Lookup must
	// refuse to guess which one a module-prefixed address refers to.
	writeFile(t, filepath.Join(dir, "modules", "a", "main.tf"), `resource "aws_instance" "web" {
  instance_type = "t3.small"
}
`)
	writeFile(t, filepath.Join(dir, "modules", "b", "main.tf"), `resource "aws_instance" "web" {
  instance_type = "t3.large"
}
`)
	writeFile(t, filepath.Join(dir, "main.tf"), `resource "aws_iam_role" "unique" {
  name = "r"
}
`)
	idx, err := BuildIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := idx.Lookup("module.a.aws_instance.web"); ok {
		t.Error("ambiguous lookup must return no match, not a guess")
	}
	if _, ok := idx.Lookup("aws_iam_role.unique"); !ok {
		t.Error("unambiguous lookup should still work")
	}
}

func TestBuildIndexToleratesBrokenFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "broken.tf"), `resource "aws_x" "y" { unterminated = "`)
	writeFile(t, filepath.Join(dir, "good.tf"), `resource "aws_iam_role" "ok" {
  name = "ok"
}
`)
	idx, err := BuildIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := idx.Lookup("aws_iam_role.ok"); !ok {
		t.Error("good file should still be indexed when a sibling is broken")
	}
}
