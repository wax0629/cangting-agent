package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/tools"
)

const (
	readDefaultLineLimit = 600
	readDefaultMaxBytes  = 32 << 10
	readMaxFileBytes     = 8 << 20

	lsDefaultMaxDepth = 3
	lsMaxDepthCap     = 10
	lsMaxEntries      = 500

	grepDefaultLimit = 50
	grepMaxLimit     = 200
	grepMaxLineRunes = 240
)

var (
	readVisibleTopDirs = []string{"company", "projects"}

	lsToolSchema = []byte(`{"type":"object","properties":{"path":{"type":"string","description":"Optional workspace-relative directory or file path under '.' (default), 'company/', or 'projects/'."},"recursive":{"type":"boolean","description":"When true, recursively list subdirectories up to max_depth (default false)."},"max_depth":{"type":"integer","minimum":1,"description":"Maximum recursion depth when recursive is true (default 3, max 10)."}},"additionalProperties":false}`)

	grepToolSchema = []byte(`{"type":"object","properties":{"query":{"type":"string","minLength":1,"description":"Required non-empty literal substring to search for."},"path":{"type":"string","description":"Optional visible workspace directory or file path under '.' (default), 'company/', or 'projects/'."},"case_insensitive":{"type":"boolean","description":"When true, perform case-insensitive literal substring matching (default false)."},"limit":{"type":"integer","minimum":1,"maximum":200,"description":"Maximum number of matching lines to return (default 50, max 200)."}},"required":["query"],"additionalProperties":false}`)
)

// NewLSTool constructs the read-only workspace directory listing tool.
func NewLSTool(mgr *workspace.Manager) (core.Tool, error) {
	if mgr == nil {
		return nil, errors.New("agent: workspace manager is required for ls tool")
	}
	return &lsTool{mgr: mgr}, nil
}

// NewGrepTool constructs the read-only workspace literal substring search tool.
func NewGrepTool(mgr *workspace.Manager) (core.Tool, error) {
	if mgr == nil {
		return nil, errors.New("agent: workspace manager is required for grep tool")
	}
	return &grepTool{mgr: mgr}, nil
}

// NewWorkspaceFileReader constructs a read-only Eri FileReader confined to visible workspace UTF-8 files.
func NewWorkspaceFileReader(mgr *workspace.Manager) (tools.FileReader, error) {
	if mgr == nil {
		return nil, errors.New("agent: workspace manager is required for file reader")
	}
	return &readWorkspaceFileReader{mgr: mgr}, nil
}

// NewReadOnlyTools constructs the read-only exploration toolset [ls, grep, read] for a workspace.
func NewReadOnlyTools(mgr *workspace.Manager) ([]core.Tool, error) {
	lsT, err := NewLSTool(mgr)
	if err != nil {
		return nil, err
	}
	grepT, err := NewGrepTool(mgr)
	if err != nil {
		return nil, err
	}
	reader, err := NewWorkspaceFileReader(mgr)
	if err != nil {
		return nil, err
	}
	readT := tools.NewReadTool(tools.ReadDeps{Files: reader})
	return []core.Tool{lsT, grepT, readT}, nil
}

type lsTool struct {
	mgr *workspace.Manager
}

type lsInput struct {
	Path      string `json:"path,omitempty"`
	Recursive bool   `json:"recursive,omitempty"`
	MaxDepth  *int   `json:"max_depth,omitempty"`
}

type lsEntry struct {
	relPath   string
	isDir     bool
	sizeBytes int64
	lines     int
	hasLines  bool
	isBinary  bool
	modTime   time.Time
}

func (t *lsTool) Name() string { return ToolNameLS }

func (t *lsTool) Description() string {
	return "List visible workspace directories and files under '.', 'company/', or 'projects/' with entry type, byte size, text line count, and last update time. Internal dotfiles and runtime database files are automatically hidden."
}

func (t *lsTool) Schema() json.RawMessage { return bytes.Clone(lsToolSchema) }

func (t *lsTool) SideEffect() core.SideEffect { return core.SideEffectReadOnly }

func (t *lsTool) ClassifyCall(ctx context.Context, call core.Call) (core.CallMetadata, error) {
	return readClassifyCallTarget(ctx, call.Input)
}

