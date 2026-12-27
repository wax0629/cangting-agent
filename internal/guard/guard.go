package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

const (
	guardProjectsDir       = "projects"
	guardCompanyDir        = "company"
	guardSourcesDir        = "sources"
	guardDeliverablesDir   = "deliverables"
	guardAgentMDFile       = "AGENT.md"
	guardProjectJSON       = "project.json"
	guardPeopleJSON        = "people.json"
	guardBoardJSON         = "board.json"
	guardAuditsJSON        = ".audits.json"
	guardLastDiffJSON      = ".last_diff.json"
	noticeNoCompanyManual  = "notice_company_manual_missing"
	noticeNoManualSummary  = "公司产品手册缺失提示"
	noticeNoManualNoteText = "未找到 company/product-manual.md，本次仅依据项目守则与个人沟通边界审校；请补充公司产品手册或由用户确认无需手册"
)

var (
	workspaceLocksMu sync.Mutex
	workspaceLocks   = map[string]*sync.RWMutex{}
)

func lockForWorkspace(dataDir string) *sync.RWMutex {
	workspaceLocksMu.Lock()
	defer workspaceLocksMu.Unlock()

	if mu, ok := workspaceLocks[dataDir]; ok {
		return mu
	}
	mu := &sync.RWMutex{}
	workspaceLocks[dataDir] = mu
	return mu
}

// WorkspaceLock returns the shared transaction lock coordinating multi-file
// workspace mutations across guard and HTTP server handlers for the same canonical dataDir.
func WorkspaceLock(dataDir string) *sync.RWMutex {
	return lockForWorkspace(dataDir)
}

// Option configures a Guard instance.
type Option func(*Guard)

// WithClock overrides the clock used to stamp FirewallAuditRecord.CheckedAt.
func WithClock(fn func() time.Time) Option {
	return func(g *Guard) {
		if fn != nil {
			g.now = fn
		}
	}
}

// Guard enforces deterministic path, schema, verbatim evidence, decision regression,
// and outbound firewall checks before committing agent file mutations.
type Guard struct {
	mgr      *workspace.Manager
	reviewer Reviewer
	now      func() time.Time
	mu       *sync.RWMutex
}

// New constructs a Guard backed by mgr and an optional outbound deliverable reviewer.
func New(mgr *workspace.Manager, reviewer Reviewer, opts ...Option) (*Guard, error) {
	if mgr == nil {
		return nil, errors.New("guard: workspace manager is required")
	}
	g := &Guard{
		mgr:      mgr,
		reviewer: reviewer,
		now:      time.Now,
		mu:       lockForWorkspace(mgr.DataDir()),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(g)
		}
	}
	return g, nil
}

type targetKind int

const (
	targetKindSource targetKind = iota + 1
	targetKindAgentMD
	targetKindProjectJSON
	targetKindPeopleJSON
	targetKindBoardJSON
	targetKindDeliverable
)

type resolvedTarget struct {
	kind           targetKind
	projectID      string
	relPath        string
	projectRelPath string
	absPath        string
	subParts       []string
}

// CheckTargetAllowed performs a side-effect-free preflight check on whether an agent may write or edit relPath.
func (g *Guard) CheckTargetAllowed(relPath string, isEdit bool) error {
	g.mu.RLock()
	defer g.mu.RUnlock()

	_, _, err := g.prepareTarget(relPath, isEdit)
	return err
}

// Write validates candidate full-file content against all applicable guardrails and atomically commits it.
func (g *Guard) Write(ctx context.Context, req WriteRequest) (MutationResult, error) {
	if err := ctx.Err(); err != nil {
		return MutationResult{}, err
	}

	if isDeliverablePathCandidate(req.RelPath) {
		return g.executeDeliverableWrite(ctx, req)
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return MutationResult{}, err
	}

	target, exists, err := g.prepareTarget(req.RelPath, false)
	if err != nil {
		return MutationResult{}, err
	}
	if req.CreateOnly && exists {
		return MutationResult{}, fmt.Errorf("%w: %s already exists", workspace.ErrAlreadyExists, target.relPath)
	}
	if err := g.checkExpectedVersionLocked(target, exists, req.ExpectedVersion); err != nil {
		return MutationResult{}, err
	}
	return g.commitNonDeliverable(target, req.Content, !exists, 0)
}

// Edit applies exact text replacement in memory and runs the same validation and commit pipeline as Write.
func (g *Guard) Edit(ctx context.Context, req EditRequest) (MutationResult, error) {
	if err := ctx.Err(); err != nil {
		return MutationResult{}, err
	}

	if isDeliverablePathCandidate(req.RelPath) {
		return g.executeDeliverableEdit(ctx, req)
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return MutationResult{}, err
	}

	target, exists, err := g.prepareTarget(req.RelPath, true)
	if err != nil {
		return MutationResult{}, err
	}
	if err := g.checkExpectedVersionLocked(target, exists, req.ExpectedVersion); err != nil {
		return MutationResult{}, err
	}
	candidate, replacements, _, err := g.prepareEditCandidate(target, exists, req)
	if err != nil {
		return MutationResult{}, err
	}
	return g.commitNonDeliverable(target, candidate, false, replacements)
}

func (g *Guard) checkExpectedVersionLocked(target resolvedTarget, exists bool, expectedVersion string) error {
	if expectedVersion == "" {
		return nil
	}
	if !exists {
		return &VersionConflictError{
			RelPath:         target.relPath,
			ExpectedVersion: expectedVersion,
			Missing:         true,
		}
	}
	currentText, err := g.readManagedText(target)
	if err != nil {
		return err
	}
	currentVersion := workspace.ContentVersion(currentText)
	if currentVersion != expectedVersion {
		return &VersionConflictError{
			RelPath:         target.relPath,
			ExpectedVersion: expectedVersion,
			CurrentVersion:  currentVersion,
		}
	}
	return nil
}

func (g *Guard) prepareEditCandidate(
	target resolvedTarget,
	exists bool,
	req EditRequest,
) (candidate string, replacements int, existing string, err error) {
	if req.OldText == "" {
		return "", 0, "", fmt.Errorf("%w: edit old_text must not be empty", ErrValidationFailed)
	}
	if req.OldText == req.NewText {
		return "", 0, "", fmt.Errorf("%w: edit old_text and new_text must differ", ErrValidationFailed)
	}
	if !exists {
		return "", 0, "", fmt.Errorf("%w: %s", workspace.ErrNotFound, target.relPath)
	}

	existing, err = g.readManagedText(target)
	if err != nil {
		return "", 0, "", err
	}

	if req.ReplaceAll {
		matches := strings.Count(existing, req.OldText)
		if matches == 0 {
			return "", 0, "", fmt.Errorf(
				"%w: edit target text not found in %s; re-read the file and provide an exact snippet",
				ErrValidationFailed, target.relPath,
			)
		}
		return strings.ReplaceAll(existing, req.OldText, req.NewText), matches, existing, nil
	}

	overlapMatches := countOverlappingMatches(existing, req.OldText)
	if overlapMatches == 0 {
		return "", 0, "", fmt.Errorf(
			"%w: edit target text not found in %s; re-read the file and provide an exact snippet",
			ErrValidationFailed, target.relPath,
		)
	}
	if overlapMatches > 1 {
		return "", 0, "", fmt.Errorf(
			"%w: edit target text has ambiguous match (%d occurrences) in %s; include more surrounding context or set replace_all=true",
			ErrValidationFailed, overlapMatches, target.relPath,
		)
	}
	return strings.Replace(existing, req.OldText, req.NewText, 1), 1, existing, nil
}

