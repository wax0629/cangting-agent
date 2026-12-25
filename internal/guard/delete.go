package guard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

// CheckDeleteAllowed performs a side-effect-free preflight check on whether an agent may delete relPath.
func (g *Guard) CheckDeleteAllowed(relPath string) error {
	g.mu.RLock()
	defer g.mu.RUnlock()

	_, err := g.prepareDeleteTarget(relPath)
	return err
}

// Delete removes an unreferenced deliverable draft and atomically cleans its firewall audit entry.
func (g *Guard) Delete(ctx context.Context, relPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	target, err := g.prepareDeleteTarget(relPath)
	if err != nil {
		return err
	}

	if err := g.checkDeliverableNotReferenced(target); err != nil {
		return err
	}

	backupContent, err := g.mgr.ReadProjectMarkdown(target.projectID, target.projectRelPath)
	if err != nil {
		return err
	}

	audits, err := g.mgr.ReadAudits(target.projectID)
	hasAuditRecord := false
	if err != nil {
		if !errors.Is(err, workspace.ErrNotFound) {
			return err
		}
	} else if audits.Records != nil {
		_, hasAuditRecord = audits.Records[target.projectRelPath]
	}

	if err := g.mgr.DeleteProjectMarkdown(target.projectID, target.projectRelPath); err != nil {
		return err
	}

	if !hasAuditRecord {
		return nil
	}

	delete(audits.Records, target.projectRelPath)
	if saveErr := g.mgr.SaveAudits(target.projectID, audits); saveErr != nil {
		if rollbackErr := g.mgr.WriteProjectMarkdown(target.projectID, target.projectRelPath, backupContent); rollbackErr != nil {
			return errors.Join(
				saveErr,
				fmt.Errorf("guard: rollback deleted %s failed: %w", target.relPath, rollbackErr),
			)
		}
		return saveErr
	}

	return nil
}

func (g *Guard) prepareDeleteTarget(relPath string) (resolvedTarget, error) {
	parts, err := splitManagedParts(relPath)
	if err != nil {
		return resolvedTarget{}, err
	}

	canonicalRel := path.Join(parts...)
	absPath, err := g.mgr.ResolvePath(canonicalRel)
	if err != nil {
		return resolvedTarget{}, fmt.Errorf("%w: %w", ErrReadOnlyTarget, err)
	}

	target, err := classifyTarget(parts, canonicalRel, absPath)
	if err != nil {
		return resolvedTarget{}, err
	}

	projectDir, err := g.ensureProjectDirExists(target.projectID)
	if err != nil {
		return resolvedTarget{}, err
	}
	if !isWithinBaseDir(projectDir, target.absPath) {
		return resolvedTarget{}, fmt.Errorf("%w: %w: target escapes project %q", ErrReadOnlyTarget, workspace.ErrPathEscape, target.projectID)
	}

	switch target.kind {
	case targetKindSource:
		return resolvedTarget{}, fmt.Errorf(
			"%w: %s cannot be deleted; raw source files are immutable for agent",
			ErrSourceImmutable, target.relPath,
		)
	case targetKindDeliverable:
	default:
		return resolvedTarget{}, fmt.Errorf(
			"%w: %s cannot be deleted by agent; only deliverables/<person_id|_shared>/<name>.md drafts may be deleted",
			ErrReadOnlyTarget, target.relPath,
		)
	}

	// Confine resolved symlinks strictly inside deliverables/ so a link cannot point to sibling project files.
	deliverablesDir, err := g.mgr.ResolvePath(path.Join(guardProjectsDir, target.projectID, guardDeliverablesDir))
	if err != nil {
		return resolvedTarget{}, fmt.Errorf("%w: %w", ErrReadOnlyTarget, err)
	}
	if !isWithinBaseDir(projectDir, deliverablesDir) || !isWithinBaseDir(deliverablesDir, target.absPath) {
		return resolvedTarget{}, fmt.Errorf(
			"%w: %w: target escapes deliverables in project %q",
			ErrReadOnlyTarget, workspace.ErrPathEscape, target.projectID,
		)
	}

	// Reject any symlink segment (including intra-deliverables aliases and dangling links) so
	// board.json reference checks and .audits.json cleanup strictly match the physical file.
	var leafInfo os.FileInfo
	cur := projectDir
	for i, seg := range target.subParts {
		cur = filepath.Join(cur, seg)
		linfo, lerr := os.Lstat(cur)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				leafInfo = nil
				break
			}
			return resolvedTarget{}, fmt.Errorf("guard: lstat %s: %w", target.relPath, lerr)
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			return resolvedTarget{}, fmt.Errorf(
				"%w: %w: symlink is forbidden in deliverable path %s",
				ErrReadOnlyTarget, workspace.ErrPathEscape, target.relPath,
			)
		}
		if i < len(target.subParts)-1 {
			if !linfo.IsDir() {
				return resolvedTarget{}, fmt.Errorf("%w: parent component of %s is not a directory", ErrReadOnlyTarget, target.relPath)
			}
			continue
		}
		leafInfo = linfo
	}

	exists, aliasConflict, err := inspectExactCasePath(projectDir, target.subParts, target.relPath)
	if err != nil {
		return resolvedTarget{}, err
	}
	if aliasConflict != "" {
		return resolvedTarget{}, fmt.Errorf(
			"%w: %s conflicts with existing path component %q differing only by case; use exact casing",
			ErrValidationFailed, target.relPath, aliasConflict,
		)
	}
	if !exists {
		return resolvedTarget{}, fmt.Errorf("%w: %s", workspace.ErrNotFound, target.relPath)
	}
	if leafInfo == nil || !leafInfo.Mode().IsRegular() {
		return resolvedTarget{}, fmt.Errorf("%w: %s must be a regular file", ErrReadOnlyTarget, target.relPath)
	}
	expectedAbs := filepath.Join(projectDir, filepath.FromSlash(target.projectRelPath))
	if target.absPath != expectedAbs {
		return resolvedTarget{}, fmt.Errorf(
			"%w: %w: resolved path for %s does not match canonical deliverable location",
			ErrReadOnlyTarget, workspace.ErrPathEscape, target.relPath,
		)
	}

	return target, nil
}

func (g *Guard) checkDeliverableNotReferenced(target resolvedTarget) error {
	board, err := g.mgr.ReadBoard(target.projectID)
	if err != nil {
		if errors.Is(err, workspace.ErrNotFound) {
			return nil
		}
		return err
	}

	var referencingIDs []string
	for _, item := range board.Items {
		if item.DeliverablePath == target.projectRelPath {
			referencingIDs = append(referencingIDs, item.ID)
		}
	}
	if len(referencingIDs) > 0 {
		return fmt.Errorf(
			"%w: cannot delete deliverable %s still referenced by board.json item(s) %s (deliverable_path=%q); 请先更新或清空 board.json 中对应事项的 deliverable_path 后再删除废弃草稿",
			ErrValidationFailed, target.relPath, strings.Join(referencingIDs, ", "), target.projectRelPath,
		)
	}
	return nil
}
