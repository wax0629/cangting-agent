package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/cangting-agent/internal/workspace/seed"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/tools"
)

func readTestWorkspace(t *testing.T) (*workspace.Manager, string) {
	t.Helper()
	dir := t.TempDir()
	if _, err := seed.EnsureInitialized(dir); err != nil {
		t.Fatalf("seed.EnsureInitialized: %v", err)
	}
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	return mgr, mgr.DataDir()
}

func readTestPlantHiddenAndRuntimeFiles(t *testing.T, root string, sentinel string) {
	t.Helper()
	files := map[string]string{
		"state.db":                                       "SQLITE_FAKE_" + sentinel + "\n",
		".transfer_journal.json":                         `{"sentinel":"` + sentinel + `"}` + "\n",
		"company/.hidden-company.md":                     "hidden company " + sentinel + "\n",
		"projects/CT-26114/.last_diff.json":              `{"summary":"` + sentinel + `"}` + "\n",
		"projects/CT-26114/.transfer_journal.json":       `{"op":"` + sentinel + `"}` + "\n",
		"projects/CT-26114/.tmp-999":                     "temp " + sentinel + "\n",
		"projects/CT-26114/sources/.hidden-source.md":    "hidden source " + sentinel + "\n",
		"projects/CT-26114/.hidden-dir/nested-secret.md": "nested " + sentinel + "\n",
		"projects/CT-26110/.last_diff.json":              `{"summary":"` + sentinel + `"}` + "\n",
		"projects/CT-26110/sources/.tmp-recording-part":  "tmp " + sentinel + "\n",
		"projects/CT-26114/.audits.json":                 `{"records":{"` + sentinel + `":{}}}` + "\n",
	}
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
}

func readTestMarshalInput(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return data
}

func readTestFindTool(t *testing.T, list []core.Tool, name string) core.Tool {
	t.Helper()
	for _, item := range list {
		if item.Name() == name {
			return item
		}
	}
	t.Fatalf("tool %q not found", name)
	return nil
}

func TestNewReadOnlyTools(t *testing.T) {
	t.Run("rejects nil manager", func(t *testing.T) {
		if _, err := NewLSTool(nil); err == nil {
			t.Fatal("expected error for nil manager in NewLSTool")
		}
		if _, err := NewGrepTool(nil); err == nil {
			t.Fatal("expected error for nil manager in NewGrepTool")
		}
		if _, err := NewWorkspaceFileReader(nil); err == nil {
			t.Fatal("expected error for nil manager in NewWorkspaceFileReader")
		}
		if _, err := NewReadOnlyTools(nil); err == nil {
			t.Fatal("expected error for nil manager in NewReadOnlyTools")
		}
	})

	t.Run("constructs validated [ls, grep, read] toolset", func(t *testing.T) {
		mgr, _ := readTestWorkspace(t)
		list, err := NewReadOnlyTools(mgr)
		if err != nil {
			t.Fatalf("NewReadOnlyTools: %v", err)
		}
		wantNames := []string{ToolNameLS, ToolNameGrep, tools.ToolNameRead}
		if len(list) != len(wantNames) {
			t.Fatalf("got %d tools, want %d", len(list), len(wantNames))
		}
		for i, wantName := range wantNames {
			tool := list[i]
			if tool.Name() != wantName {
				t.Fatalf("tool[%d].Name() = %q, want %q", i, tool.Name(), wantName)
			}
			if tool.SideEffect() != core.SideEffectReadOnly {
				t.Fatalf("tool %q side effect = %q, want read_only", wantName, tool.SideEffect())
			}
			if _, ok := tool.(core.CallClassifier); !ok {
				t.Fatalf("tool %q must implement core.CallClassifier", wantName)
			}
			def, err := core.DefinitionOf(tool)
			if err != nil {
				t.Fatalf("core.DefinitionOf(%q): %v", wantName, err)
			}
			if def.SideEffect != core.SideEffectReadOnly {
				t.Fatalf("def %q side effect = %q, want read_only", wantName, def.SideEffect)
			}
			s1 := tool.Schema()
			s1[0] = 'X'
			s2 := tool.Schema()
			if s2[0] != '{' {
				t.Fatalf("tool %q Schema() did not return a defensive clone", wantName)
			}
		}
	})
}