type deliverableSnapshot struct {
	target          resolvedTarget
	existedBefore   bool
	existingText    string
	candidate       string
	replacements    int
	recipientID     string
	expectedVersion string
	input           FirewallReviewInput
	manualMissing   bool
}

func (g *Guard) executeDeliverableWrite(ctx context.Context, req WriteRequest) (MutationResult, error) {
	snap, err := g.captureDeliverableWriteSnapshot(req)
	if err != nil {
		return MutationResult{}, err
	}
	return g.runDeliverableCommit(ctx, req.RelPath, false, req.CreateOnly, snap)
}

func (g *Guard) executeDeliverableEdit(ctx context.Context, req EditRequest) (MutationResult, error) {
	snap, err := g.captureDeliverableEditSnapshot(req)
	if err != nil {
		return MutationResult{}, err
	}
	return g.runDeliverableCommit(ctx, req.RelPath, true, false, snap)
}

func (g *Guard) captureDeliverableWriteSnapshot(req WriteRequest) (deliverableSnapshot, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	target, exists, err := g.prepareTarget(req.RelPath, false)
	if err != nil {
		return deliverableSnapshot{}, err
	}
	if req.CreateOnly && exists {
		return deliverableSnapshot{}, fmt.Errorf("%w: %s already exists", workspace.ErrAlreadyExists, target.relPath)
	}
	if err := g.checkExpectedVersionLocked(target, exists, req.ExpectedVersion); err != nil {
		return deliverableSnapshot{}, err
	}

	var existingText string
	if exists {
		existingText, err = g.readManagedText(target)
		if err != nil {
			return deliverableSnapshot{}, err
		}
	}

	snap, err := g.buildDeliverableSnapshot(target, exists, existingText, req.Content, 0)
	if err != nil {
		return deliverableSnapshot{}, err
	}
	snap.expectedVersion = req.ExpectedVersion
	return snap, nil
}

func (g *Guard) captureDeliverableEditSnapshot(req EditRequest) (deliverableSnapshot, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	target, exists, err := g.prepareTarget(req.RelPath, true)
	if err != nil {
		return deliverableSnapshot{}, err
	}
	if err := g.checkExpectedVersionLocked(target, exists, req.ExpectedVersion); err != nil {
		return deliverableSnapshot{}, err
	}
	candidate, replacements, existingText, err := g.prepareEditCandidate(target, exists, req)
	if err != nil {
		return deliverableSnapshot{}, err
	}

	snap, err := g.buildDeliverableSnapshot(target, true, existingText, candidate, replacements)
	if err != nil {
		return deliverableSnapshot{}, err
	}
	snap.expectedVersion = req.ExpectedVersion
	return snap, nil
}

func (g *Guard) buildDeliverableSnapshot(
	target resolvedTarget,
	existedBefore bool,
	existingText string,
	candidate string,
	replacements int,
) (deliverableSnapshot, error) {
	if err := validatePureMarkdown(candidate); err != nil {
		return deliverableSnapshot{}, err
	}

	people, err := g.readPeopleOrEmpty(target.projectID)
	if err != nil {
		return deliverableSnapshot{}, err
	}
	recipientID, err := workspace.ValidateDeliverableRelPath(target.projectRelPath, people)
	if err != nil {
		return deliverableSnapshot{}, fmt.Errorf("%w: %w", ErrValidationFailed, err)
	}

	if g.reviewer == nil {
		return deliverableSnapshot{}, fmt.Errorf("%w: outbound reviewer is nil", ErrReviewerUnavailable)
	}

	input, manualMissing, err := g.buildOutboundInput(target.projectID, target.projectRelPath, recipientID, people, candidate)
	if err != nil {
		return deliverableSnapshot{}, err
	}

	return deliverableSnapshot{
		target:        target,
		existedBefore: existedBefore,
		existingText:  existingText,
		candidate:     candidate,
		replacements:  replacements,
		recipientID:   recipientID,
		input:         input,
		manualMissing: manualMissing,
	}, nil
}

