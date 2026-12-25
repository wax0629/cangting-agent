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
	guardProjectsDir     = "projects"
	guardCompanyDir      = "company"
	guardSourcesDir      = "sources"
	guardDeliverablesDir = "deliverables"
	guardAgentMDFile     = "AGENT.md"
	guardProjectJSON     = "project.json"
	guardPeopleJSON      = "people.json"
	guardBoardJSON       = "board.json"
	guardAuditsJSON      = ".audits.json"
	guardLastDiffJSON    = ".last_diff.json"
)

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
	mu       sync.RWMutex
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
	return g.validateAndCommit(ctx, target, req.Content, !exists, 0)
}

// Edit applies exact text replacement in memory and runs the same validation and commit pipeline as Write.
func (g *Guard) Edit(ctx context.Context, req EditRequest) (MutationResult, error) {
	if err := ctx.Err(); err != nil {
		return MutationResult{}, err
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
	if req.OldText == "" {
		return MutationResult{}, fmt.Errorf("%w: edit old_text must not be empty", ErrValidationFailed)
	}
	if req.OldText == req.NewText {
		return MutationResult{}, fmt.Errorf("%w: edit old_text and new_text must differ", ErrValidationFailed)
	}
	if !exists {
		return MutationResult{}, fmt.Errorf("%w: %s", workspace.ErrNotFound, target.relPath)
	}

	existing, err := g.readManagedText(target)
	if err != nil {
		return MutationResult{}, err
	}

	matches := strings.Count(existing, req.OldText)
	if matches == 0 {
		return MutationResult{}, fmt.Errorf(
			"%w: edit target text not found in %s; re-read the file and provide an exact snippet",
			ErrValidationFailed, target.relPath,
		)
	}
	if !req.ReplaceAll && matches > 1 {
		return MutationResult{}, fmt.Errorf(
			"%w: edit target text has ambiguous match (%d occurrences) in %s; include more surrounding context or set replace_all=true",
			ErrValidationFailed, matches, target.relPath,
		)
	}

	var candidate string
	var replacements int
	if req.ReplaceAll {
		candidate = strings.ReplaceAll(existing, req.OldText, req.NewText)
		replacements = matches
	} else {
		candidate = strings.Replace(existing, req.OldText, req.NewText, 1)
		replacements = 1
	}

	return g.validateAndCommit(ctx, target, candidate, false, replacements)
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

	exists, err := inspectTargetFile(target.absPath, target.relPath)
	if err != nil {
		return resolvedTarget{}, false, err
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

func isWithinBaseDir(baseDir, candidate string) bool {
	rel, err := filepath.Rel(baseDir, candidate)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func inspectTargetFile(absPath, relPath string) (bool, error) {
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("guard: stat %s: %w", relPath, err)
	}
	if info.IsDir() {
		return false, fmt.Errorf("%w: %s is a directory", ErrReadOnlyTarget, relPath)
	}
	return true, nil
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

func (g *Guard) validateAndCommit(
	ctx context.Context,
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

	case targetKindDeliverable:
		return g.commitDeliverable(ctx, target, candidate, created, replacements)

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

	existing, err := g.mgr.ReadProject(target.projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return MutationResult{}, err
	}
	if err == nil {
		if err := checkCardUpdateDecisions(existing.CardUpdates, proj.CardUpdates); err != nil {
			return MutationResult{}, err
		}
	}

	if err := g.mgr.SaveProject(target.projectID, proj); err != nil {
		return MutationResult{}, err
	}
	return g.jsonMutationResult(target, created, replacements)
}

func (g *Guard) commitPeopleJSON(
	target resolvedTarget,
	candidate string,
	created bool,
	replacements int,
) (MutationResult, error) {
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
	if err := g.checkPeopleReferences(target.projectID, people); err != nil {
		return MutationResult{}, err
	}

	if err := g.mgr.SavePeople(target.projectID, people); err != nil {
		return MutationResult{}, err
	}
	return g.jsonMutationResult(target, created, replacements)
}

func (g *Guard) commitBoardJSON(
	target resolvedTarget,
	candidate string,
	created bool,
	replacements int,
) (MutationResult, error) {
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

	existing, err := g.mgr.ReadBoard(target.projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return MutationResult{}, err
	}
	if err == nil {
		if err := checkBoardDecisions(existing.Items, board.Items); err != nil {
			return MutationResult{}, err
		}
	}

	if err := g.mgr.SaveBoard(target.projectID, board); err != nil {
		return MutationResult{}, err
	}
	return g.jsonMutationResult(target, created, replacements)
}

func (g *Guard) commitDeliverable(
	ctx context.Context,
	target resolvedTarget,
	candidate string,
	created bool,
	replacements int,
) (MutationResult, error) {
	if err := validatePureMarkdown(candidate); err != nil {
		return MutationResult{}, err
	}

	people, err := g.readPeopleOrEmpty(target.projectID)
	if err != nil {
		return MutationResult{}, err
	}
	recipientID, err := workspace.ValidateDeliverableRelPath(target.projectRelPath, people)
	if err != nil {
		return MutationResult{}, fmt.Errorf("%w: %w", ErrValidationFailed, err)
	}

	if g.reviewer == nil {
		return MutationResult{}, fmt.Errorf("%w: outbound reviewer is nil", ErrReviewerUnavailable)
	}

	input, err := g.buildOutboundInput(target.projectID, target.projectRelPath, recipientID, people, candidate)
	if err != nil {
		return MutationResult{}, err
	}

	verdict, err := g.reviewer.ReviewDeliverable(ctx, input)
	if err != nil {
		return MutationResult{}, fmt.Errorf("%w: %w", ErrReviewerUnavailable, err)
	}

	if rejectErr := evaluateOutboundVerdict(target.projectRelPath, input, verdict); rejectErr != nil {
		return MutationResult{}, rejectErr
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

	if err := g.mgr.WriteProjectMarkdown(target.projectID, target.projectRelPath, candidate); err != nil {
		return MutationResult{}, err
	}

	checks := make([]workspace.FirewallRuleCheck, len(verdict.Checks))
	copy(checks, verdict.Checks)
	record := workspace.FirewallAuditRecord{
		CheckedAt:   g.now().UTC().Format(time.RFC3339),
		RecipientID: recipientID,
		Passed:      true,
		Checks:      checks,
	}
	audits.Records[target.projectRelPath] = record

	if err := g.mgr.SaveAudits(target.projectID, audits); err != nil {
		return MutationResult{}, err
	}

	recordCopy := record
	recordCopy.Checks = slices.Clone(record.Checks)
	return MutationResult{
		RelPath:      target.relPath,
		Created:      created,
		BytesWritten: len(candidate),
		TotalLines:   countTextLines(candidate),
		Replacements: replacements,
		AuditRecord:  &recordCopy,
	}, nil
}

func (g *Guard) buildOutboundInput(
	projectID, projectRelPath, recipientID string,
	people workspace.PeopleFile,
	candidate string,
) (FirewallReviewInput, error) {
	companyManual, err := g.mgr.ReadCompanyManual()
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return FirewallReviewInput{}, err
	}

	proj, err := g.mgr.ReadProject(projectID)
	if err != nil {
		return FirewallReviewInput{}, err
	}

	agentMD, err := g.mgr.ReadAgentMD(projectID)
	if err != nil && !errors.Is(err, workspace.ErrNotFound) {
		return FirewallReviewInput{}, err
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
			return FirewallReviewInput{}, fmt.Errorf("%w: %w %q", ErrValidationFailed, workspace.ErrUnknownPerson, recipientID)
		}
		cloned := clonePerson(person)
		in.Recipient = &cloned
		in.RoleTips = workspace.DefaultRoleTips(cloned.Role)
	}

	return in, nil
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
			next.NewValue != old.NewValue {
			return fmt.Errorf(
				"%w: card_update %q was already %q by user and its field/old_value/new_value/status cannot be altered; 保留已裁定记录不动，若新材料带来二次变化，请新增独立 id 的 CardUpdate 或在回复中显式告知用户",
				ErrDecisionRegression, old.ID, old.Status,
			)
		}
	}
	return nil
}

func checkBoardDecisions(existing, candidate []workspace.BoardItem) error {
	nextByID := make(map[string]workspace.BoardItem, len(candidate))
	for _, item := range candidate {
		nextByID[item.ID] = item
	}

	for _, old := range existing {
		if !old.ResolvedByUser {
			continue
		}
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

func (g *Guard) jsonMutationResult(target resolvedTarget, created bool, replacements int) (MutationResult, error) {
	//nolint:gosec // absPath is canonicalized and verified within workspace root via workspace.Manager.ResolvePath.
	data, err := os.ReadFile(target.absPath)
	if err != nil {
		return MutationResult{}, fmt.Errorf("guard: stat written %s: %w", target.relPath, err)
	}
	return MutationResult{
		RelPath:      target.relPath,
		Created:      created,
		BytesWritten: len(data),
		TotalLines:   countTextLines(string(data)),
		Replacements: replacements,
	}, nil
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
