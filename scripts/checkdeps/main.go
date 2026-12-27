// Package main verifies architectural import boundaries declared in Issue #1 and AGENTS.md.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

const modulePrefix = "github.com/wax0629/cangting-agent/"

type pkgInfo struct {
	ImportPath   string   `json:"ImportPath"`
	Imports      []string `json:"Imports"`
	TestImports  []string `json:"TestImports"`
	XTestImports []string `json:"XTestImports"`
}

func main() {
	tagSets := [][]string{
		nil,
		{"-tags=eval"},
		{"-tags=eval_agent"},
	}

	seenViolations := make(map[string]struct{})
	var violations []string
	for _, tags := range tagSets {
		args := append([]string{"list"}, tags...)
		args = append(args, "-json", "./...")
		cmd := exec.Command("go", args...)
		cmd.Stderr = os.Stderr
		out, err := cmd.StdoutPipe()
		if err != nil {
			fatalf("pipe go list (%v): %v", tags, err)
		}
		if err := cmd.Start(); err != nil {
			fatalf("start go list (%v): %v", tags, err)
		}

		dec := json.NewDecoder(out)
		for {
			var p pkgInfo
			if err := dec.Decode(&p); err != nil {
				if err == io.EOF {
					break
				}
				fatalf("decode go list (%v): %v", tags, err)
			}
			all := make([]string, 0, len(p.Imports)+len(p.TestImports)+len(p.XTestImports))
			all = append(all, p.Imports...)
			all = append(all, p.TestImports...)
			all = append(all, p.XTestImports...)
			for _, imp := range all {
				if msg := checkEdge(p.ImportPath, imp); msg != "" {
					if _, dup := seenViolations[msg]; !dup {
						seenViolations[msg] = struct{}{}
						violations = append(violations, msg)
					}
				}
			}
		}
		if err := cmd.Wait(); err != nil {
			fatalf("go list (%v) failed: %v", tags, err)
		}
	}
	if len(violations) > 0 {
		for _, v := range violations {
			fmt.Fprintln(os.Stderr, "checkdeps violation:", v)
		}
		os.Exit(1)
	}
}

func checkEdge(from, to string) string {
	rel := strings.TrimPrefix(from, modulePrefix)
	switch {
	case rel == "internal/workspace" || strings.HasPrefix(rel, "internal/workspace/"):
		if strings.HasPrefix(to, "github.com/wax0629/eri") || to == "net/http" {
			return fmt.Sprintf("%s must remain zero-LLM and zero-HTTP (imported %s)", rel, to)
		}
		if strings.HasPrefix(to, modulePrefix+"internal/guard") ||
			strings.HasPrefix(to, modulePrefix+"internal/agent") ||
			strings.HasPrefix(to, modulePrefix+"internal/server") ||
			strings.HasPrefix(to, modulePrefix+"evals") {
			return fmt.Sprintf("%s must not import upper layer %s", rel, to)
		}
	case rel == "internal/guard" || strings.HasPrefix(rel, "internal/guard/"):
		if to == "github.com/wax0629/eri/pkg/core/store" || strings.HasPrefix(to, "github.com/wax0629/eri/pkg/core/store/") {
			return fmt.Sprintf("%s is physically isolated from session chat history and must not import %s", rel, to)
		}
		if strings.HasPrefix(to, modulePrefix+"internal/agent") ||
			strings.HasPrefix(to, modulePrefix+"internal/server") ||
			strings.HasPrefix(to, modulePrefix+"evals") {
			return fmt.Sprintf("%s must not import upper layer %s", rel, to)
		}
	case rel == "internal/agent" || strings.HasPrefix(rel, "internal/agent/"):
		if strings.HasPrefix(to, modulePrefix+"internal/server") ||
			strings.HasPrefix(to, modulePrefix+"evals") {
			return fmt.Sprintf("%s must not import upper layer %s", rel, to)
		}
	case rel == "evals" || strings.HasPrefix(rel, "evals/"):
		if strings.HasPrefix(to, modulePrefix+"internal/") ||
			strings.HasPrefix(to, modulePrefix+"cmd/") ||
			strings.HasPrefix(to, modulePrefix+"scripts/") {
			return fmt.Sprintf("%s is an external black-box harness and must not import %s", rel, to)
		}
	}
	return ""
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