// runDeliverableCommit runs the external reviewer outside the workspace lock and re-verifies all
// workspace inputs under the write lock before committing, preventing stale audits or dangling refs.
func (g *Guard) runDeliverableCommit(
	ctx context.Context,
	rawRelPath string,
	isEdit bool,
	createOnly bool,
	snap deliverableSnapshot,
) (MutationResult, error) {
	verdict, err := g.reviewer.ReviewDeliverable(ctx, snap.input)
	if err != nil {
		return MutationResult{}, fmt.Errorf("%w: %w", ErrReviewerUnavailable, err)
	}
	if rejectErr := evaluateOutboundVerdict(snap.target.projectRelPath, snap.input, verdict); rejectErr != nil {
		return MutationResult{}, rejectErr
	}

	if err := ctx.Err(); err != nil {
		return MutationResult{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return MutationResult{}, err
	}

	target, existsNow, err := g.prepareTarget(rawRelPath, isEdit)
	if err != nil {
		return MutationResult{}, err
	}
	if createOnly && existsNow {
		return MutationResult{}, fmt.Errorf("%w: %s already exists", workspace.ErrAlreadyExists, target.relPath)
	}
	if isEdit && !existsNow {
		return MutationResult{}, fmt.Errorf("%w: %s", workspace.ErrNotFound, target.relPath)
	}
	if err := g.checkExpectedVersionLocked(target, existsNow, snap.expectedVersion); err != nil {
		return MutationResult{}, err
	}
	if existsNow != snap.existedBefore {
		return MutationResult{}, fmt.Errorf(
			"%w: %s changed on disk during outbound review; re-read the workspace and retry",
			ErrValidationFailed, target.relPath,
		)
	}
	if existsNow {
		currentText, rerr := g.readManagedText(target)
		if rerr != nil {
			return MutationResult{}, rerr
		}
		if currentText != snap.existingText {
			return MutationResult{}, fmt.Errorf(
				"%w: %s was modified on disk during outbound review; re-read the file and retry",
				ErrValidationFailed, target.relPath,
			)
		}
	}

	people, err := g.readPeopleOrEmpty(target.projectID)
	if err != nil {
		return MutationResult{}, err
	}
	recipientID, err := workspace.ValidateDeliverableRelPath(target.projectRelPath, people)
	if err != nil {
		return MutationResult{}, fmt.Errorf("%w: %w", ErrValidationFailed, err)
	}
	latestInput, latestManualMissing, err := g.buildOutboundInput(target.projectID, target.projectRelPath, recipientID, people, snap.candidate)
	if err != nil {
		return MutationResult{}, err
	}
	if recipientID != snap.recipientID || latestManualMissing != snap.manualMissing || !outboundInputsEqual(snap.input, latestInput) {
		return MutationResult{}, fmt.Errorf(
			"%w: workspace rules, recipient profile, or manual changed during outbound review for %s; retry with updated context",
			ErrValidationFailed, target.relPath,
		)
	}

	audits, err := g.mgr.ReadAudits(target.projectID)
	if err != nil {
		if !errors.Is(err, workspace.ErrNotFound) {
			return MutationResult{}, err
		}
		audits = workspace.AuditsFile{Records: map[string]workspace.FirewallAuditRecord{}}
	}
	if audits.Records == nil {
		audits.Records = map[string]workspace.FirewallAuditRecord{}
	}

	checks := make([]workspace.FirewallRuleCheck, len(verdict.Checks))
	copy(checks, verdict.Checks)
	if latestManualMissing && !hasCheckRuleID(checks, noticeNoCompanyManual) {
		checks = append(checks, workspace.FirewallRuleCheck{
			RuleID:      noticeNoCompanyManual,
			RuleSummary: noticeNoManualSummary,
			Passed:      true,
			Note:        noticeNoManualNoteText,
		})
	}
	record := workspace.FirewallAuditRecord{
		CheckedAt:      g.now().UTC().Format(time.RFC3339),
		RecipientID:    recipientID,
		InputDigest:    ComputeFirewallInputDigest(latestInput, latestManualMissing),
		ContentVersion: workspace.ContentVersion(snap.candidate),
		Passed:         true,
		Checks:         checks,
	}
	audits.Records[target.projectRelPath] = record

	if err := g.mgr.WriteProjectMarkdown(target.projectID, target.projectRelPath, snap.candidate); err != nil {
		return MutationResult{}, err
	}

	if saveErr := g.mgr.SaveAudits(target.projectID, audits); saveErr != nil {
		rollbackErr := g.rollbackDeliverableBody(target, snap.existedBefore, snap.existingText)
		if rollbackErr != nil {
			return MutationResult{}, errors.Join(
				saveErr,
				fmt.Errorf("guard: rollback %s failed: %w", target.relPath, rollbackErr),
			)
		}
		return MutationResult{}, saveErr
	}

	recordCopy := record
	recordCopy.Checks = slices.Clone(record.Checks)
	return MutationResult{
		RelPath:      target.relPath,
		Version:      workspace.ContentVersion(snap.candidate),
		Created:      !snap.existedBefore,
		BytesWritten: len(snap.candidate),
		TotalLines:   countTextLines(snap.candidate),
		Replacements: snap.replacements,
		AuditRecord:  &recordCopy,
	}, nil
}

func (g *Guard) rollbackDeliverableBody(target resolvedTarget, existedBefore bool, existingText string) error {
	if !existedBefore {
		err := g.mgr.DeleteProjectMarkdown(target.projectID, target.projectRelPath)
		if errors.Is(err, workspace.ErrNotFound) {
			return nil
		}
		return err
	}
	return g.mgr.WriteProjectMarkdown(target.projectID, target.projectRelPath, existingText)
}

func isDeliverablePathCandidate(relPath string) bool {
	parts, err := splitManagedParts(relPath)
	if err != nil {
		return false
	}
	return len(parts) == 5 &&
		parts[0] == guardProjectsDir &&
		isSafeProjectID(parts[1]) &&
		parts[2] == guardDeliverablesDir &&
		isSafeBucketSegment(parts[3]) &&
		isValidMarkdownName(parts[4])
}

func (g *Guard) prepareTarget(relPath string, isEdit bool) (resolvedTarget, bool, error) {
	parts, err := splitManagedParts(relPath)
	if err != nil {
		return resolvedTarget{}, false, err
	}

	canonicalRel := path.Join(parts...)
	absPath, err := g.mgr.ResolvePath(canonicalRel)
	if err != nil {
		return resolvedTarget{}, false, fmt.Errorf("%w: %w", ErrReadOnlyTarget, err)
	}

	target, err := classifyTarget(parts, canonicalRel, absPath)
	if err != nil {
		return resolvedTarget{}, false, err
	}

	projectDir, err := g.ensureProjectDirExists(target.projectID)
	if err != nil {
		return resolvedTarget{}, false, err
	}
	if !isWithinBaseDir(projectDir, target.absPath) {
		return resolvedTarget{}, false, fmt.Errorf("%w: %w: target escapes project %q", ErrReadOnlyTarget, workspace.ErrPathEscape, target.projectID)
	}

	exists, aliasConflict, err := inspectExactCasePath(projectDir, target.subParts, target.relPath)
	if err != nil {
		return resolvedTarget{}, false, err
	}
	if aliasConflict != "" {
		if target.kind == targetKindSource {
			return resolvedTarget{}, false, fmt.Errorf(
				"%w: %s collides with existing %q differing only by case; append a distinct sources/<name>.md filename instead",
				ErrSourceImmutable, target.relPath, aliasConflict,
			)
		}
		return resolvedTarget{}, false, fmt.Errorf(
			"%w: %s conflicts with existing path component %q differing only by case; use exact casing",
			ErrValidationFailed, target.relPath, aliasConflict,
		)
	}

	if target.kind == targetKindSource && (isEdit || exists) {
		return resolvedTarget{}, false, fmt.Errorf(
			"%w: %s cannot be modified or overwritten; append a new sources/<name>.md file instead",
			ErrSourceImmutable, target.relPath,
		)
	}

	return target, exists, nil
}

func splitManagedParts(relPath string) ([]string, error) {
	if relPath == "" || strings.TrimSpace(relPath) != relPath || strings.ContainsAny(relPath, "\\\x00") {
		return nil, fmt.Errorf("%w: invalid path %q", ErrReadOnlyTarget, relPath)
	}
	if strings.HasPrefix(relPath, "/") || strings.HasSuffix(relPath, "/") {
		return nil, fmt.Errorf("%w: %w: %q", ErrReadOnlyTarget, workspace.ErrPathEscape, relPath)
	}

	rawParts := strings.Split(relPath, "/")
	parts := make([]string, 0, len(rawParts))
	for _, seg := range rawParts {
		if seg == ".." {
			return nil, fmt.Errorf("%w: %w: traversal segment in %q", ErrReadOnlyTarget, workspace.ErrPathEscape, relPath)
		}
		if seg == "" || seg == "." {
			continue
		}
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("%w: empty path %q", ErrReadOnlyTarget, relPath)
	}
	return parts, nil
}

func classifyTarget(parts []string, canonicalRel, absPath string) (resolvedTarget, error) {
	if parts[0] == guardCompanyDir {
		return resolvedTarget{}, fmt.Errorf("%w: %s is company-level reference material and read-only for agent", ErrReadOnlyTarget, canonicalRel)
	}
	if parts[0] != guardProjectsDir || len(parts) < 3 {
		return resolvedTarget{}, fmt.Errorf("%w: %s is outside managed project paths", ErrReadOnlyTarget, canonicalRel)
	}

	projectID := parts[1]
	if !isSafeProjectID(projectID) {
		return resolvedTarget{}, fmt.Errorf("%w: invalid project id %q", ErrReadOnlyTarget, projectID)
	}

	sub := parts[2:]
	projectRel := path.Join(sub...)
	base := resolvedTarget{
		projectID:      projectID,
		relPath:        canonicalRel,
		projectRelPath: projectRel,
		absPath:        absPath,
		subParts:       slices.Clone(sub),
	}

	switch len(sub) {
	case 1:
		switch sub[0] {
		case guardAgentMDFile:
			base.kind = targetKindAgentMD
			return base, nil
		case guardProjectJSON:
			base.kind = targetKindProjectJSON
			return base, nil
		case guardPeopleJSON:
			base.kind = targetKindPeopleJSON
			return base, nil
		case guardBoardJSON:
			base.kind = targetKindBoardJSON
			return base, nil
		case guardAuditsJSON, guardLastDiffJSON:
			return resolvedTarget{}, fmt.Errorf("%w: %s is system-managed metadata", ErrReadOnlyTarget, canonicalRel)
		default:
			return resolvedTarget{}, fmt.Errorf("%w: %s is not a managed project file", ErrReadOnlyTarget, canonicalRel)
		}
	case 2:
		if sub[0] == guardSourcesDir && isValidMarkdownName(sub[1]) {
			base.kind = targetKindSource
			return base, nil
		}
		return resolvedTarget{}, fmt.Errorf("%w: %s is not a managed project file", ErrReadOnlyTarget, canonicalRel)
	case 3:
		if sub[0] == guardDeliverablesDir && isSafeBucketSegment(sub[1]) && isValidMarkdownName(sub[2]) {
			base.kind = targetKindDeliverable
			return base, nil
		}
		return resolvedTarget{}, fmt.Errorf("%w: %s is not a managed project file", ErrReadOnlyTarget, canonicalRel)
	default:
		return resolvedTarget{}, fmt.Errorf("%w: %s is not a managed project file", ErrReadOnlyTarget, canonicalRel)
	}
}

func (g *Guard) ensureProjectDirExists(projectID string) (string, error) {
	projectsRoot, err := g.mgr.ResolvePath(guardProjectsDir)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrReadOnlyTarget, err)
	}
	entries, err := os.ReadDir(projectsRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %w: project %q does not exist", ErrReadOnlyTarget, workspace.ErrNotFound, projectID)
		}
		return "", fmt.Errorf("guard: read projects dir: %w", err)
	}
	exactFound := false
	for _, entry := range entries {
		if entry.Name() == projectID {
			exactFound = true
			break
		}
	}
	if !exactFound {
		return "", fmt.Errorf("%w: %w: project %q does not exist", ErrReadOnlyTarget, workspace.ErrNotFound, projectID)
	}

	projectDir, err := g.mgr.ResolvePath(path.Join(guardProjectsDir, projectID))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrReadOnlyTarget, err)
	}
	info, err := os.Stat(projectDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %w: project %q does not exist", ErrReadOnlyTarget, workspace.ErrNotFound, projectID)
		}
		return "", fmt.Errorf("guard: stat project %q: %w", projectID, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w: %w: project %q is not a directory", ErrReadOnlyTarget, workspace.ErrNotFound, projectID)
	}
	return projectDir, nil
}