func TestLSTool(t *testing.T) {
	mgr, root := readTestWorkspace(t)
	readTestPlantHiddenAndRuntimeFiles(t, root, "HIDDEN_LS_SECRET")
	list, err := NewReadOnlyTools(mgr)
	if err != nil {
		t.Fatalf("NewReadOnlyTools: %v", err)
	}
	lsT := readTestFindTool(t, list, ToolNameLS)

	t.Run("root enumerates only company and projects", func(t *testing.T) {
		for _, raw := range []json.RawMessage{nil, json.RawMessage(`{}`), json.RawMessage(`{"path":"."}`)} {
			res, err := lsT.Execute(context.Background(), core.Call{ToolName: ToolNameLS, Input: raw})
			if err != nil {
				t.Fatalf("Execute(%s): %v", string(raw), err)
			}
			if res.IsError {
				t.Fatalf("unexpected error result: %s", res.Output)
			}
			if res.Metadata["target"] != "workspace:." {
				t.Fatalf("target = %q, want workspace:.", res.Metadata["target"])
			}
			if res.Metadata["entry_count"] != "2" {
				t.Fatalf("entry_count = %q, want 2; output:\n%s", res.Metadata["entry_count"], res.Output)
			}
			lines := strings.Split(res.Output, "\n")
			if len(lines) != 4 {
				t.Fatalf("expected 4 output lines, got %d:\n%s", len(lines), res.Output)
			}
			if !strings.HasPrefix(lines[2], "dir  company/") || !strings.HasPrefix(lines[3], "dir  projects/") {
				t.Fatalf("unexpected root entries order:\n%s", res.Output)
			}
			for _, forbidden := range []string{"state.db", ".transfer_journal.json", ".audits.json", ".last_diff.json"} {
				if strings.Contains(res.Output, forbidden) {
					t.Fatalf("root ls leaked %q:\n%s", forbidden, res.Output)
				}
			}
		}
	})

	t.Run("project directory lists visible entries in lexicographical order without dotfiles", func(t *testing.T) {
		res, err := lsT.Execute(context.Background(), core.Call{
			ToolName: ToolNameLS,
			Input:    json.RawMessage(`{"path":"projects/CT-26114"}`),
		})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected error: %s", res.Output)
		}
		wantOrder := []string{
			"file projects/CT-26114/AGENT.md ",
			"file projects/CT-26114/board.json ",
			"dir  projects/CT-26114/deliverables/",
			"file projects/CT-26114/people.json ",
			"file projects/CT-26114/project.json ",
			"dir  projects/CT-26114/sources/",
		}
		lines := strings.Split(res.Output, "\n")
		if len(lines) != 2+len(wantOrder) {
			t.Fatalf("got %d lines, want %d:\n%s", len(lines), 2+len(wantOrder), res.Output)
		}
		for i, prefix := range wantOrder {
			if !strings.HasPrefix(lines[i+2], prefix) {
				t.Fatalf("line[%d] = %q, want prefix %q", i, lines[i+2], prefix)
			}
		}
		for _, hidden := range []string{".audits.json", ".last_diff.json", ".transfer_journal.json", ".tmp-999", ".hidden-dir"} {
			if strings.Contains(res.Output, hidden) {
				t.Fatalf("ls leaked hidden entry %q:\n%s", hidden, res.Output)
			}
		}
	})

	t.Run("sources directory reports accurate byte sizes and line counts", func(t *testing.T) {
		res, err := lsT.Execute(context.Background(), core.Call{
			ToolName: ToolNameLS,
			Input:    json.RawMessage(`{"path":"projects/CT-26110/sources"}`),
		})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected error: %s", res.Output)
		}
		if res.Metadata["entry_count"] != "4" {
			t.Fatalf("entry_count = %q, want 4:\n%s", res.Metadata["entry_count"], res.Output)
		}
		rawTranscript, err := os.ReadFile(filepath.Join(root, "projects/CT-26110/sources/2026-12-18_现场录音转写.md"))
		if err != nil {
			t.Fatalf("read transcript: %v", err)
		}
		wantFragment := "file projects/CT-26110/sources/2026-12-18_现场录音转写.md  size=" +
			strconv.Itoa(len(rawTranscript)) + "  lines=" + strconv.Itoa(readCountLines(rawTranscript))
		if !strings.Contains(res.Output, wantFragment) {
			t.Fatalf("output missing %q:\n%s", wantFragment, res.Output)
		}
		if strings.Contains(res.Output, ".tmp-recording-part") {
			t.Fatalf("ls leaked hidden tmp file:\n%s", res.Output)
		}
	})

	t.Run("single file path returns friendly file metadata", func(t *testing.T) {
		res, err := lsT.Execute(context.Background(), core.Call{
			ToolName: ToolNameLS,
			Input:    json.RawMessage(`{"path":"company/product-manual.md"}`),
		})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected error: %s", res.Output)
		}
		if res.Metadata["kind"] != "file" || res.Metadata["entry_count"] != "1" {
			t.Fatalf("unexpected metadata: %+v", res.Metadata)
		}
		if !strings.Contains(res.Output, "file company/product-manual.md  size=") || !strings.Contains(res.Output, "lines=") {
			t.Fatalf("unexpected single-file output:\n%s", res.Output)
		}
	})

	t.Run("recursive respects max_depth", func(t *testing.T) {
		resDepth2, err := lsT.Execute(context.Background(), core.Call{
			ToolName: ToolNameLS,
			Input:    json.RawMessage(`{"path":"projects/CT-26114","recursive":true,"max_depth":2}`),
		})
		if err != nil {
			t.Fatalf("Execute depth 2: %v", err)
		}
		if resDepth2.IsError {
			t.Fatalf("unexpected error: %s", resDepth2.Output)
		}
		if !strings.Contains(resDepth2.Output, "dir  projects/CT-26114/deliverables/person-he/") {
			t.Fatalf("depth 2 should include deliverables/person-he/:\n%s", resDepth2.Output)
		}
		if strings.Contains(resDepth2.Output, "分项粗估与望桐表跟进回复.md") {
			t.Fatalf("depth 2 should not include depth-3 deliverable file:\n%s", resDepth2.Output)
		}

		resDepth3, err := lsT.Execute(context.Background(), core.Call{
			ToolName: ToolNameLS,
			Input:    json.RawMessage(`{"path":"projects/CT-26114","recursive":true}`),
		})
		if err != nil {
			t.Fatalf("Execute default depth 3: %v", err)
		}
		if !strings.Contains(resDepth3.Output, "projects/CT-26114/deliverables/person-he/分项粗估与望桐表跟进回复.md") {
			t.Fatalf("default recursive depth 3 should include deliverable markdown:\n%s", resDepth3.Output)
		}
		if strings.Contains(resDepth3.Output, ".hidden") || strings.Contains(resDepth3.Output, ".audits.json") {
			t.Fatalf("recursive ls leaked hidden entry:\n%s", resDepth3.Output)
		}
	})

	t.Run("ClassifyCall and error matrix", func(t *testing.T) {
		meta, err := core.ResolveCallMetadata(context.Background(), lsT, core.Call{
			ToolName: ToolNameLS,
			Input:    json.RawMessage(`{"path":"projects/CT-26114/"}`),
		})
		if err != nil {
			t.Fatalf("ResolveCallMetadata: %v", err)
		}
		if meta.SideEffect != core.SideEffectReadOnly || meta.ResolvedTarget != "workspace:projects/CT-26114" {
			t.Fatalf("unexpected call metadata: %+v", meta)
		}

		cases := []struct {
			name     string
			input    string
			wantCode string
		}{
			{name: "state.db", input: `{"path":"state.db"}`, wantCode: "invalid_arguments"},
			{name: "root dotfile", input: `{"path":".transfer_journal.json"}`, wantCode: "invalid_arguments"},
			{name: "project dotfile", input: `{"path":"projects/CT-26114/.audits.json"}`, wantCode: "invalid_arguments"},
			{name: "traversal", input: `{"path":"../escape"}`, wantCode: "invalid_arguments"},
			{name: "absolute path", input: `{"path":"/etc/passwd"}`, wantCode: "invalid_arguments"},
			{name: "home path", input: `{"path":"~/foo"}`, wantCode: "invalid_arguments"},
			{name: "zero max_depth", input: `{"path":".","recursive":true,"max_depth":0}`, wantCode: "invalid_arguments"},
			{name: "unknown field", input: `{"path":".","extra":1}`, wantCode: "invalid_arguments"},
			{name: "missing dir", input: `{"path":"projects/CT-99999"}`, wantCode: "not_found"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := lsT.Execute(context.Background(), core.Call{
					ToolName: ToolNameLS,
					Input:    json.RawMessage(tc.input),
				})
				if err != nil {
					t.Fatalf("Execute: %v", err)
				}
				if !res.IsError || res.Metadata["error_code"] != tc.wantCode {
					t.Fatalf("got isError=%t code=%q output=%q, want code=%q", res.IsError, res.Metadata["error_code"], res.Output, tc.wantCode)
				}
			})
		}
	})

	t.Run("empty workspace lists zero entries without error", func(t *testing.T) {
		emptyMgr, err := workspace.New(t.TempDir())
		if err != nil {
			t.Fatalf("workspace.New: %v", err)
		}
		emptyLS, err := NewLSTool(emptyMgr)
		if err != nil {
			t.Fatalf("NewLSTool: %v", err)
		}
		res, err := emptyLS.Execute(context.Background(), core.Call{ToolName: ToolNameLS})
		if err != nil || res.IsError {
			t.Fatalf("Execute on empty workspace: err=%v output=%s", err, res.Output)
		}
		if res.Metadata["entry_count"] != "0" || res.Metadata["truncated"] != "false" {
			t.Fatalf("unexpected empty workspace metadata: %+v", res.Metadata)
		}
	})

	t.Run("cancelled context returns context error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := lsT.Execute(ctx, core.Call{ToolName: ToolNameLS, Input: json.RawMessage(`{}`)}); !errors.Is(err, context.Canceled) {
			t.Fatalf("got err=%v, want context.Canceled", err)
		}
	})
}

