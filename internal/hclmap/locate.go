// Package hclmap maps resource addresses from a plan back to the HCL
// source blocks that declare them, so findings can point at file:line
// and the LLM can see the exact configuration involved.
package hclmap

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// Block is one located resource/data/module block.
type Block struct {
	Address  string // e.g. aws_db_instance.main (no module prefix, no index)
	File     string
	Line     int
	EndLine  int
	Source   string // raw HCL source of the block
}

// Index holds all blocks found in a directory of .tf files.
type Index struct {
	blocks map[string]Block
}

// indexKey strips module paths and instance keys from a full resource
// address: module.db.aws_db_instance.main[0] -> aws_db_instance.main.
var instanceKeyRe = regexp.MustCompile(`\[[^\]]*\]`)

func indexKey(address string) string {
	addr := instanceKeyRe.ReplaceAllString(address, "")
	parts := strings.Split(addr, ".")
	// walk past module.<name> pairs
	for len(parts) > 2 && parts[0] == "module" {
		parts = parts[2:]
	}
	return strings.Join(parts, ".")
}

// BuildIndex parses every .tf file directly inside dir (and one level of
// a local modules/ subtree) and records resource/data/module blocks.
// Parse errors are tolerated: files that fail to parse are skipped.
func BuildIndex(dir string) (*Index, error) {
	idx := &Index{blocks: map[string]Block{}}
	dirs := []string{dir}
	// include local modules one level deep (common layout: ./modules/<x>)
	entries, _ := os.ReadDir(filepath.Join(dir, "modules"))
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(dir, "modules", e.Name()))
		}
	}
	for _, d := range dirs {
		files, err := filepath.Glob(filepath.Join(d, "*.tf"))
		if err != nil {
			continue
		}
		for _, f := range files {
			idx.addFile(f)
		}
	}
	if len(idx.blocks) == 0 {
		return idx, fmt.Errorf("no resource blocks found in %s", dir)
	}
	return idx, nil
}

func (idx *Index) addFile(path string) {
	src, err := os.ReadFile(path)
	if err != nil {
		return
	}
	file, diags := hclsyntax.ParseConfig(src, path, hcl.Pos{Line: 1, Column: 1})
	if file == nil {
		return
	}
	_ = diags // tolerate partial parses; hclsyntax still returns a body
	body, ok := file.Body.(*hclsyntax.Body)
	if !ok {
		return
	}
	lines := strings.Split(string(src), "\n")
	for _, blk := range body.Blocks {
		var key string
		switch blk.Type {
		case "resource":
			if len(blk.Labels) == 2 {
				key = blk.Labels[0] + "." + blk.Labels[1]
			}
		case "data":
			if len(blk.Labels) == 2 {
				key = "data." + blk.Labels[0] + "." + blk.Labels[1]
			}
		case "module":
			if len(blk.Labels) == 1 {
				key = "module." + blk.Labels[0]
			}
		}
		if key == "" {
			continue
		}
		start := blk.Range().Start.Line
		end := blk.Range().End.Line
		if end > len(lines) {
			end = len(lines)
		}
		idx.blocks[key] = Block{
			Address: key,
			File:    path,
			Line:    start,
			EndLine: end,
			Source:  strings.Join(lines[start-1:end], "\n"),
		}
	}
}

// Lookup finds the block declaring the given full resource address.
func (idx *Index) Lookup(address string) (Block, bool) {
	b, ok := idx.blocks[indexKey(address)]
	return b, ok
}

// Len returns the number of indexed blocks.
func (idx *Index) Len() int { return len(idx.blocks) }