// inspectExactCasePath verifies directory entries segment-by-segment so case-insensitive filesystems
// cannot alias distinct paths or person buckets onto the same physical file.
func inspectExactCasePath(baseDir string, subParts []string, relPath string) (exists bool, aliasConflict string, err error) {
	cur := baseDir
	for i, seg := range subParts {
		entries, rerr := os.ReadDir(cur)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				return false, "", nil
			}
			return false, "", fmt.Errorf("guard: read dir for %s: %w", relPath, rerr)
		}

		exactMatch := false
		caseAlias := ""
		for _, entry := range entries {
			name := entry.Name()
			if name == seg {
				exactMatch = true
				break
			}
			if caseAlias == "" && strings.EqualFold(name, seg) {
				caseAlias = name
			}
		}
		if !exactMatch {
			if caseAlias != "" {
				return false, caseAlias, nil
			}
			return false, "", nil
		}

		next := filepath.Join(cur, seg)
		info, serr := os.Stat(next)
		if serr != nil {
			if errors.Is(serr, os.ErrNotExist) {
				return false, "", nil
			}
			return false, "", fmt.Errorf("guard: stat %s: %w", relPath, serr)
		}
		isLast := i == len(subParts)-1
		if isLast {
			if info.IsDir() {
				return false, "", fmt.Errorf("%w: %s is a directory", ErrReadOnlyTarget, relPath)
			}
			return true, "", nil
		}
		if !info.IsDir() {
			return false, "", fmt.Errorf("%w: parent component of %s is not a directory", ErrReadOnlyTarget, relPath)
		}
		cur = next
	}
	return false, "", nil
}

func isWithinBaseDir(baseDir, candidate string) bool {
	rel, err := filepath.Rel(baseDir, candidate)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (g *Guard) readManagedText(target resolvedTarget) (string, error) {
	switch target.kind {
	case targetKindAgentMD, targetKindSource, targetKindDeliverable:
		return g.mgr.ReadProjectMarkdown(target.projectID, target.projectRelPath)
	case targetKindProjectJSON, targetKindPeopleJSON, targetKindBoardJSON:
		//nolint:gosec // absPath is canonicalized and verified within workspace root via workspace.Manager.ResolvePath.
		data, err := os.ReadFile(target.absPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("%w: %s", workspace.ErrNotFound, target.relPath)
			}
			return "", fmt.Errorf("guard: read %s: %w", target.relPath, err)
		}
		return string(data), nil
	default:
		return "", fmt.Errorf("%w: unsupported target %s", ErrReadOnlyTarget, target.relPath)
	}
}

func (g *Guard) commitNonDeliverable(
	target resolvedTarget,
	candidate string,
	created bool,
	replacements int,
) (MutationResult, error) {
	switch target.kind {
	case targetKindSource, targetKindAgentMD:
		if err := validatePureMarkdown(candidate); err != nil {
			return MutationResult{}, err
		}
		if err := g.mgr.WriteProjectMarkdown(target.projectID, target.projectRelPath, candidate); err != nil {
			return MutationResult{}, err
		}
		return MutationResult{
			RelPath:      target.relPath,
			Version:      workspace.ContentVersion(candidate),
			Created:      created,
			BytesWritten: len(candidate),
			TotalLines:   countTextLines(candidate),
			Replacements: replacements,
		}, nil

	case targetKindProjectJSON:
		return g.commitProjectJSON(target, candidate, created, replacements)

	case targetKindPeopleJSON:
		return g.commitPeopleJSON(target, candidate, created, replacements)

	case targetKindBoardJSON:
		return g.commitBoardJSON(target, candidate, created, replacements)

	default:
		return MutationResult{}, fmt.Errorf("%w: %s", ErrReadOnlyTarget, target.relPath)
	}
}

func (g *Guard) commitProjectJSON(
	target resolvedTarget,
	candidate string,
	created bool,
	replacements int,
) (MutationResult, error) {
	if err := validateRequiredJSONArrays(candidate, guardProjectJSON, "workstreams", "card_updates", "conflicts", "guardrails"); err != nil {
		return MutationResult{}, err
	}
	var proj workspace.Project
	if err := decodeStrictGuardJSON(candidate, guardProjectJSON, &proj); err != nil {
		return MutationResult{}, err
	}
	if proj.ID != target.projectID {
		return MutationResult{}, fmt.Errorf(
			"%w: project.id %q must match project directory %q",
			ErrValidationFailed, proj.ID, target.projectID,
		)
	}

	people, err := g.readPeopleOrEmpty(target.projectID)
	if err != nil {
		return MutationResult{}, err
	}
	sources, err := g.loadProjectSources(target.projectID)
	if err != nil {
		return MutationResult{}, err
	}
	if err := workspace.ValidateProject(proj, people, sources); err != nil {
		return MutationResult{}, fmt.Errorf("%w: %w", ErrValidationFailed, err)
	}

	var existingUpdates []workspace.CardUpdate
	existing, err := g.mgr.ReadProject(target.projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return MutationResult{}, err
	}
	if err == nil {
		existingUpdates = existing.CardUpdates
	}
	if err := checkCardUpdateDecisions(existingUpdates, proj.CardUpdates); err != nil {
		return MutationResult{}, err
	}

	normalized := normalizeProjectForJSONStats(proj)
	bytesWritten, totalLines, version, err := serializedJSONStats(normalized)
	if err != nil {
		return MutationResult{}, err
	}
	if err := g.mgr.SaveProject(target.projectID, normalized); err != nil {
		return MutationResult{}, err
	}
	return MutationResult{
		RelPath:      target.relPath,
		Version:      version,
		Created:      created,
		BytesWritten: bytesWritten,
		TotalLines:   totalLines,
		Replacements: replacements,
	}, nil
}