func (t *lsTool) Execute(ctx context.Context, call core.Call) (core.Result, error) {
	ctx = readNormalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return core.Result{}, err
	}
	in, normPath, maxDepth, err := lsParseInput(call.Input)
	if err != nil {
		return readErrorResult("invalid_arguments", "", fmt.Sprintf("invalid ls arguments: %v", err)), nil
	}
	target := tools.TargetPrefixWorkspace + normPath

	root, err := os.OpenRoot(t.mgr.DataDir())
	if err != nil {
		return readErrorResult("read_failed", target, fmt.Sprintf("failed to open workspace root: %v", err)), nil
	}
	defer func() { _ = root.Close() }()

	if normPath == "." {
		var (
			entries   []lsEntry
			truncated bool
		)
		if err := lsWalkRoot(ctx, t.mgr, root, in.Recursive, maxDepth, &entries, &truncated); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return core.Result{}, ctxErr
			}
			return readErrorResult("read_failed", target, fmt.Sprintf("failed to list %s: %v", normPath, err)), nil
		}
		return lsFormatResult(normPath, "dir", in.Recursive, entries, truncated), nil
	}

	absPath, canonRel, err := readResolveVisiblePath(t.mgr, normPath)
	if err != nil {
		return readErrorResult("invalid_arguments", target, fmt.Sprintf("invalid ls path %q: %v", normPath, err)), nil
	}
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return readErrorResult("not_found", target, fmt.Sprintf("path %s was not found", normPath)), nil
		}
		return readErrorResult("read_failed", target, fmt.Sprintf("failed to inspect %s: %v", normPath, err)), nil
	}

	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return readErrorResult("invalid_arguments", target, fmt.Sprintf("path %s is not a regular file or directory", normPath)), nil
		}
		entry, err := lsBuildFileEntry(root, canonRel, normPath, info)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return readErrorResult("not_found", target, fmt.Sprintf("path %s was not found", normPath)), nil
			}
			return readErrorResult("read_failed", target, fmt.Sprintf("failed to inspect file %s: %v", normPath, err)), nil
		}
		return lsFormatResult(normPath, "file", false, []lsEntry{entry}, false), nil
	}

	var (
		entries   []lsEntry
		truncated bool
	)
	if err := lsWalkDir(ctx, t.mgr, root, absPath, canonRel, normPath, 1, in.Recursive, maxDepth, &entries, &truncated); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return core.Result{}, ctxErr
		}
		return readErrorResult("read_failed", target, fmt.Sprintf("failed to list %s: %v", normPath, err)), nil
	}
	return lsFormatResult(normPath, "dir", in.Recursive, entries, truncated), nil
}

func lsParseInput(raw json.RawMessage) (lsInput, string, int, error) {
	var in lsInput
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := readDecodeJSONObject(raw, &in); err != nil {
			return lsInput{}, "", 0, err
		}
	}
	normPath, err := NormalizeVisibleRelPath(in.Path, true)
	if err != nil {
		return lsInput{}, "", 0, err
	}
	maxDepth := lsDefaultMaxDepth
	if in.MaxDepth != nil {
		if *in.MaxDepth <= 0 {
			return lsInput{}, "", 0, fmt.Errorf("max_depth must be >= 1, got %d", *in.MaxDepth)
		}
		maxDepth = min(*in.MaxDepth, lsMaxDepthCap)
	}
	return in, normPath, maxDepth, nil
}

func lsWalkRoot(
	ctx context.Context,
	mgr *workspace.Manager,
	root *os.Root,
	recursive bool,
	maxDepth int,
	entries *[]lsEntry,
	truncated *bool,
) error {
	for _, topName := range readVisibleTopDirs {
		if err := ctx.Err(); err != nil {
			return err
		}
		topAbs := filepath.Join(mgr.DataDir(), topName)
		linfo, err := os.Lstat(topAbs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			continue
		}
		resolvedAbs, canonRel, err := readResolveVisiblePath(mgr, topName)
		if err != nil {
			continue
		}
		info, err := os.Stat(resolvedAbs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		if len(*entries) >= lsMaxEntries {
			*truncated = true
			return nil
		}
		if info.IsDir() {
			*entries = append(*entries, lsEntry{
				relPath: topName,
				isDir:   true,
				modTime: info.ModTime().UTC(),
			})
			if recursive && maxDepth > 1 {
				if err := lsWalkDir(ctx, mgr, root, resolvedAbs, canonRel, topName, 2, true, maxDepth, entries, truncated); err != nil {
					return err
				}
				if *truncated {
					return nil
				}
			}
			continue
		}
		if info.Mode().IsRegular() {
			entry, err := lsBuildFileEntry(root, canonRel, topName, info)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return err
			}
			*entries = append(*entries, entry)
		}
	}
	return nil
}