func TestGrepTool(t *testing.T) {
	mgr, root := readTestWorkspace(t)
	const hiddenSentinel = "ONLY_IN_HIDDEN_AND_RUNTIME_FILES_98765"
	readTestPlantHiddenAndRuntimeFiles(t, root, hiddenSentinel)

	list, err := NewReadOnlyTools(mgr)
	if err != nil {
		t.Fatalf("NewReadOnlyTools: %v", err)
	}
	grepT := readTestFindTool(t, list, ToolNameGrep)

	t.Run("cross-project literal keyword search returns exact file paths and line numbers", func(t *testing.T) {
		for _, tc := range []struct {
			query        string
			wantPathPart string
		}{
			{query: "望桐", wantPathPart: "projects/CT-26110/"},
			{query: "单一来源", wantPathPart: "projects/CT-26107/"},
			{query: "十六", wantPathPart: "projects/CT-26114/"},
		} {
			t.Run(tc.query, func(t *testing.T) {
				res, err := grepT.Execute(context.Background(), core.Call{
					ToolName: ToolNameGrep,
					Input:    readTestMarshalInput(t, map[string]any{"query": tc.query}),
				})
				if err != nil {
					t.Fatalf("Execute: %v", err)
				}
				if res.IsError {
					t.Fatalf("unexpected error: %s", res.Output)
				}
				if !strings.Contains(res.Output, tc.wantPathPart) {
					t.Fatalf("query %q expected path fragment %q in output:\n%s", tc.query, tc.wantPathPart, res.Output)
				}
				lines := strings.Split(res.Output, "\n")
				if len(lines) < 3 {
					t.Fatalf("expected at least 1 match line for %q:\n%s", tc.query, res.Output)
				}
				// Verify first match's path and 1-based line number directly against disk.
				first := lines[2]
				parts := strings.SplitN(first, ":", 3)
				if len(parts) != 3 {
					t.Fatalf("malformed grep line %q", first)
				}
				lineNo, err := strconv.Atoi(parts[1])
				if err != nil || lineNo < 1 {
					t.Fatalf("invalid line number in %q", first)
				}
				raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(parts[0])))
				if err != nil {
					t.Fatalf("read matched file %q: %v", parts[0], err)
				}
				fileLines := strings.Split(string(raw), "\n")
				if lineNo > len(fileLines) || !strings.Contains(fileLines[lineNo-1], tc.query) {
					t.Fatalf("line %d of %s does not contain %q (got %q)", lineNo, parts[0], tc.query, fileLines[lineNo-1])
				}
			})
		}
	})

	t.Run("path scoping limits to single project or single file", func(t *testing.T) {
		resProj, err := grepT.Execute(context.Background(), core.Call{
			ToolName: ToolNameGrep,
			Input:    json.RawMessage(`{"query":"望桐","path":"projects/CT-26114"}`),
		})
		if err != nil {
			t.Fatalf("Execute project scoped: %v", err)
		}
		if resProj.IsError {
			t.Fatalf("unexpected error: %s", resProj.Output)
		}
		if strings.Contains(resProj.Output, "projects/CT-26110/") {
			t.Fatalf("CT-26114 scoped grep leaked CT-26110:\n%s", resProj.Output)
		}
		if !strings.Contains(resProj.Output, "projects/CT-26114/") {
			t.Fatalf("CT-26114 scoped grep missed CT-26114:\n%s", resProj.Output)
		}

		resFile, err := grepT.Execute(context.Background(), core.Call{
			ToolName: ToolNameGrep,
			Input:    json.RawMessage(`{"query":"汐眼","path":"company/product-manual.md"}`),
		})
		if err != nil {
			t.Fatalf("Execute file scoped: %v", err)
		}
		if resFile.IsError {
			t.Fatalf("unexpected error: %s", resFile.Output)
		}
		if !strings.Contains(resFile.Output, "company/product-manual.md:") {
			t.Fatalf("single-file grep did not hit company/product-manual.md:\n%s", resFile.Output)
		}
	})

	t.Run("case_insensitive toggle", func(t *testing.T) {
		targetPath := "projects/CT-26107/sources/2026-12-16_现场录音转写.md"
		resSensitive, err := grepT.Execute(context.Background(), core.Call{
			ToolName: ToolNameGrep,
			Input:    readTestMarshalInput(t, map[string]any{"query": "ros2", "path": targetPath}),
		})
		if err != nil {
			t.Fatalf("Execute case-sensitive: %v", err)
		}
		if resSensitive.Metadata["match_count"] != "0" {
			t.Fatalf("expected 0 case-sensitive hits for ros2, got %s:\n%s", resSensitive.Metadata["match_count"], resSensitive.Output)
		}

		resInsensitive, err := grepT.Execute(context.Background(), core.Call{
			ToolName: ToolNameGrep,
			Input:    readTestMarshalInput(t, map[string]any{"query": "ros2", "path": targetPath, "case_insensitive": true}),
		})
		if err != nil {
			t.Fatalf("Execute case-insensitive: %v", err)
		}
		if resInsensitive.Metadata["match_count"] == "0" || !strings.Contains(resInsensitive.Output, "ROS2") {
			t.Fatalf("expected case-insensitive hit for ROS2:\n%s", resInsensitive.Output)
		}
	})

	t.Run("limit truncation and exact match count", func(t *testing.T) {
		resTrunc, err := grepT.Execute(context.Background(), core.Call{
			ToolName: ToolNameGrep,
			Input:    json.RawMessage(`{"query":"望桐","limit":2}`),
		})
		if err != nil {
			t.Fatalf("Execute limit 2: %v", err)
		}
		if resTrunc.Metadata["match_count"] != "2" || resTrunc.Metadata["truncated"] != "true" {
			t.Fatalf("expected 2 matches with truncated=true, got meta=%+v", resTrunc.Metadata)
		}
		if !strings.Contains(resTrunc.Output, "matches: 2 (truncated: true)") {
			t.Fatalf("unexpected header:\n%s", resTrunc.Output)
		}

		exactRel := "projects/CT-26114/sources/2026-12-23_exact_limit.md"
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(exactRel)), []byte("EXACT_TOKEN_1\nEXACT_TOKEN_2\n"), 0o600); err != nil {
			t.Fatalf("write exact limit file: %v", err)
		}
		resExact, err := grepT.Execute(context.Background(), core.Call{
			ToolName: ToolNameGrep,
			Input:    readTestMarshalInput(t, map[string]any{"query": "EXACT_TOKEN_", "path": exactRel, "limit": 2}),
		})
		if err != nil {
			t.Fatalf("Execute exact limit: %v", err)
		}
		if resExact.Metadata["match_count"] != "2" || resExact.Metadata["truncated"] != "false" {
			t.Fatalf("expected exact 2 matches with truncated=false, got meta=%+v", resExact.Metadata)
		}
	})

	t.Run("never scans hidden dotfiles or top-level state.db", func(t *testing.T) {
		res, err := grepT.Execute(context.Background(), core.Call{
			ToolName: ToolNameGrep,
			Input:    readTestMarshalInput(t, map[string]any{"query": hiddenSentinel}),
		})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected error: %s", res.Output)
		}
		if res.Metadata["match_count"] != "0" {
			t.Fatalf("grep leaked hidden/runtime file content:\n%s", res.Output)
		}
	})

	t.Run("long UTF-8 line truncates safely around match", func(t *testing.T) {
		longRel := "projects/CT-26114/sources/2026-12-23_长行测试.md"
		longLine := strings.Repeat("水下巡查记录", 80) + "关键原话锚点" + strings.Repeat("补充说明内容", 40)
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(longRel)), []byte(longLine+"\n"), 0o600); err != nil {
			t.Fatalf("write long line file: %v", err)
		}
		res, err := grepT.Execute(context.Background(), core.Call{
			ToolName: ToolNameGrep,
			Input:    readTestMarshalInput(t, map[string]any{"query": "关键原话锚点", "path": longRel}),
		})
		if err != nil {
			t.Fatalf("Execute long line: %v", err)
		}
		if res.IsError || res.Metadata["match_count"] != "1" {
			t.Fatalf("unexpected result: isError=%t output=%s", res.IsError, res.Output)
		}
		if !utf8.ValidString(res.Output) {
			t.Fatalf("grep output is not valid UTF-8")
		}
		if !strings.Contains(res.Output, "关键原话锚点") || !strings.Contains(res.Output, "...") {
			t.Fatalf("expected truncated snippet centered around match:\n%s", res.Output)
		}
		matchLine := strings.Split(res.Output, "\n")[2]
		prefix := longRel + ":1: "
		snippet := strings.TrimPrefix(matchLine, prefix)
		if utf8.RuneCountInString(snippet) > grepMaxLineRunes+6 {
			t.Fatalf("snippet rune length %d exceeded bound", utf8.RuneCountInString(snippet))
		}
	})

	t.Run("ClassifyCall and validation errors", func(t *testing.T) {
		meta, err := core.ResolveCallMetadata(context.Background(), grepT, core.Call{
			ToolName: ToolNameGrep,
			Input:    json.RawMessage(`{"query":"望桐","path":"projects/CT-26110"}`),
		})
		if err != nil {
			t.Fatalf("ResolveCallMetadata: %v", err)
		}
		if meta.SideEffect != core.SideEffectReadOnly || meta.ResolvedTarget != "workspace:projects/CT-26110" {
			t.Fatalf("unexpected call metadata: %+v", meta)
		}

		binRel := "projects/CT-26114/sources/2026-12-23_raw.bin"
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(binRel)), []byte{0x00, 0xff, 0xfe, 'a'}, 0o600); err != nil {
			t.Fatalf("write binary file: %v", err)
		}

		cases := []struct {
			name     string
			input    string
			wantCode string
		}{
			{name: "empty query", input: `{"query":""}`, wantCode: "invalid_arguments"},
			{name: "blank query", input: `{"query":"   "}`, wantCode: "invalid_arguments"},
			{name: "zero limit", input: `{"query":"望桐","limit":0}`, wantCode: "invalid_arguments"},
			{name: "hidden target", input: `{"query":"a","path":"projects/CT-26114/.audits.json"}`, wantCode: "invalid_arguments"},
			{name: "state.db target", input: `{"query":"a","path":"state.db"}`, wantCode: "invalid_arguments"},
			{name: "traversal target", input: `{"query":"a","path":"../escape"}`, wantCode: "invalid_arguments"},
			{name: "missing path", input: `{"query":"a","path":"projects/CT-99999"}`, wantCode: "not_found"},
			{name: "direct binary file", input: `{"query":"a","path":"projects/CT-26114/sources/2026-12-23_raw.bin"}`, wantCode: "binary_file"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := grepT.Execute(context.Background(), core.Call{
					ToolName: ToolNameGrep,
					Input:    json.RawMessage(tc.input),
				})
				if err != nil {
					t.Fatalf("Execute: %v", err)
				}
				if !res.IsError || res.Metadata["error_code"] != tc.wantCode {
					t.Fatalf("got isError=%t code=%q output=%q, want code=%q", res.IsError, res.Metadata["error_code"], res.Output, tc.wantCode)
				}
			})
		}
	})
}