func (g *Guard) commitPeopleJSON(
	target resolvedTarget,
	candidate string,
	created bool,
	replacements int,
) (MutationResult, error) {
	if err := validateRequiredJSONArrays(candidate, guardPeopleJSON, "people"); err != nil {
		return MutationResult{}, err
	}
	if err := validatePeopleItemsRequiredArrays(candidate); err != nil {
		return MutationResult{}, err
	}
	var people workspace.PeopleFile
	if err := decodeStrictGuardJSON(candidate, guardPeopleJSON, &people); err != nil {
		return MutationResult{}, err
	}

	sources, err := g.loadProjectSources(target.projectID)
	if err != nil {
		return MutationResult{}, err
	}
	if err := workspace.ValidatePeople(people, sources); err != nil {
		return MutationResult{}, fmt.Errorf("%w: %w", ErrValidationFailed, err)
	}
	if err := checkCaseFoldPersonIDs(people); err != nil {
		return MutationResult{}, err
	}
	if err := g.checkPeopleReferences(target.projectID, people); err != nil {
		return MutationResult{}, err
	}

	normalized := normalizePeopleForJSONStats(people)
	bytesWritten, totalLines, version, err := serializedJSONStats(normalized)
	if err != nil {
		return MutationResult{}, err
	}
	if err := g.mgr.SavePeople(target.projectID, normalized); err != nil {
		return MutationResult{}, err
	}
	return MutationResult{
		RelPath:      target.relPath,
		Version:      version,
		Created:      created,
		BytesWritten: bytesWritten,
		TotalLines:   totalLines,
		Replacements: replacements,
	}, nil
}

func (g *Guard) commitBoardJSON(
	target resolvedTarget,
	candidate string,
	created bool,
	replacements int,
) (MutationResult, error) {
	if err := validateRequiredJSONArrays(candidate, guardBoardJSON, "items"); err != nil {
		return MutationResult{}, err
	}
	var board workspace.BoardFile
	if err := decodeStrictGuardJSON(candidate, guardBoardJSON, &board); err != nil {
		return MutationResult{}, err
	}

	people, err := g.readPeopleOrEmpty(target.projectID)
	if err != nil {
		return MutationResult{}, err
	}
	sources, err := g.loadProjectSources(target.projectID)
	if err != nil {
		return MutationResult{}, err
	}
	if err := workspace.ValidateBoardForProject(target.projectID, board, people, sources); err != nil {
		return MutationResult{}, fmt.Errorf("%w: %w", ErrValidationFailed, err)
	}
	if err := g.checkBoardDeliverablesExist(target.projectID, board.Items); err != nil {
		return MutationResult{}, err
	}

	var existingItems []workspace.BoardItem
	existing, err := g.mgr.ReadBoard(target.projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return MutationResult{}, err
	}
	if err == nil {
		existingItems = existing.Items
	}
	if len(existingItems) > 0 && len(board.Items) == 0 {
		return MutationResult{}, fmt.Errorf(
			"%w: refusing to clear all %d existing board items via file write; move finished items to column \"resolved\" instead",
			ErrValidationFailed, len(existingItems),
		)
	}
	if err := checkBoardDecisions(existingItems, board.Items); err != nil {
		return MutationResult{}, err
	}

	normalized := normalizeBoardForJSONStats(board)
	bytesWritten, totalLines, version, err := serializedJSONStats(normalized)
	if err != nil {
		return MutationResult{}, err
	}
	if err := g.mgr.SaveBoard(target.projectID, normalized); err != nil {
		return MutationResult{}, err
	}
	return MutationResult{
		RelPath:      target.relPath,
		Version:      version,
		Created:      created,
		BytesWritten: bytesWritten,
		TotalLines:   totalLines,
		Replacements: replacements,
	}, nil
}

func (g *Guard) buildOutboundInput(
	projectID, projectRelPath, recipientID string,
	people workspace.PeopleFile,
	candidate string,
) (FirewallReviewInput, bool, error) {
	manualMissing := false
	companyManual, err := g.mgr.ReadCompanyManual()
	if err != nil {
		if !errors.Is(err, workspace.ErrNotFound) {
			return FirewallReviewInput{}, false, err
		}
		manualMissing = true
	}

	proj, err := g.mgr.ReadProject(projectID)
	if err != nil {
		return FirewallReviewInput{}, false, err
	}

	agentMD, err := g.mgr.ReadAgentMD(projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return FirewallReviewInput{}, false, err
	}

	in := FirewallReviewInput{
		CompanyManual:     companyManual,
		ProjectID:         proj.ID,
		ProjectName:       proj.Name,
		ClientOrg:         proj.ClientOrg,
		PartnerOrg:        proj.PartnerOrg,
		ProjectSummary:    proj.Summary,
		AgentMD:           agentMD,
		ProjectGuardrails: cloneRuleItems(proj.Guardrails),
		DeliverablePath:   projectRelPath,
		CandidateMarkdown: candidate,
	}

	if recipientID != "" {
		person, ok := findPersonByID(people, recipientID)
		if !ok {
			return FirewallReviewInput{}, false, fmt.Errorf("%w: %w %q", ErrValidationFailed, workspace.ErrUnknownPerson, recipientID)
		}
		cloned := clonePerson(person)
		in.Recipient = &cloned
		in.RoleTips = workspace.DefaultRoleTips(cloned.Role)
	}

	return in, manualMissing, nil
}

func evaluateOutboundVerdict(deliverablePath string, in FirewallReviewInput, verdict FirewallVerdict) error {
	redlineIDs := collectRedlineIDs(in)

	var failedRedlineChecks []workspace.FirewallRuleCheck
	for _, chk := range verdict.Checks {
		if !chk.Passed {
			if _, isRedline := redlineIDs[chk.RuleID]; isRedline {
				failedRedlineChecks = append(failedRedlineChecks, chk)
			}
		}
	}

	hasRedlineViolation := false
	for _, v := range verdict.Violations {
		if v.Level == workspace.RuleLevelRedline {
			hasRedlineViolation = true
			break
		}
	}

	if verdict.Passed && !hasRedlineViolation && len(failedRedlineChecks) == 0 {
		return nil
	}

	return formatOutboundRejection(deliverablePath, verdict, failedRedlineChecks)
}

func formatOutboundRejection(
	deliverablePath string,
	verdict FirewallVerdict,
	failedRedlineChecks []workspace.FirewallRuleCheck,
) error {
	var b strings.Builder
	fmt.Fprintf(&b, "deliverable %s blocked; fix the following issues before retrying:", deliverablePath)

	reportedRules := make(map[string]struct{}, len(verdict.Violations))
	for _, v := range verdict.Violations {
		reportedRules[v.RuleID] = struct{}{}
		level := string(v.Level)
		if level == "" {
			level = "violation"
		}
		fmt.Fprintf(&b, "\n- [%s] %s: %s", level, v.RuleID, strings.TrimSpace(v.Reason))
		if excerpt := strings.TrimSpace(v.Excerpt); excerpt != "" {
			fmt.Fprintf(&b, " | excerpt: %q", excerpt)
		}
		if suggestion := strings.TrimSpace(v.Suggestion); suggestion != "" {
			fmt.Fprintf(&b, " | suggestion: %s", suggestion)
		}
	}

	for _, chk := range failedRedlineChecks {
		if _, seen := reportedRules[chk.RuleID]; seen {
			continue
		}
		fmt.Fprintf(&b, "\n- [redline] %s: %s", chk.RuleID, strings.TrimSpace(chk.RuleSummary))
		if note := strings.TrimSpace(chk.Note); note != "" {
			fmt.Fprintf(&b, " | detail: %s", note)
		}
	}

	if len(verdict.Violations) == 0 && len(failedRedlineChecks) == 0 {
		b.WriteString("\n- reviewer returned passed=false without itemized violations")
	}

	return fmt.Errorf("%w: %s", ErrFirewallRejected, b.String())
}