func lsWalkDir(
	ctx context.Context,
	mgr *workspace.Manager,
	root *os.Root,
	dirAbs string,
	canonDir string,
	dirRel string,
	depth int,
	recursive bool,
	maxDepth int,
	entries *[]lsEntry,
	truncated *bool,
) error {
	return readWalkVisibleDir(ctx, mgr, dirAbs, canonDir, dirRel, depth, func(entry readWalkEntry) (bool, bool, error) {
		if len(*entries) >= lsMaxEntries {
			*truncated = true
			return false, true, nil
		}
		if entry.info.IsDir() {
			*entries = append(*entries, lsEntry{
				relPath: entry.displayRel,
				isDir:   true,
				modTime: entry.info.ModTime().UTC(),
			})
			return recursive && entry.depth < maxDepth, false, nil
		}
		built, err := lsBuildFileEntry(root, entry.canonRel, entry.displayRel, entry.info)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, false, nil
			}
			return false, false, err
		}
		*entries = append(*entries, built)
		return false, false, nil
	})
}

func lsBuildFileEntry(root *os.Root, canonRel, displayRel string, info os.FileInfo) (lsEntry, error) {
	entry := lsEntry{
		relPath:   displayRel,
		sizeBytes: info.Size(),
		modTime:   info.ModTime().UTC(),
	}
	if info.Size() > readMaxFileBytes {
		return entry, nil
	}
	data, _, err := readVisibleFileBytes(root, canonRel, displayRel)
	if err != nil {
		var tooLargeErr readFileTooLargeError
		if errors.As(err, &tooLargeErr) {
			return entry, nil
		}
		return lsEntry{}, err
	}
	if readIsBinaryOrInvalidUTF8(data) {
		entry.isBinary = true
		return entry, nil
	}
	entry.lines = readCountLines(data)
	entry.hasLines = true
	return entry, nil
}

func lsFormatResult(normPath, kind string, recursive bool, entries []lsEntry, truncated bool) core.Result {
	target := tools.TargetPrefixWorkspace + normPath
	var b strings.Builder
	fmt.Fprintf(&b, "target: %s\n", target)
	fmt.Fprintf(&b, "entries: %d (truncated: %t)", len(entries), truncated)
	for _, e := range entries {
		b.WriteByte('\n')
		updated := e.modTime.Format(time.RFC3339)
		if e.isDir {
			fmt.Fprintf(&b, "dir  %s/  updated=%s", e.relPath, updated)
			continue
		}
		switch {
		case e.isBinary:
			fmt.Fprintf(&b, "file %s  size=%d  binary=true  updated=%s", e.relPath, e.sizeBytes, updated)
		case e.hasLines:
			fmt.Fprintf(&b, "file %s  size=%d  lines=%d  updated=%s", e.relPath, e.sizeBytes, e.lines, updated)
		default:
			fmt.Fprintf(&b, "file %s  size=%d  lines=unknown  updated=%s", e.relPath, e.sizeBytes, updated)
		}
	}
	return core.Result{
		Output: b.String(),
		Metadata: map[string]string{
			"target":      target,
			"path":        normPath,
			"kind":        kind,
			"entry_count": strconv.Itoa(len(entries)),
			"truncated":   strconv.FormatBool(truncated),
			"recursive":   strconv.FormatBool(recursive),
		},
	}
}

type grepTool struct {
	mgr *workspace.Manager
}

type grepInput struct {
	Query           string `json:"query"`
	Path            string `json:"path,omitempty"`
	CaseInsensitive bool   `json:"case_insensitive,omitempty"`
	Limit           *int   `json:"limit,omitempty"`
}

type grepMatch struct {
	relPath string
	lineNo  int
	snippet string
}

func (t *grepTool) Name() string { return ToolNameGrep }

func (t *grepTool) Description() string {
	return "Search visible workspace UTF-8 files under '.', 'company/', or 'projects/' using deterministic literal substring matching. Returns '<rel_path>:<line_no>: <snippet>' lines and truncation metadata."
}

func (t *grepTool) Schema() json.RawMessage { return bytes.Clone(grepToolSchema) }

func (t *grepTool) SideEffect() core.SideEffect { return core.SideEffectReadOnly }

func (t *grepTool) ClassifyCall(ctx context.Context, call core.Call) (core.CallMetadata, error) {
	return readClassifyCallTarget(ctx, call.Input)
}