func TestReadToolAndWorkspaceFileReader(t *testing.T) {
	mgr, root := readTestWorkspace(t)
	readTestPlantHiddenAndRuntimeFiles(t, root, "HIDDEN_READ_SECRET")

	list, err := NewReadOnlyTools(mgr)
	if err != nil {
		t.Fatalf("NewReadOnlyTools: %v", err)
	}
	readT := readTestFindTool(t, list, tools.ToolNameRead)
	reader, err := NewWorkspaceFileReader(mgr)
	if err != nil {
		t.Fatalf("NewWorkspaceFileReader: %v", err)
	}

	t.Run("paginated read of long recording transcript returns stable sha256 version", func(t *testing.T) {
		rel := "projects/CT-26107/sources/2026-12-16_现场录音转写.md"
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read seed transcript: %v", err)
		}
		wantVersion := ComputeContentVersion(string(raw))
		if !strings.HasPrefix(wantVersion, "sha256:") {
			t.Fatalf("unexpected version format: %q", wantVersion)
		}
		wantTotalLines := readCountLines(raw)

		page1, err := readT.Execute(context.Background(), core.Call{
			ToolName: tools.ToolNameRead,
			Input:    readTestMarshalInput(t, map[string]any{"path": rel, "offset": 1, "limit": 20}),
		})
		if err != nil {
			t.Fatalf("page1 Execute: %v", err)
		}
		if page1.IsError {
			t.Fatalf("page1 error: %s", page1.Output)
		}
		if page1.Metadata["version"] != wantVersion {
			t.Fatalf("page1 version = %q, want %q", page1.Metadata["version"], wantVersion)
		}
		if page1.Metadata["start_line"] != "1" || page1.Metadata["end_line"] != "20" ||
			page1.Metadata["total_lines"] != strconv.Itoa(wantTotalLines) ||
			page1.Metadata["truncated"] != "true" || page1.Metadata["next_offset"] != "21" {
			t.Fatalf("unexpected page1 metadata: %+v", page1.Metadata)
		}
		rawLines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		if !strings.Contains(page1.Output, rawLines[0]) || !strings.Contains(page1.Output, rawLines[19]) {
			t.Fatalf("page1 missing expected boundary lines 1 or 20:\n%s", page1.Output)
		}
		if strings.Contains(page1.Output, rawLines[20]) {
			t.Fatalf("page1 unexpectedly included line 21:\n%s", page1.Output)
		}

		page2, err := readT.Execute(context.Background(), core.Call{
			ToolName: tools.ToolNameRead,
			Input:    readTestMarshalInput(t, map[string]any{"path": rel, "offset": 21, "limit": 20}),
		})
		if err != nil {
			t.Fatalf("page2 Execute: %v", err)
		}
		if page2.IsError {
			t.Fatalf("page2 error: %s", page2.Output)
		}
		if page2.Metadata["version"] != wantVersion {
			t.Fatalf("page2 version = %q, want stable %q", page2.Metadata["version"], wantVersion)
		}
		if page2.Metadata["start_line"] != "21" || page2.Metadata["end_line"] != "40" {
			t.Fatalf("unexpected page2 bounds: %+v", page2.Metadata)
		}
		if !strings.Contains(page2.Output, rawLines[20]) || !strings.Contains(page2.Output, rawLines[39]) {
			t.Fatalf("page2 missing expected boundary lines 21 or 40:\n%s", page2.Output)
		}
		if strings.Contains(page2.Output, rawLines[19]) || strings.Contains(page2.Output, rawLines[40]) {
			t.Fatalf("page2 leaked adjacent boundary lines 20 or 41:\n%s", page2.Output)
		}

		tail, err := readT.Execute(context.Background(), core.Call{
			ToolName: tools.ToolNameRead,
			Input:    readTestMarshalInput(t, map[string]any{"path": rel, "offset": 61, "limit": 50}),
		})
		if err != nil {
			t.Fatalf("tail Execute: %v", err)
		}
		if tail.Metadata["truncated"] != "false" || tail.Metadata["end_line"] != strconv.Itoa(wantTotalLines) {
			t.Fatalf("unexpected tail metadata: %+v", tail.Metadata)
		}

		pastEOF, err := readT.Execute(context.Background(), core.Call{
			ToolName: tools.ToolNameRead,
			Input:    readTestMarshalInput(t, map[string]any{"path": rel, "offset": wantTotalLines + 10, "limit": 10}),
		})
		if err != nil {
			t.Fatalf("pastEOF Execute: %v", err)
		}
		if pastEOF.IsError || pastEOF.Metadata["start_line"] != "0" {
			t.Fatalf("unexpected pastEOF result: isError=%t meta=%+v", pastEOF.IsError, pastEOF.Metadata)
		}
	})

	t.Run("empty file reads cleanly with empty version", func(t *testing.T) {
		emptyRel := "projects/CT-26114/sources/2026-12-23_empty.md"
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(emptyRel)), nil, 0o600); err != nil {
			t.Fatalf("write empty file: %v", err)
		}
		res, err := readT.Execute(context.Background(), core.Call{
			ToolName: tools.ToolNameRead,
			Input:    readTestMarshalInput(t, map[string]any{"path": emptyRel}),
		})
		if err != nil {
			t.Fatalf("Execute empty: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected error: %s", res.Output)
		}
		if res.Metadata["version"] != ComputeContentVersion("") || res.Metadata["total_lines"] != "0" {
			t.Fatalf("unexpected empty file metadata: %+v", res.Metadata)
		}
	})

	t.Run("default line limit reads 250-line ledger in one pass without truncation", func(t *testing.T) {
		rel := "projects/CT-26114/sources/2026-12-23_250lines.md"
		var sb strings.Builder
		for i := 1; i <= 250; i++ {
			sb.WriteString("第 ")
			sb.WriteString(strconv.Itoa(i))
			sb.WriteString(" 行原始台账记录\n")
		}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(sb.String()), 0o600); err != nil {
			t.Fatalf("write 250-line file: %v", err)
		}
		res, err := readT.Execute(context.Background(), core.Call{
			ToolName: tools.ToolNameRead,
			Input:    readTestMarshalInput(t, map[string]any{"path": rel}),
		})
		if err != nil {
			t.Fatalf("Execute 250-line read: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected error: %s", res.Output)
		}
		if res.Metadata["truncated"] != "false" || res.Metadata["total_lines"] != "250" || res.Metadata["end_line"] != "250" {
			t.Fatalf("expected un-truncated 250-line read, got metadata=%+v", res.Metadata)
		}
	})

	t.Run("long single line wraps safely within byte budget", func(t *testing.T) {
		rel := "projects/CT-26114/sources/2026-12-23_巨长单行.md"
		content := strings.Repeat("沧汀水下巡查", 2500)
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(content), 0o600); err != nil {
			t.Fatalf("write huge line: %v", err)
		}

		var reconstructed strings.Builder
		offset := 1
		pages := 0
		for {
			pages++
			if pages > 10 {
				t.Fatal("pagination did not terminate")
			}
			got, err := reader.ReadFile(context.Background(), tools.ReadFileRequest{
				Path:   rel,
				Offset: offset,
				Limit:  200,
			})
			if err != nil {
				t.Fatalf("ReadFile page %d: %v", pages, err)
			}
			if !utf8.ValidString(got.Content) {
				t.Fatalf("page %d produced invalid UTF-8", pages)
			}
			if !got.WrappedLongLines {
				t.Fatalf("expected WrappedLongLines=true on page %d", pages)
			}
			reconstructed.WriteString(got.Content)
			if !got.Truncated {
				break
			}
			offset = got.NextOffset
		}
		if reconstructed.String() != content {
			t.Fatalf("reconstructed length = %d, want %d", reconstructed.Len(), len(content))
		}
	})

	t.Run("rejects unsafe paths, disabled capabilities, directories, and binary files", func(t *testing.T) {
		binRel := "projects/CT-26114/sources/2026-12-23_binary.dat"
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(binRel)), []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0xff}, 0o600); err != nil {
			t.Fatalf("write binary: %v", err)
		}

		cases := []struct {
			name        string
			path        string
			wantCode    string
			wantContain string
		}{
			{name: "absolute unix", path: "/etc/passwd", wantCode: "invalid_arguments"},
			{name: "home relative", path: "~/foo", wantCode: "invalid_arguments"},
			{name: "parent traversal", path: "../escape", wantCode: "invalid_arguments"},
			{name: "root dotfile", path: ".audits.json", wantCode: "invalid_arguments"},
			{name: "project audits", path: "projects/CT-26114/.audits.json", wantCode: "invalid_arguments"},
			{name: "project last_diff", path: "projects/CT-26114/.last_diff.json", wantCode: "invalid_arguments"},
			{name: "state.db", path: "state.db", wantCode: "invalid_arguments"},
			{name: "web url disabled", path: "http://example.com/manual", wantCode: "capability_unavailable"},
			{name: "blob disabled", path: "blob://act-123", wantCode: "capability_unavailable"},
			{name: "memory disabled", path: "memory://global/MEMORY.md", wantCode: "capability_unavailable"},
			{name: "directory guides to ls", path: "projects/CT-26114", wantCode: "invalid_arguments", wantContain: "ls"},
			{name: "missing visible file", path: "projects/CT-26114/not-there.md", wantCode: "not_found"},
			{name: "binary file", path: binRel, wantCode: "binary_file"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := readT.Execute(context.Background(), core.Call{
					ToolName: tools.ToolNameRead,
					Input:    readTestMarshalInput(t, map[string]any{"path": tc.path}),
				})
				if err != nil {
					t.Fatalf("Execute: %v", err)
				}
				if !res.IsError || res.Metadata["error_code"] != tc.wantCode {
					t.Fatalf("path %q: got isError=%t code=%q output=%q, want code=%q", tc.path, res.IsError, res.Metadata["error_code"], res.Output, tc.wantCode)
				}
				if tc.wantContain != "" && !strings.Contains(res.Output, tc.wantContain) {
					t.Fatalf("path %q output %q does not contain %q", tc.path, res.Output, tc.wantContain)
				}
			})
		}
	})

	t.Run("WorkspaceFileReader maps sentinel errors directly", func(t *testing.T) {
		if _, err := reader.ReadFile(context.Background(), tools.ReadFileRequest{Path: "projects/CT-26114/missing.md"}); !errors.Is(err, tools.ErrNotFound) {
			t.Fatalf("missing file err = %v, want tools.ErrNotFound", err)
		}
		if _, err := reader.ReadFile(context.Background(), tools.ReadFileRequest{Path: "/etc/passwd"}); !errors.Is(err, tools.ErrInvalidResourceTarget) {
			t.Fatalf("escape path err = %v, want tools.ErrInvalidResourceTarget", err)
		}
		if _, err := reader.ReadFile(context.Background(), tools.ReadFileRequest{Path: "projects/CT-26114"}); !errors.Is(err, tools.ErrInvalidResourceTarget) {
			t.Fatalf("directory path err = %v, want tools.ErrInvalidResourceTarget", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := reader.ReadFile(ctx, tools.ReadFileRequest{Path: "company/product-manual.md"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled ctx err = %v, want context.Canceled", err)
		}
	})
}

func TestReadOnlyToolsSymlinkIsolation(t *testing.T) {
	mgr, root := readTestWorkspace(t)
	outsideDir := t.TempDir()
	const outsideSecret = "OUTSIDE_WORKSPACE_SYMLINK_SECRET_42"
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte(outsideSecret+"\n"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	const runtimeSecret = "STATE_DB_SYMLINK_SECRET_42"
	if err := os.WriteFile(filepath.Join(root, "state.db"), []byte(runtimeSecret+"\n"), 0o600); err != nil {
		t.Fatalf("write state.db: %v", err)
	}

	projDir := filepath.Join(root, "projects", "CT-26114")
	symlinks := map[string]string{
		"escape-outside.md":  outsideFile,
		"escape-db.md":       filepath.Join(root, "state.db"),
		"escape-audits.json": filepath.Join(projDir, ".audits.json"),
		"escape-other.json":  filepath.Join(root, "projects", "CT-26110", "project.json"),
		"escape-company.md":  filepath.Join(root, "company", "product-manual.md"),
		"escape-dangling.md": filepath.Join(outsideDir, "does-not-exist.txt"),
		"loop-dir":           projDir,
		"sibling-dir-link":   filepath.Join(projDir, "sources"),
	}
	for name, target := range symlinks {
		if err := os.Symlink(target, filepath.Join(projDir, name)); err != nil {
			t.Fatalf("create symlink %s -> %s: %v", name, target, err)
		}
	}

	list, err := NewReadOnlyTools(mgr)
	if err != nil {
		t.Fatalf("NewReadOnlyTools: %v", err)
	}
	lsT := readTestFindTool(t, list, ToolNameLS)
	grepT := readTestFindTool(t, list, ToolNameGrep)
	readT := readTestFindTool(t, list, tools.ToolNameRead)

	lsRes, err := lsT.Execute(context.Background(), core.Call{
		ToolName: ToolNameLS,
		Input:    json.RawMessage(`{"path":"projects/CT-26114","recursive":true}`),
	})
	if err != nil || lsRes.IsError {
		t.Fatalf("ls failed: err=%v output=%s", err, lsRes.Output)
	}
	for _, bad := range []string{
		"escape-outside.md", "escape-db.md", "escape-audits.json", "escape-other.json",
		"escape-company.md", "escape-dangling.md", "loop-dir", "sibling-dir-link",
	} {
		if strings.Contains(lsRes.Output, bad) {
			t.Fatalf("ls leaked forbidden symlink %q:\n%s", bad, lsRes.Output)
		}
	}

	for _, secret := range []string{outsideSecret, runtimeSecret} {
		grepRes, err := grepT.Execute(context.Background(), core.Call{
			ToolName: ToolNameGrep,
			Input:    readTestMarshalInput(t, map[string]any{"query": secret}),
		})
		if err != nil || grepRes.IsError {
			t.Fatalf("grep failed: err=%v output=%s", err, grepRes.Output)
		}
		if grepRes.Metadata["match_count"] != "0" {
			t.Fatalf("grep leaked secret via symlink:\n%s", grepRes.Output)
		}
	}

	for _, name := range []string{
		"escape-outside.md", "escape-db.md", "escape-audits.json", "escape-other.json",
		"escape-company.md", "escape-dangling.md", "loop-dir", "sibling-dir-link",
		"loop-dir/AGENT.md", "sibling-dir-link/2026-12-15_原项目卡.md",
	} {
		rel := "projects/CT-26114/" + name
		for _, tool := range []core.Tool{lsT, readT} {
			res, err := tool.Execute(context.Background(), core.Call{
				ToolName: tool.Name(),
				Input:    readTestMarshalInput(t, map[string]any{"path": rel}),
			})
			if err != nil {
				t.Fatalf("%s(%s): %v", tool.Name(), rel, err)
			}
			if !res.IsError {
				t.Fatalf("%s(%s) should reject forbidden symlink, got:\n%s", tool.Name(), rel, res.Output)
			}
		}
		grepDirect, err := grepT.Execute(context.Background(), core.Call{
			ToolName: ToolNameGrep,
			Input:    readTestMarshalInput(t, map[string]any{"query": "a", "path": rel}),
		})
		if err != nil {
			t.Fatalf("grep(%s): %v", rel, err)
		}
		if !grepDirect.IsError {
			t.Fatalf("grep(%s) should reject forbidden symlink, got:\n%s", rel, grepDirect.Output)
		}
	}
}

func TestReadOnlyToolsClassifyCallContract(t *testing.T) {
	mgr, _ := readTestWorkspace(t)
	list, err := NewReadOnlyTools(mgr)
	if err != nil {
		t.Fatalf("NewReadOnlyTools: %v", err)
	}
	lsT := readTestFindTool(t, list, ToolNameLS)
	grepT := readTestFindTool(t, list, ToolNameGrep)
	readT := readTestFindTool(t, list, tools.ToolNameRead)

	t.Run("non-path argument errors stay read-only and reach Execute as invalid_arguments", func(t *testing.T) {
		cases := []struct {
			name       string
			tool       core.Tool
			input      string
			wantTarget string
		}{
			{name: "ls zero max_depth", tool: lsT, input: `{"path":"projects/CT-26114","recursive":true,"max_depth":0}`, wantTarget: "workspace:projects/CT-26114"},
			{name: "ls unknown field", tool: lsT, input: `{"path":".","extra":1}`, wantTarget: "workspace:."},
			{name: "grep blank query", tool: grepT, input: `{"query":"   ","path":"projects/CT-26110"}`, wantTarget: "workspace:projects/CT-26110"},
			{name: "grep zero limit", tool: grepT, input: `{"query":"望桐","limit":0}`, wantTarget: "workspace:."},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				call := core.Call{ToolName: tc.tool.Name(), Input: json.RawMessage(tc.input)}
				meta, err := core.ResolveCallMetadata(context.Background(), tc.tool, call)
				if err != nil {
					t.Fatalf("ResolveCallMetadata err = %v, want nil", err)
				}
				if meta.SideEffect != core.SideEffectReadOnly || meta.ResolvedTarget != tc.wantTarget {
					t.Fatalf("meta = %+v, want read_only + %q", meta, tc.wantTarget)
				}
				res, err := tc.tool.Execute(context.Background(), call)
				if err != nil {
					t.Fatalf("Execute: %v", err)
				}
				if !res.IsError || res.Metadata["error_code"] != "invalid_arguments" {
					t.Fatalf("got isError=%t code=%q output=%q, want invalid_arguments", res.IsError, res.Metadata["error_code"], res.Output)
				}
			})
		}
	})

	t.Run("out-of-scope and hidden targets align with read tool for unified PolicyHook interception", func(t *testing.T) {
		cases := []struct {
			name string
			path string
		}{
			{name: "absolute unix", path: "/etc/passwd"},
			{name: "home relative", path: "~/foo"},
			{name: "state.db", path: "state.db"},
			{name: "hidden audits", path: "projects/CT-26114/.audits.json"},
			{name: "parent traversal", path: "../escape"},
			{name: "web url", path: "http://example.com/secret"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				readMeta, err := core.ResolveCallMetadata(context.Background(), readT, core.Call{
					ToolName: tools.ToolNameRead,
					Input:    readTestMarshalInput(t, map[string]any{"path": tc.path}),
				})
				if err != nil {
					t.Fatalf("read ResolveCallMetadata(%q): %v", tc.path, err)
				}

				lsCall := core.Call{ToolName: ToolNameLS, Input: readTestMarshalInput(t, map[string]any{"path": tc.path})}
				lsMeta, err := core.ResolveCallMetadata(context.Background(), lsT, lsCall)
				if err != nil {
					t.Fatalf("ls ResolveCallMetadata(%q): %v", tc.path, err)
				}
				if lsMeta.SideEffect != core.SideEffectReadOnly || lsMeta.ResolvedTarget != readMeta.ResolvedTarget {
					t.Fatalf("ls meta = %+v, want read_only + %q", lsMeta, readMeta.ResolvedTarget)
				}
				lsRes, err := lsT.Execute(context.Background(), lsCall)
				if err != nil || !lsRes.IsError {
					t.Fatalf("ls Execute(%q) should reject out-of-scope path: err=%v res=%+v", tc.path, err, lsRes)
				}

				grepCall := core.Call{ToolName: ToolNameGrep, Input: readTestMarshalInput(t, map[string]any{"query": "a", "path": tc.path})}
				grepMeta, err := core.ResolveCallMetadata(context.Background(), grepT, grepCall)
				if err != nil {
					t.Fatalf("grep ResolveCallMetadata(%q): %v", tc.path, err)
				}
				if grepMeta.SideEffect != core.SideEffectReadOnly || grepMeta.ResolvedTarget != readMeta.ResolvedTarget {
					t.Fatalf("grep meta = %+v, want read_only + %q", grepMeta, readMeta.ResolvedTarget)
				}
				grepRes, err := grepT.Execute(context.Background(), grepCall)
				if err != nil || !grepRes.IsError {
					t.Fatalf("grep Execute(%q) should reject out-of-scope path: err=%v res=%+v", tc.path, err, grepRes)
				}
			})
		}
	})
}