func checkCardUpdateDecisions(existing, candidate []workspace.CardUpdate) error {
	oldByID := make(map[string]workspace.CardUpdate, len(existing))
	for _, cu := range existing {
		oldByID[cu.ID] = cu
	}
	nextByID := make(map[string]workspace.CardUpdate, len(candidate))
	for _, cu := range candidate {
		nextByID[cu.ID] = cu
	}

	for _, old := range existing {
		if old.Status != workspace.CardUpdateStatusConfirmed && old.Status != workspace.CardUpdateStatusDismissed {
			continue
		}
		next, ok := nextByID[old.ID]
		if !ok {
			return fmt.Errorf(
				"%w: card_update %q was already %q by user and cannot be deleted; 保留已裁定记录不动，若新材料带来二次变化，请新增独立 id 的 CardUpdate 或在回复中显式告知用户",
				ErrDecisionRegression, old.ID, old.Status,
			)
		}
		if next.Status != old.Status ||
			next.Field != old.Field ||
			next.OldValue != old.OldValue ||
			next.NewValue != old.NewValue ||
			next.Reason != old.Reason ||
			!slices.Equal(next.Evidence, old.Evidence) {
			return fmt.Errorf(
				"%w: card_update %q was already %q by user and cannot be altered (including reason and evidence); 保留已裁定记录不动，若新材料带来二次变化，请新增独立 id 的 CardUpdate 或在回复中显式告知用户",
				ErrDecisionRegression, old.ID, old.Status,
			)
		}
	}

	for _, next := range candidate {
		if next.Status != workspace.CardUpdateStatusConfirmed && next.Status != workspace.CardUpdateStatusDismissed {
			continue
		}
		old, existed := oldByID[next.ID]
		if !existed || old.Status != next.Status {
			return fmt.Errorf(
				"%w: card_update %q cannot be set to %q by agent; 仅用户可在工作台手动采纳或忽略，AI 新增或更新的 CardUpdate 必须保持 status=\"pending\"",
				ErrDecisionRegression, next.ID, next.Status,
			)
		}
	}

	return nil
}

func checkBoardDecisions(existing, candidate []workspace.BoardItem) error {
	oldByID := make(map[string]workspace.BoardItem, len(existing))
	for _, item := range existing {
		oldByID[item.ID] = item
	}
	nextByID := make(map[string]workspace.BoardItem, len(candidate))
	for _, item := range candidate {
		nextByID[item.ID] = item
	}

	for _, old := range existing {
		if old.ResolvedByUser {
			next, ok := nextByID[old.ID]
			if !ok {
				return fmt.Errorf(
					"%w: board item %q was resolved_by_user=true and cannot be deleted; 保留已人工解决记录不动，若新材料导致事项重新出现，请新增独立 id 的 BoardItem 或在回复中显式告知用户",
					ErrDecisionRegression, old.ID,
				)
			}
			if next.Column != workspace.BoardColumnResolved || !next.ResolvedByUser {
				return fmt.Errorf(
					"%w: board item %q was resolved_by_user=true and must stay in column \"resolved\" with resolved_by_user=true; 保留已人工解决记录不动，若新材料导致事项重新出现，请新增独立 id 的 BoardItem 或在回复中显式告知用户",
					ErrDecisionRegression, old.ID,
				)
			}
			if !boardItemEqual(old, next) {
				return fmt.Errorf(
					"%w: board item %q was resolved_by_user=true and none of its fields may be altered; 保留已人工解决记录不动，若新材料导致事项重新出现，请新增独立 id 的 BoardItem 或在回复中显式告知用户",
					ErrDecisionRegression, old.ID,
				)
			}
		}

		if old.CrossProject != nil && old.CrossProject.Transferred {
			next, ok := nextByID[old.ID]
			if !ok {
				return fmt.Errorf(
					"%w: board item %q was already transferred to project %q and cannot be deleted",
					ErrDecisionRegression, old.ID, old.CrossProject.TargetProjectID,
				)
			}
			if next.CrossProject == nil ||
				!next.CrossProject.Transferred ||
				next.CrossProject.TargetProjectID != old.CrossProject.TargetProjectID {
				return fmt.Errorf(
					"%w: board item %q was already transferred to project %q and cross_project.transferred cannot be reverted or altered",
					ErrDecisionRegression, old.ID, old.CrossProject.TargetProjectID,
				)
			}
		}
	}

	for _, next := range candidate {
		if next.CrossProject != nil && next.CrossProject.Transferred {
			old, existed := oldByID[next.ID]
			if !existed || old.CrossProject == nil || !old.CrossProject.Transferred {
				return fmt.Errorf(
					"%w: board item %q cannot set cross_project.transferred=true by agent; 跨项目转移仅限用户在工作台操作，AI 应保持 transferred=false",
					ErrDecisionRegression, next.ID,
				)
			}
		}
		if !next.ResolvedByUser {
			continue
		}
		old, existed := oldByID[next.ID]
		if !existed || !old.ResolvedByUser {
			return fmt.Errorf(
				"%w: board item %q cannot set resolved_by_user=true by agent; 仅用户可在工作台手动标记人工已解决，AI 依据新证据将事项标为已解决时请保持 resolved_by_user=false 并将 column 设为 \"resolved\"",
				ErrDecisionRegression, next.ID,
			)
		}
		if next.Column != workspace.BoardColumnResolved {
			return fmt.Errorf(
				"%w: board item %q has resolved_by_user=true and must be in column \"resolved\"",
				ErrDecisionRegression, next.ID,
			)
		}
	}

	return nil
}

func boardItemEqual(a, b workspace.BoardItem) bool {
	if a.ID != b.ID ||
		a.Title != b.Title ||
		a.Description != b.Description ||
		a.Column != b.Column ||
		a.TargetPersonID != b.TargetPersonID ||
		a.Deadline != b.Deadline ||
		a.DeliverablePath != b.DeliverablePath ||
		a.ResolutionNote != b.ResolutionNote ||
		a.ResolvedByUser != b.ResolvedByUser ||
		!slices.Equal(a.RaisedEvidence, b.RaisedEvidence) ||
		!slices.Equal(a.ResolvedEvidence, b.ResolvedEvidence) {
		return false
	}
	if (a.CrossProject == nil) != (b.CrossProject == nil) {
		return false
	}
	if a.CrossProject != nil {
		return a.CrossProject.TargetProjectID == b.CrossProject.TargetProjectID &&
			a.CrossProject.Reason == b.CrossProject.Reason &&
			a.CrossProject.Transferred == b.CrossProject.Transferred
	}
	return true
}

func (g *Guard) checkBoardDeliverablesExist(projectID string, items []workspace.BoardItem) error {
	projectDir, err := g.ensureProjectDirExists(projectID)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.DeliverablePath == "" {
			continue
		}
		parts := strings.Split(item.DeliverablePath, "/")
		exists, alias, err := inspectExactCasePath(projectDir, parts, path.Join(guardProjectsDir, projectID, item.DeliverablePath))
		if err != nil {
			return err
		}
		if !exists {
			if alias != "" {
				return fmt.Errorf(
					"%w: board item %q deliverable_path %q conflicts with %q differing only by case",
					ErrValidationFailed, item.ID, item.DeliverablePath, alias,
				)
			}
			return fmt.Errorf(
				"%w: board item %q deliverable_path %q does not exist on disk; create the deliverable file before linking it on board.json",
				ErrValidationFailed, item.ID, item.DeliverablePath,
			)
		}
	}
	return nil
}