func (t *grepTool) Execute(ctx context.Context, call core.Call) (core.Result, error) {
	ctx = readNormalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return core.Result{}, err
	}
	in, normPath, limit, err := grepParseInput(call.Input)
	if err != nil {
		return readErrorResult("invalid_arguments", "", fmt.Sprintf("invalid grep arguments: %v", err)), nil
	}
	target := tools.TargetPrefixWorkspace + normPath

	root, err := os.OpenRoot(t.mgr.DataDir())
	if err != nil {
		return readErrorResult("read_failed", target, fmt.Sprintf("failed to open workspace root: %v", err)), nil
	}
	defer func() { _ = root.Close() }()

	needle := in.Query
	if in.CaseInsensitive {
		needle = strings.ToLower(needle)
	}

	var (
		matches   []grepMatch
		truncated bool
	)

	if normPath == "." {
		if err := grepWalkRoot(ctx, t.mgr, root, in.Query, needle, in.CaseInsensitive, limit, &matches, &truncated); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return core.Result{}, ctxErr
			}
			return readErrorResult("read_failed", target, fmt.Sprintf("failed to grep workspace: %v", err)), nil
		}
		return grepFormatResult(normPath, in.Query, in.CaseInsensitive, matches, truncated), nil
	}

	absPath, canonRel, err := readResolveVisiblePath(t.mgr, normPath)
	if err != nil {
		return readErrorResult("invalid_arguments", target, fmt.Sprintf("invalid grep path %q: %v", normPath, err)), nil
	}
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return readErrorResult("not_found", target, fmt.Sprintf("path %s was not found", normPath)), nil
		}
		return readErrorResult("read_failed", target, fmt.Sprintf("failed to inspect %s: %v", normPath, err)), nil
	}

	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return readErrorResult("invalid_arguments", target, fmt.Sprintf("path %s is not a regular file", normPath)), nil
		}
		if info.Size() > readMaxFileBytes {
			return readErrorResult("invalid_arguments", target, fmt.Sprintf("file %s exceeds searchable size limit", normPath)), nil
		}
		data, _, err := readVisibleFileBytes(root, canonRel, normPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return readErrorResult("not_found", target, fmt.Sprintf("path %s was not found", normPath)), nil
			}
			var tooLargeErr readFileTooLargeError
			if errors.As(err, &tooLargeErr) {
				return readErrorResult("invalid_arguments", target, fmt.Sprintf("file %s exceeds searchable size limit", normPath)), nil
			}
			return readErrorResult("read_failed", target, fmt.Sprintf("failed to read %s: %v", normPath, err)), nil
		}
		if readIsBinaryOrInvalidUTF8(data) {
			return readErrorResult("binary_file", target, fmt.Sprintf("file %s is not valid UTF-8 text", normPath)), nil
		}
		grepSearchBytes(normPath, data, in.Query, needle, in.CaseInsensitive, limit, &matches, &truncated)
		return grepFormatResult(normPath, in.Query, in.CaseInsensitive, matches, truncated), nil
	}

	if err := grepWalkDir(ctx, t.mgr, root, absPath, canonRel, normPath, in.Query, needle, in.CaseInsensitive, limit, &matches, &truncated); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return core.Result{}, ctxErr
		}
		return readErrorResult("read_failed", target, fmt.Sprintf("failed to grep %s: %v", normPath, err)), nil
	}
	return grepFormatResult(normPath, in.Query, in.CaseInsensitive, matches, truncated), nil
}

func grepParseInput(raw json.RawMessage) (grepInput, string, int, error) {
	var in grepInput
	if err := readDecodeJSONObject(raw, &in); err != nil {
		return grepInput{}, "", 0, err
	}
	if !utf8.ValidString(in.Query) {
		return grepInput{}, "", 0, errors.New("query must be valid UTF-8")
	}
	if strings.TrimSpace(in.Query) == "" {
		return grepInput{}, "", 0, errors.New("query must not be empty")
	}
	normPath, err := NormalizeVisibleRelPath(in.Path, true)
	if err != nil {
		return grepInput{}, "", 0, err
	}
	limit := grepDefaultLimit
	if in.Limit != nil {
		if *in.Limit <= 0 {
			return grepInput{}, "", 0, fmt.Errorf("limit must be >= 1, got %d", *in.Limit)
		}
		limit = min(*in.Limit, grepMaxLimit)
	}
	return in, normPath, limit, nil
}

func grepWalkRoot(
	ctx context.Context,
	mgr *workspace.Manager,
	root *os.Root,
	rawQuery, needle string,
	caseInsensitive bool,
	limit int,
	matches *[]grepMatch,
	truncated *bool,
) error {
	for _, topName := range readVisibleTopDirs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if *truncated {
			return nil
		}
		topAbs := filepath.Join(mgr.DataDir(), topName)
		linfo, err := os.Lstat(topAbs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			continue
		}
		resolvedAbs, canonRel, err := readResolveVisiblePath(mgr, topName)
		if err != nil {
			continue
		}
		info, err := os.Stat(resolvedAbs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		if !info.IsDir() {
			continue
		}
		if err := grepWalkDir(ctx, mgr, root, resolvedAbs, canonRel, topName, rawQuery, needle, caseInsensitive, limit, matches, truncated); err != nil {
			return err
		}
	}
	return nil
}

