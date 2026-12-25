package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/workspace"
)

// Canonical model-visible workspace tool names mounted alongside Eri's standard read/write/edit tools.
const (
	ToolNameLS   = "ls"
	ToolNameGrep = "grep"
	ToolNameRM   = "rm"
)

var (
	// ErrPathOutsideScope indicates a tool path escapes the visible company/ and projects/ workspace scopes.
	ErrPathOutsideScope = errors.New("agent: path is outside visible workspace scope (company/ or projects/)")
)

// MutationGuard abstracts the deterministic write/edit/delete gate enforced by internal/guard.
type MutationGuard interface {
	CheckTargetAllowed(relPath string, isEdit bool) error
	Write(ctx context.Context, req guard.WriteRequest) (guard.MutationResult, error)
	Edit(ctx context.Context, req guard.EditRequest) (guard.MutationResult, error)
	CheckDeleteAllowed(relPath string) error
	Delete(ctx context.Context, relPath string) error
}

// ComputeContentVersion returns a deterministic SHA-256 fingerprint for optimistic concurrency checks.
func ComputeContentVersion(content string) string {
	sum := sha256.Sum256([]byte(content))
	return "sha256:" + hex.EncodeToString(sum[:8])
}

// IsHiddenSegment reports whether a single path segment is an internal dotfile or hidden directory.
func IsHiddenSegment(seg string) bool {
	return strings.HasPrefix(seg, ".")
}

// NormalizeVisibleRelPath canonicalizes a workspace-relative path and restricts access strictly
// to "." (only when allowRoot is true) or visible paths under company/... and projects/...
// Internal dotfiles (.audits.json, .last_diff.json, .transfer_journal.json) and top-level
// runtime files (such as SQLite state.db) are rejected.
func NormalizeVisibleRelPath(raw string, allowRoot bool) (string, error) {
	if !utf8.ValidString(raw) {
		return "", fmt.Errorf("%w: path must be valid UTF-8", workspace.ErrInvalidPath)
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: path contains control characters", workspace.ErrInvalidPath)
		}
	}

	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "workspace:")
	if trimmed == "" || trimmed == "." {
		if allowRoot {
			return ".", nil
		}
		return "", fmt.Errorf("%w: file path is required", workspace.ErrInvalidPath)
	}
	if strings.Contains(trimmed, "\\") || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "~") || filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("%w: absolute, home-relative, or backslash path %q is forbidden", workspace.ErrPathEscape, raw)
	}

	rawParts := strings.Split(trimmed, "/")
	parts := make([]string, 0, len(rawParts))
	for _, seg := range rawParts {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			return "", fmt.Errorf("%w: traversal segment in %q", workspace.ErrPathEscape, raw)
		}
		if IsHiddenSegment(seg) {
			return "", fmt.Errorf("%w: hidden internal file %q is not accessible", ErrPathOutsideScope, raw)
		}
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		if allowRoot {
			return ".", nil
		}
		return "", fmt.Errorf("%w: empty path", workspace.ErrInvalidPath)
	}
	if parts[0] != "company" && parts[0] != "projects" {
		return "", fmt.Errorf("%w: %q (must target company/ or projects/)", ErrPathOutsideScope, raw)
	}
	return strings.Join(parts, "/"), nil
}