func checkCaseFoldPersonIDs(pf workspace.PeopleFile) error {
	seenFold := make(map[string]string, len(pf.People))
	for i, p := range pf.People {
		fold := strings.ToLower(p.ID)
		if prev, dup := seenFold[fold]; dup {
			return fmt.Errorf(
				"%w: people[%d].id %q conflicts case-insensitively with existing person id %q",
				ErrValidationFailed, i, p.ID, prev,
			)
		}
		seenFold[fold] = p.ID
	}
	return nil
}

func (g *Guard) checkPeopleReferences(projectID string, candidate workspace.PeopleFile) error {
	nextIDs := make(map[string]struct{}, len(candidate.People))
	for _, p := range candidate.People {
		nextIDs[p.ID] = struct{}{}
	}

	proj, err := g.mgr.ReadProject(projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return err
	}
	if err == nil {
		for _, conflict := range proj.Conflicts {
			for _, side := range conflict.Sides {
				if _, ok := nextIDs[side.PersonID]; !ok {
					return fmt.Errorf(
						"%w: cannot remove person %q still referenced by project.json conflict %q",
						ErrValidationFailed, side.PersonID, conflict.ID,
					)
				}
			}
		}
	}

	board, err := g.mgr.ReadBoard(projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return err
	}
	if err == nil {
		for _, item := range board.Items {
			if item.TargetPersonID != "" {
				if _, ok := nextIDs[item.TargetPersonID]; !ok {
					return fmt.Errorf(
						"%w: cannot remove person %q still referenced by board.json item %q target_person_id",
						ErrValidationFailed, item.TargetPersonID, item.ID,
					)
				}
			}
			if item.DeliverablePath != "" {
				if _, verr := workspace.ValidateDeliverableRelPath(item.DeliverablePath, candidate); verr != nil {
					return fmt.Errorf(
						"%w: cannot remove person still referenced by board.json item %q deliverable_path %q: %w",
						ErrValidationFailed, item.ID, item.DeliverablePath, verr,
					)
				}
			}
		}
	}

	deliverables, err := g.mgr.ListDeliverables(projectID)
	if err != nil {
		return err
	}
	for _, entry := range deliverables {
		if _, verr := workspace.ValidateDeliverableRelPath(entry.RelPath, candidate); verr != nil {
			return fmt.Errorf(
				"%w: cannot remove person still owning deliverable %q: %w",
				ErrValidationFailed, entry.RelPath, verr,
			)
		}
	}

	return nil
}

func (g *Guard) loadProjectSources(projectID string) (map[string]string, error) {
	entries, err := g.mgr.ListSources(projectID)
	if err != nil {
		return nil, err
	}
	sources := make(map[string]string, len(entries))
	for _, entry := range entries {
		text, err := g.mgr.ReadProjectMarkdown(projectID, entry.RelPath)
		if err != nil {
			return nil, err
		}
		sources[entry.RelPath] = text
	}
	return sources, nil
}

func (g *Guard) readPeopleOrEmpty(projectID string) (workspace.PeopleFile, error) {
	people, err := g.mgr.ReadPeople(projectID)
	if err != nil {
		if errors.Is(err, workspace.ErrNotFound) {
			return workspace.PeopleFile{People: []workspace.Person{}}, nil
		}
		return workspace.PeopleFile{}, err
	}
	return people, nil
}

func validatePureMarkdown(content string) error {
	if !utf8.ValidString(content) {
		return fmt.Errorf("%w: content must be valid UTF-8", ErrValidationFailed)
	}
	if strings.IndexByte(content, 0) >= 0 {
		return fmt.Errorf("%w: content must not contain NUL bytes", ErrValidationFailed)
	}
	trimmed := strings.TrimPrefix(content, "\uFEFF")
	trimmedLeft := strings.TrimLeftFunc(trimmed, unicode.IsSpace)
	if trimmedLeft == "" {
		return fmt.Errorf("%w: markdown content must not be empty", ErrValidationFailed)
	}
	firstLine, _, _ := strings.Cut(trimmedLeft, "\n")
	firstLine = strings.TrimRight(firstLine, "\r")
	if strings.TrimSpace(firstLine) == "---" {
		return fmt.Errorf("%w: YAML frontmatter (---) is forbidden in pure Markdown files", ErrValidationFailed)
	}
	return nil
}

func validatePeopleItemsRequiredArrays(content string) error {
	var top struct {
		People []json.RawMessage `json:"people"`
	}
	if err := json.Unmarshal([]byte(content), &top); err != nil {
		return fmt.Errorf("%w: decode %s: %w", ErrValidationFailed, guardPeopleJSON, err)
	}
	for i, rawPerson := range top.People {
		trimmed := bytes.TrimSpace(rawPerson)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			return fmt.Errorf("%w: %s people[%d] must be a JSON object", ErrValidationFailed, guardPeopleJSON, i)
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return fmt.Errorf("%w: decode %s people[%d]: %w", ErrValidationFailed, guardPeopleJSON, i, err)
		}
		for _, key := range []string{"concerns", "boundaries"} {
			val, ok := obj[key]
			if !ok {
				return fmt.Errorf("%w: %s people[%d] missing required array field %q", ErrValidationFailed, guardPeopleJSON, i, key)
			}
			valTrimmed := bytes.TrimSpace(val)
			if len(valTrimmed) == 0 || valTrimmed[0] != '[' {
				return fmt.Errorf("%w: %s people[%d] field %q must be a JSON array (use [] rather than null)", ErrValidationFailed, guardPeopleJSON, i, key)
			}
		}
	}
	return nil
}

func validateRequiredJSONArrays(content, filename string, keys ...string) error {
	trimmed := bytes.TrimSpace([]byte(content))
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return fmt.Errorf("%w: %s must contain a top-level JSON object", ErrValidationFailed, filename)
	}
	if err := validateNoDuplicateJSONKeys(trimmed); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrValidationFailed, filename, err)
	}
	var rawObj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawObj); err != nil {
		return fmt.Errorf("%w: decode %s: %w", ErrValidationFailed, filename, err)
	}
	for _, key := range keys {
		val, ok := rawObj[key]
		if !ok {
			return fmt.Errorf("%w: %s missing required array field %q", ErrValidationFailed, filename, key)
		}
		valTrimmed := bytes.TrimSpace(val)
		if len(valTrimmed) == 0 || valTrimmed[0] != '[' {
			return fmt.Errorf("%w: %s field %q must be a JSON array (use [] rather than null)", ErrValidationFailed, filename, key)
		}
	}
	return nil
}

func decodeStrictGuardJSON(content, filename string, dst any) error {
	if !utf8.ValidString(content) {
		return fmt.Errorf("%w: %s must be valid UTF-8", ErrValidationFailed, filename)
	}
	if strings.IndexByte(content, 0) >= 0 {
		return fmt.Errorf("%w: %s must not contain NUL bytes", ErrValidationFailed, filename)
	}
	trimmed := bytes.TrimSpace([]byte(content))
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return fmt.Errorf("%w: %s must contain a top-level JSON object", ErrValidationFailed, filename)
	}
	if err := validateNoDuplicateJSONKeys(trimmed); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrValidationFailed, filename, err)
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: decode %s: %w", ErrValidationFailed, filename, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("%w: decode %s: unexpected trailing JSON data", ErrValidationFailed, filename)
		}
		return fmt.Errorf("%w: decode %s: %w", ErrValidationFailed, filename, err)
	}
	return nil
}

func countOverlappingMatches(text, needle string) int {
	if needle == "" || len(needle) > len(text) {
		return 0
	}
	count := 0
	offset := 0
	for offset <= len(text)-len(needle) {
		idx := strings.Index(text[offset:], needle)
		if idx < 0 {
			break
		}
		count++
		_, width := utf8.DecodeRuneInString(text[offset+idx:])
		if width < 1 {
			width = 1
		}
		offset += idx + width
	}
	return count
}