func grepWalkDir(
	ctx context.Context,
	mgr *workspace.Manager,
	root *os.Root,
	dirAbs, canonDir, dirRel, rawQuery, needle string,
	caseInsensitive bool,
	limit int,
	matches *[]grepMatch,
	truncated *bool,
) error {
	return readWalkVisibleDir(ctx, mgr, dirAbs, canonDir, dirRel, 1, func(entry readWalkEntry) (bool, bool, error) {
		if *truncated {
			return false, true, nil
		}
		if entry.info.IsDir() {
			return true, false, nil
		}
		if entry.info.Size() > readMaxFileBytes {
			return false, false, nil
		}
		data, _, err := readVisibleFileBytes(root, entry.canonRel, entry.displayRel)
		if err != nil {
			var tooLargeErr readFileTooLargeError
			if errors.Is(err, os.ErrNotExist) || errors.As(err, &tooLargeErr) {
				return false, false, nil
			}
			return false, false, err
		}
		if readIsBinaryOrInvalidUTF8(data) {
			return false, false, nil
		}
		grepSearchBytes(entry.displayRel, data, rawQuery, needle, caseInsensitive, limit, matches, truncated)
		return false, *truncated, nil
	})
}

func grepSearchBytes(
	relPath string,
	data []byte,
	rawQuery, needle string,
	caseInsensitive bool,
	limit int,
	matches *[]grepMatch,
	truncated *bool,
) {
	if len(data) == 0 || *truncated {
		return
	}
	text := string(data)
	lineNo := 0
	for len(text) > 0 {
		lineNo++
		var line string
		if idx := strings.IndexByte(text, '\n'); idx >= 0 {
			line = text[:idx]
			text = text[idx+1:]
		} else {
			line = text
			text = ""
		}
		line = strings.TrimSuffix(line, "\r")

		matched := false
		if caseInsensitive {
			matched = strings.Contains(strings.ToLower(line), needle)
		} else {
			matched = strings.Contains(line, rawQuery)
		}
		if !matched {
			continue
		}
		if len(*matches) >= limit {
			*truncated = true
			return
		}
		*matches = append(*matches, grepMatch{
			relPath: relPath,
			lineNo:  lineNo,
			snippet: grepFormatSnippet(line, rawQuery, needle, caseInsensitive, grepMaxLineRunes),
		})
	}
}

func grepFormatSnippet(line, rawQuery, needle string, caseInsensitive bool, maxRunes int) string {
	trimmed := strings.TrimSpace(line)
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}

	matchStart := 0
	matchLen := utf8.RuneCountInString(rawQuery)
	if caseInsensitive {
		lowered := strings.ToLower(trimmed)
		if idx := strings.Index(lowered, needle); idx >= 0 {
			matchStart = utf8.RuneCountInString(lowered[:idx])
		}
		matchLen = utf8.RuneCountInString(needle)
	} else if idx := strings.Index(trimmed, rawQuery); idx >= 0 {
		matchStart = utf8.RuneCountInString(trimmed[:idx])
	}
	if matchStart >= len(runes) {
		matchStart = max(0, len(runes)-1)
	}
	matchLen = max(1, min(matchLen, maxRunes))

	start := 0
	end := maxRunes
	if matchStart+matchLen > maxRunes {
		start = max(0, matchStart-(maxRunes-matchLen)/2)
		end = min(len(runes), start+maxRunes)
		if end-start < maxRunes {
			start = max(0, end-maxRunes)
		}
	}

	var b strings.Builder
	if start > 0 {
		b.WriteString("...")
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		b.WriteString("...")
	}
	return b.String()
}

func grepFormatResult(normPath, query string, caseInsensitive bool, matches []grepMatch, truncated bool) core.Result {
	target := tools.TargetPrefixWorkspace + normPath
	var b strings.Builder
	fmt.Fprintf(&b, "target: %s\n", target)
	fmt.Fprintf(&b, "matches: %d (truncated: %t)", len(matches), truncated)
	for _, m := range matches {
		fmt.Fprintf(&b, "\n%s:%d: %s", m.relPath, m.lineNo, m.snippet)
	}
	return core.Result{
		Output: b.String(),
		Metadata: map[string]string{
			"target":           target,
			"path":             normPath,
			"query":            query,
			"match_count":      strconv.Itoa(len(matches)),
			"truncated":        strconv.FormatBool(truncated),
			"case_insensitive": strconv.FormatBool(caseInsensitive),
		},
	}
}

type readWorkspaceFileReader struct {
	mgr *workspace.Manager
}