func TestReadOnlyToolsConcurrentMutationsAndTmpRename(t *testing.T) {
	mgr, root := readTestWorkspace(t)
	list, err := NewReadOnlyTools(mgr)
	if err != nil {
		t.Fatalf("NewReadOnlyTools: %v", err)
	}
	lsT := readTestFindTool(t, list, ToolNameLS)
	grepT := readTestFindTool(t, list, ToolNameGrep)

	targetDir := filepath.Join(root, "projects", "CT-26114", "deliverables", "person-he")
	finalDraft := filepath.Join(targetDir, "并发覆写草稿.md")
	ephemeralDraft := filepath.Join(targetDir, "瞬态草稿.md")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var writerWG sync.WaitGroup
	writerErrCh := make(chan error, 1)
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		for i := 0; ctx.Err() == nil && i < 80; i++ {
			tmpPath := filepath.Join(targetDir, ".tmp-draft-"+strconv.Itoa(i))
			body := []byte("望桐并发测试第" + strconv.Itoa(i) + "版\n")
			if err := os.WriteFile(tmpPath, body, 0o600); err != nil {
				writerErrCh <- err
				return
			}
			if err := os.Rename(tmpPath, finalDraft); err != nil {
				writerErrCh <- err
				return
			}
			if err := os.WriteFile(ephemeralDraft, body, 0o600); err != nil {
				writerErrCh <- err
				return
			}
			_ = os.Remove(ephemeralDraft)
		}
	}()

	var readerWG sync.WaitGroup
	errCh := make(chan string, 64)
	for range 4 {
		readerWG.Add(2)
		go func() {
			defer readerWG.Done()
			for range 30 {
				res, err := lsT.Execute(context.Background(), core.Call{
					ToolName: ToolNameLS,
					Input:    json.RawMessage(`{"path":"projects/CT-26114","recursive":true}`),
				})
				if err != nil || res.IsError {
					errCh <- "ls error during concurrent mutation: " + res.Output
					return
				}
				if strings.Contains(res.Output, ".tmp-") {
					errCh <- "ls leaked .tmp- file: " + res.Output
					return
				}
			}
		}()
		go func() {
			defer readerWG.Done()
			for range 30 {
				res, err := grepT.Execute(context.Background(), core.Call{
					ToolName: ToolNameGrep,
					Input:    json.RawMessage(`{"query":"望桐","path":"projects/CT-26114"}`),
				})
				if err != nil || res.IsError {
					errCh <- "grep error during concurrent mutation: " + res.Output
					return
				}
				if strings.Contains(res.Output, ".tmp-") {
					errCh <- "grep leaked .tmp- file: " + res.Output
					return
				}
			}
		}()
	}

	readerWG.Wait()
	cancel()
	writerWG.Wait()
	close(writerErrCh)
	close(errCh)

	for werr := range writerErrCh {
		t.Fatalf("writer goroutine failed: %v", werr)
	}
	for msg := range errCh {
		t.Fatal(msg)
	}
}