func hasCheckRuleID(checks []workspace.FirewallRuleCheck, ruleID string) bool {
	for _, chk := range checks {
		if chk.RuleID == ruleID {
			return true
		}
	}
	return false
}

func outboundInputsEqual(a, b FirewallReviewInput) bool {
	if a.CompanyManual != b.CompanyManual ||
		a.ProjectID != b.ProjectID ||
		a.ProjectName != b.ProjectName ||
		a.ClientOrg != b.ClientOrg ||
		a.PartnerOrg != b.PartnerOrg ||
		a.ProjectSummary != b.ProjectSummary ||
		a.AgentMD != b.AgentMD ||
		a.DeliverablePath != b.DeliverablePath ||
		a.CandidateMarkdown != b.CandidateMarkdown ||
		!slices.Equal(a.RoleTips, b.RoleTips) ||
		!ruleItemsEqual(a.ProjectGuardrails, b.ProjectGuardrails) {
		return false
	}
	if (a.Recipient == nil) != (b.Recipient == nil) {
		return false
	}
	if a.Recipient != nil {
		return personsEqual(*a.Recipient, *b.Recipient)
	}
	return true
}

func personsEqual(a, b workspace.Person) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.Org == b.Org &&
		a.Role == b.Role &&
		a.Title == b.Title &&
		slices.Equal(a.Concerns, b.Concerns) &&
		ruleItemsEqual(a.Boundaries, b.Boundaries)
}

func ruleItemsEqual(a, b []workspace.RuleItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Level != b[i].Level ||
			a[i].Content != b[i].Content ||
			!slices.Equal(a[i].Evidence, b[i].Evidence) {
			return false
		}
	}
	return true
}

func serializedJSONStats(v any) (bytesWritten int, totalLines int, version string, err error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return 0, 0, "", fmt.Errorf("guard: marshal json stats: %w", err)
	}
	raw = append(raw, '\n')
	text := string(raw)
	return len(raw), countTextLines(text), workspace.ContentVersion(text), nil
}

func normalizeProjectForJSONStats(p workspace.Project) workspace.Project {
	if p.Workstreams == nil {
		p.Workstreams = []workspace.Workstream{}
	} else {
		p.Workstreams = slices.Clone(p.Workstreams)
	}
	if p.CardUpdates == nil {
		p.CardUpdates = []workspace.CardUpdate{}
	} else {
		updates := make([]workspace.CardUpdate, len(p.CardUpdates))
		for i, u := range p.CardUpdates {
			if u.Evidence == nil {
				u.Evidence = []workspace.EvidenceRef{}
			} else {
				u.Evidence = slices.Clone(u.Evidence)
			}
			updates[i] = u
		}
		p.CardUpdates = updates
	}
	if p.Conflicts == nil {
		p.Conflicts = []workspace.Conflict{}
	} else {
		conflicts := make([]workspace.Conflict, len(p.Conflicts))
		for i, c := range p.Conflicts {
			if c.Sides == nil {
				c.Sides = []workspace.ConflictSide{}
			} else {
				sides := make([]workspace.ConflictSide, len(c.Sides))
				for j, s := range c.Sides {
					if s.Evidence == nil {
						s.Evidence = []workspace.EvidenceRef{}
					} else {
						s.Evidence = slices.Clone(s.Evidence)
					}
					sides[j] = s
				}
				c.Sides = sides
			}
			conflicts[i] = c
		}
		p.Conflicts = conflicts
	}
	p.Guardrails = cloneRuleItems(p.Guardrails)
	return p
}

func normalizePeopleForJSONStats(pf workspace.PeopleFile) workspace.PeopleFile {
	if pf.People == nil {
		pf.People = []workspace.Person{}
		return pf
	}
	people := make([]workspace.Person, len(pf.People))
	for i, p := range pf.People {
		people[i] = clonePerson(p)
	}
	pf.People = people
	return pf
}

func normalizeBoardForJSONStats(bf workspace.BoardFile) workspace.BoardFile {
	if bf.Items == nil {
		bf.Items = []workspace.BoardItem{}
		return bf
	}
	items := make([]workspace.BoardItem, len(bf.Items))
	for i, item := range bf.Items {
		if item.RaisedEvidence == nil {
			item.RaisedEvidence = []workspace.EvidenceRef{}
		} else {
			item.RaisedEvidence = slices.Clone(item.RaisedEvidence)
		}
		if item.ResolvedEvidence == nil {
			item.ResolvedEvidence = []workspace.EvidenceRef{}
		} else {
			item.ResolvedEvidence = slices.Clone(item.ResolvedEvidence)
		}
		items[i] = item
	}
	bf.Items = items
	return bf
}

func collectRedlineIDs(in FirewallReviewInput) map[string]struct{} {
	ids := make(map[string]struct{})
	for _, r := range in.ProjectGuardrails {
		if r.Level == workspace.RuleLevelRedline && r.ID != "" {
			ids[r.ID] = struct{}{}
		}
	}
	if in.Recipient != nil {
		for _, r := range in.Recipient.Boundaries {
			if r.Level == workspace.RuleLevelRedline && r.ID != "" {
				ids[r.ID] = struct{}{}
			}
		}
	}
	return ids
}

func cloneRuleItems(items []workspace.RuleItem) []workspace.RuleItem {
	if items == nil {
		return []workspace.RuleItem{}
	}
	out := make([]workspace.RuleItem, len(items))
	for i, item := range items {
		if item.Evidence == nil {
			item.Evidence = []workspace.EvidenceRef{}
		} else {
			item.Evidence = slices.Clone(item.Evidence)
		}
		out[i] = item
	}
	return out
}

func clonePerson(p workspace.Person) workspace.Person {
	if p.Concerns == nil {
		p.Concerns = []string{}
	} else {
		p.Concerns = slices.Clone(p.Concerns)
	}
	p.Boundaries = cloneRuleItems(p.Boundaries)
	return p
}

func findPersonByID(pf workspace.PeopleFile, id string) (workspace.Person, bool) {
	for _, p := range pf.People {
		if p.ID == id {
			return p, true
		}
	}
	return workspace.Person{}, false
}

func isSafeProjectID(projectID string) bool {
	return projectID != "" &&
		projectID != "." &&
		projectID != ".." &&
		!strings.HasPrefix(projectID, ".") &&
		strings.TrimSpace(projectID) == projectID &&
		!strings.ContainsAny(projectID, "/\\\x00")
}

func isSafeBucketSegment(seg string) bool {
	return seg != "" &&
		seg != "." &&
		seg != ".." &&
		!strings.HasPrefix(seg, ".") &&
		strings.TrimSpace(seg) == seg &&
		!strings.ContainsAny(seg, "/\\\x00") &&
		!strings.Contains(seg, "..")
}

func isValidMarkdownName(name string) bool {
	if name == "" ||
		strings.HasPrefix(name, ".") ||
		strings.IndexByte(name, 0) >= 0 ||
		!utf8.ValidString(name) ||
		strings.TrimSpace(name) != name ||
		strings.ContainsAny(name, "/\\") ||
		strings.Contains(name, "..") {
		return false
	}
	if !strings.HasSuffix(name, ".md") {
		return false
	}
	stem := strings.TrimSuffix(name, ".md")
	return strings.TrimSpace(stem) != "" && stem != "."
}

func countTextLines(s string) int {
	if len(s) == 0 {
		return 0
	}
	n := strings.Count(s, "\n")
	if s[len(s)-1] != '\n' {
		n++
	}
	return n
}