func (r *readWorkspaceFileReader) ReadFile(ctx context.Context, req tools.ReadFileRequest) (tools.ReadFileResult, error) {
	ctx = readNormalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return tools.ReadFileResult{}, err
	}
	if req.Offset < 0 || req.Limit < 0 {
		return tools.ReadFileResult{}, fmt.Errorf("%w: offset and limit must be >= 0", tools.ErrInvalidResourceTarget)
	}

	relPath, err := NormalizeVisibleRelPath(req.Path, false)
	if err != nil {
		return tools.ReadFileResult{}, fmt.Errorf("%w: %w", tools.ErrInvalidResourceTarget, err)
	}
	absPath, canonRel, err := readResolveVisiblePath(r.mgr, relPath)
	if err != nil {
		return tools.ReadFileResult{}, fmt.Errorf("%w: %w", tools.ErrInvalidResourceTarget, err)
	}

	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return tools.ReadFileResult{}, fmt.Errorf("%w: %s", tools.ErrNotFound, relPath)
		}
		return tools.ReadFileResult{}, fmt.Errorf("stat %s: %w", relPath, err)
	}
	if info.IsDir() {
		return tools.ReadFileResult{}, fmt.Errorf("%w: %s is a directory; use the ls tool to list its entries", tools.ErrInvalidResourceTarget, relPath)
	}
	if !info.Mode().IsRegular() {
		return tools.ReadFileResult{}, fmt.Errorf("%w: %s is not a regular file", tools.ErrInvalidResourceTarget, relPath)
	}
	if info.Size() > readMaxFileBytes {
		return tools.ReadFileResult{}, fmt.Errorf("%w: %s (%d bytes) exceeds read limit (%d bytes)", tools.ErrInvalidResourceTarget, relPath, info.Size(), readMaxFileBytes)
	}

	root, err := os.OpenRoot(r.mgr.DataDir())
	if err != nil {
		return tools.ReadFileResult{}, fmt.Errorf("open workspace root: %w", err)
	}
	defer func() { _ = root.Close() }()

	data, fileInfo, err := readVisibleFileBytes(root, canonRel, relPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return tools.ReadFileResult{}, fmt.Errorf("%w: %s", tools.ErrNotFound, relPath)
		}
		return tools.ReadFileResult{}, err
	}
	if readIsBinaryOrInvalidUTF8(data) {
		return tools.ReadFileResult{}, fmt.Errorf("%w: %s is not valid UTF-8 text", tools.ErrBinaryFile, relPath)
	}

	fullContent := string(data)
	version := ComputeContentVersion(fullContent)

	offset := req.Offset
	if offset <= 0 {
		offset = 1
	}
	limit := req.Limit
	if limit <= 0 {
		limit = readDefaultLineLimit
	}
	sliced := readSliceTextLines(fullContent, offset, limit, readDefaultMaxBytes)

	return tools.ReadFileResult{
		Path:             relPath,
		Content:          sliced.content,
		Version:          version,
		StartLine:        sliced.startLine,
		EndLine:          sliced.endLine,
		TotalLines:       sliced.totalLines,
		TotalBytes:       fileInfo.Size(),
		Truncated:        sliced.truncated,
		NextOffset:       sliced.nextOffset,
		WrappedLongLines: sliced.wrappedLongLines,
	}, nil
}

type readPathEnvelope struct {
	Path *string `json:"path"`
}

// readClassifyCallTarget extracts the canonical target for ls/grep pre-execution classification
// without coupling non-path argument validation or visible-scope rejection, so PolicyHook can
// consistently intercept out-of-scope targets while valid-path argument typos reach Execute.
func readClassifyCallTarget(ctx context.Context, raw json.RawMessage) (core.CallMetadata, error) {
	ctx = readNormalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return core.CallMetadata{SideEffect: core.SideEffectUnknown}, err
	}

	rawPath := ""
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 {
		if trimmed[0] != '{' {
			return core.CallMetadata{SideEffect: core.SideEffectUnknown}, errors.New("input must be a JSON object")
		}
		var env readPathEnvelope
		if err := json.Unmarshal(trimmed, &env); err != nil {
			return core.CallMetadata{SideEffect: core.SideEffectUnknown}, fmt.Errorf("invalid input JSON: %w", err)
		}
		if env.Path != nil {
			rawPath = *env.Path
		}
	}

	return core.CallMetadata{
		ResolvedTarget: readFormatClassifiedTarget(rawPath),
		SideEffect:     core.SideEffectReadOnly,
	}, nil
}

func readFormatClassifiedTarget(rawPath string) string {
	if normPath, err := NormalizeVisibleRelPath(rawPath, true); err == nil {
		return tools.TargetPrefixWorkspace + normPath
	}
	if parsed, err := tools.ParseResourceTarget(rawPath); err == nil {
		return parsed.ResolvedTarget
	}
	return tools.TargetPrefixWorkspace + strings.TrimSpace(rawPath)
}

type readWalkEntry struct {
	displayRel string
	canonRel   string
	absPath    string
	info       os.FileInfo
	depth      int
}