func TestReadOnlyToolsConcurrency(t *testing.T) {
	mgr, _ := readTestWorkspace(t)
	list, err := NewReadOnlyTools(mgr)
	if err != nil {
		t.Fatalf("NewReadOnlyTools: %v", err)
	}
	lsT := readTestFindTool(t, list, ToolNameLS)
	grepT := readTestFindTool(t, list, ToolNameGrep)
	readT := readTestFindTool(t, list, tools.ToolNameRead)

	var wg sync.WaitGroup
	errCh := make(chan string, 24)
	for range 8 {
		wg.Add(3)
		go func() {
			defer wg.Done()
			res, err := lsT.Execute(context.Background(), core.Call{
				ToolName: ToolNameLS,
				Input:    json.RawMessage(`{"path":"projects/CT-26114","recursive":true}`),
			})
			if err != nil || res.IsError {
				errCh <- "ls failed"
			}
		}()
		go func() {
			defer wg.Done()
			res, err := grepT.Execute(context.Background(), core.Call{
				ToolName: ToolNameGrep,
				Input:    json.RawMessage(`{"query":"望桐","limit":5}`),
			})
			if err != nil || res.IsError {
				errCh <- "grep failed"
			}
		}()
		go func() {
			defer wg.Done()
			res, err := readT.Execute(context.Background(), core.Call{
				ToolName: tools.ToolNameRead,
				Input:    json.RawMessage(`{"path":"company/product-manual.md","offset":1,"limit":30}`),
			})
			if err != nil || res.IsError {
				errCh <- "read failed"
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Fatal(msg)
	}
}