func readWalkVisibleDir(
	ctx context.Context,
	mgr *workspace.Manager,
	dirAbs string,
	canonDir string,
	dirRel string,
	depth int,
	visit func(readWalkEntry) (descend bool, stop bool, err error),
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dirEntries, err := os.ReadDir(dirAbs)
	if err != nil {
		if depth > 1 && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	slices.SortFunc(dirEntries, func(a, b os.DirEntry) int {
		return cmp.Compare(a.Name(), b.Name())
	})

	for _, de := range dirEntries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := de.Name()
		if IsHiddenSegment(name) {
			continue
		}
		childRel := path.Join(dirRel, name)
		isSymlink := de.Type()&os.ModeSymlink != 0

		var (
			childAbs string
			canonRel string
			info     os.FileInfo
		)
		if isSymlink {
			// Skip directory symlinks and symlinks escaping the workspace/subdomain or targeting hidden files.
			resolvedAbs, resolvedCanon, rerr := readResolveVisiblePath(mgr, childRel)
			if rerr != nil {
				continue
			}
			st, serr := os.Stat(resolvedAbs)
			if serr != nil || st.IsDir() {
				continue
			}
			childAbs = resolvedAbs
			canonRel = resolvedCanon
			info = st
		} else {
			childAbs = filepath.Join(dirAbs, name)
			canonRel = path.Join(canonDir, name)
			st, serr := de.Info()
			if serr != nil {
				if errors.Is(serr, os.ErrNotExist) {
					continue
				}
				return serr
			}
			info = st
		}

		if !info.IsDir() && !info.Mode().IsRegular() {
			continue
		}

		descend, stop, verr := visit(readWalkEntry{
			displayRel: childRel,
			canonRel:   canonRel,
			absPath:    childAbs,
			info:       info,
			depth:      depth,
		})
		if verr != nil {
			return verr
		}
		if stop {
			return nil
		}
		if info.IsDir() && descend {
			if err := readWalkVisibleDir(ctx, mgr, childAbs, canonRel, childRel, depth+1, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

func readNormalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func readDecodeJSONObject(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return errors.New("input JSON object is required")
	}
	if trimmed[0] != '{' {
		return errors.New("input must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid input JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("input must contain a single JSON object")
	}
	return nil
}

func readErrorResult(code, target, msg string) core.Result {
	meta := make(map[string]string, 2)
	if code != "" {
		meta["error_code"] = code
	}
	if target != "" {
		meta["target"] = target
	}
	return core.Result{
		Output:   msg,
		IsError:  true,
		Metadata: meta,
	}
}

// readResolveVisiblePath resolves relPath inside mgr's workspace root and rejects directory symlinks,
// hidden targets, workspace escapes, and cross-subdomain symlinks.
func readResolveVisiblePath(mgr *workspace.Manager, relPath string) (string, string, error) {
	if err := readRejectDirectorySymlinks(mgr.DataDir(), relPath); err != nil {
		return "", "", err
	}
	absPath, err := mgr.ResolvePath(relPath)
	if err != nil {
		return "", "", err
	}
	canonRelOS, err := filepath.Rel(mgr.DataDir(), absPath)
	if err != nil {
		return "", "", fmt.Errorf("%w: %w", workspace.ErrPathEscape, err)
	}
	canonRel := filepath.ToSlash(canonRelOS)
	if canonRel == "." || canonRel == ".." || strings.HasPrefix(canonRel, "../") {
		return "", "", fmt.Errorf("%w: %q escapes visible workspace scope", workspace.ErrPathEscape, relPath)
	}
	normalizedCanon, err := NormalizeVisibleRelPath(canonRel, false)
	if err != nil {
		return "", "", fmt.Errorf("%w: resolved target of %q is outside visible scope", ErrPathOutsideScope, relPath)
	}
	if !readWithinSameSubdomain(relPath, normalizedCanon) {
		return "", "", fmt.Errorf("%w: %q resolves outside its subdomain", ErrPathOutsideScope, relPath)
	}
	return absPath, normalizedCanon, nil
}

// readRejectDirectorySymlinks rejects any symlinked directory component inside the workspace tree
// so neither direct lookups nor traversal can follow alias or cyclic directory symlinks.
func readRejectDirectorySymlinks(rootDir, relPath string) error {
	parts := strings.Split(relPath, "/")
	cur := rootDir
	for i, seg := range parts {
		cur = filepath.Join(cur, seg)
		linfo, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if linfo.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if i < len(parts)-1 {
			return fmt.Errorf("%w: directory symlink in %q is not allowed", ErrPathOutsideScope, relPath)
		}
		if st, serr := os.Stat(cur); serr == nil && st.IsDir() {
			return fmt.Errorf("%w: directory symlink %q is not allowed", ErrPathOutsideScope, relPath)
		}
	}
	return nil
}

func readWithinSameSubdomain(requested, canonical string) bool {
	reqParts := strings.Split(requested, "/")
	canonParts := strings.Split(canonical, "/")
	if len(reqParts) == 0 || len(canonParts) == 0 || reqParts[0] != canonParts[0] {
		return false
	}
	if reqParts[0] == "projects" && len(reqParts) >= 2 {
		return len(canonParts) >= 2 && reqParts[1] == canonParts[1]
	}
	return true
}

type readFileTooLargeError struct {
	relPath  string
	maxBytes int64
}

func (e readFileTooLargeError) Error() string {
	return fmt.Sprintf("%s exceeds read limit (%d bytes)", e.relPath, e.maxBytes)
}

func readVisibleFileBytes(root *os.Root, canonRel, displayRel string) ([]byte, os.FileInfo, error) {
	f, err := root.Open(filepath.FromSlash(canonRel))
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, nil, fmt.Errorf("stat %s: %w", displayRel, err)
	}
	if info.IsDir() {
		return nil, nil, fmt.Errorf("%w: %s is a directory", tools.ErrInvalidResourceTarget, displayRel)
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: %s is not a regular file", tools.ErrInvalidResourceTarget, displayRel)
	}
	if info.Size() > readMaxFileBytes {
		return nil, nil, fmt.Errorf("%w: %w", tools.ErrInvalidResourceTarget, readFileTooLargeError{relPath: displayRel, maxBytes: readMaxFileBytes})
	}

	data, err := io.ReadAll(io.LimitReader(f, readMaxFileBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", displayRel, err)
	}
	if int64(len(data)) > readMaxFileBytes {
		return nil, nil, fmt.Errorf("%w: %w", tools.ErrInvalidResourceTarget, readFileTooLargeError{relPath: displayRel, maxBytes: readMaxFileBytes})
	}
	return data, info, nil
}

func readIsBinaryOrInvalidUTF8(data []byte) bool {
	return bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)
}

func readCountLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := bytes.Count(data, []byte{'\n'})
	if data[len(data)-1] != '\n' {
		n++
	}
	return n
}

type readTextSlice struct {
	content          string
	totalLines       int
	startLine        int
	endLine          int
	nextOffset       int
	truncated        bool
	wrappedLongLines bool
}

func readSliceTextLines(text string, offset, limit, maxBytes int) readTextSlice {
	if text == "" {
		return readTextSlice{}
	}
	lines, wrapped := readSplitWrappedLines(text, maxBytes)
	totalLines := len(lines)
	if offset > totalLines {
		return readTextSlice{
			totalLines:       totalLines,
			wrappedLongLines: wrapped,
		}
	}

	startIdx := offset - 1
	endIdx := startIdx + min(limit, totalLines-startIdx)

	var b strings.Builder
	actualEnd := startIdx
	for i := startIdx; i < endIdx; i++ {
		line := lines[i]
		if b.Len() > 0 && b.Len()+len(line) > maxBytes {
			break
		}
		b.WriteString(line)
		actualEnd = i + 1
	}

	truncated := actualEnd < totalLines
	nextOffset := 0
	if truncated && actualEnd > 0 {
		nextOffset = actualEnd + 1
	}
	return readTextSlice{
		content:          b.String(),
		totalLines:       totalLines,
		startLine:        offset,
		endLine:          actualEnd,
		nextOffset:       nextOffset,
		truncated:        truncated,
		wrappedLongLines: wrapped,
	}
}

func readSplitWrappedLines(s string, maxBytes int) ([]string, bool) {
	rawLines := readSplitLinesPreserveEnding(s)
	if maxBytes <= 0 {
		return rawLines, false
	}
	var (
		out     []string
		wrapped bool
	)
	for _, line := range rawLines {
		if len(line) <= maxBytes {
			out = append(out, line)
			continue
		}
		wrapped = true
		rem := line
		for len(rem) > maxBytes {
			cut := readUTF8SafeCut(rem, maxBytes)
			out = append(out, rem[:cut])
			rem = rem[cut:]
		}
		if len(rem) > 0 {
			out = append(out, rem)
		}
	}
	return out, wrapped
}

func readSplitLinesPreserveEnding(s string) []string {
	var lines []string
	for len(s) > 0 {
		idx := strings.IndexByte(s, '\n')
		if idx < 0 {
			lines = append(lines, s)
			break
		}
		lines = append(lines, s[:idx+1])
		s = s[idx+1:]
	}
	return lines
}

func readUTF8SafeCut(s string, maxBytes int) int {
	if len(s) <= maxBytes {
		return len(s)
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	if n == 0 {
		_, size := utf8.DecodeRuneInString(s)
		return size
	}
	return n
}
