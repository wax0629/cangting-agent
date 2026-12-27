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
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/tools"
)

const policyHookName = "cangting_guard"

var rmToolSchema = []byte(`{"type":"object","properties":{"path":{"type":"string","description":"Workspace-relative path of an unreferenced deliverable draft to delete (projects/<project_id>/deliverables/<person_id|_shared>/<name>.md)."}},"required":["path"],"additionalProperties":false}`)

// NewMutatingTools builds the guarded write, edit, and rm tools bound to mgr and g.
func NewMutatingTools(mgr *workspace.Manager, g MutationGuard) ([]core.Tool, error) {
	if mgr == nil {
		return nil, errors.New("agent: workspace manager is required")
	}
	if writeIsNilGuard(g) {
		return nil, errors.New("agent: mutation guard is required")
	}

	adapter := &writeGuardAdapter{
		mgr:   mgr,
		guard: g,
		locks: make(map[string]*sync.Mutex),
	}
	barrier := newStepRuleBarrier()
	writeTool := &stepRuleBarrierTool{
		inner:   tools.NewWriteToolWithDeps(tools.WriteDeps{Files: adapter}),
		barrier: barrier,
	}
	editTool := &stepRuleBarrierTool{
		inner:   tools.NewEditToolWithDeps(tools.EditDeps{Files: adapter}),
		barrier: barrier,
	}
	deleteTool := &rmTool{guard: g, lockPath: adapter.writePathLock}
	return []core.Tool{writeTool, editTool, deleteTool}, nil
}

type classifierTool interface {
	core.Tool
	ClassifyCall(ctx context.Context, call core.Call) (core.CallMetadata, error)
}

type plannedRuleCall struct {
	toolUseID string
	relPath   string
}

type stepRuleState struct {
	stepNo     int
	failedByP  map[string]string
	pendingByP map[string][]plannedRuleCall
}

const maxTrackedRunStepBarriers = 64

type stepRuleBarrier struct {
	mu    sync.Mutex
	byRun map[string]stepRuleState
	order []string
}

func newStepRuleBarrier() *stepRuleBarrier {
	return &stepRuleBarrier{
		byRun: make(map[string]stepRuleState),
	}
}

func (b *stepRuleBarrier) ensureRunStepLocked(runID string, stepNo int) stepRuleState {
	entry, exists := b.byRun[runID]
	if !exists {
		if len(b.order) >= maxTrackedRunStepBarriers {
			evict := b.order[0]
			b.order = b.order[1:]
			delete(b.byRun, evict)
		}
		b.order = append(b.order, runID)
	}
	if !exists || entry.stepNo != stepNo {
		entry = stepRuleState{
			stepNo:     stepNo,
			failedByP:  make(map[string]string),
			pendingByP: make(map[string][]plannedRuleCall),
		}
	}
	return entry
}

func (b *stepRuleBarrier) recordPlannedRule(runID string, stepNo int, projectID, toolUseID, relPath string) {
	if runID == "" || stepNo <= 0 || projectID == "" || relPath == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	entry := b.ensureRunStepLocked(runID, stepNo)
	existing := entry.pendingByP[projectID]
	for _, p := range existing {
		if toolUseID != "" && p.toolUseID == toolUseID {
			b.byRun[runID] = entry
			return
		}
	}
	entry.pendingByP[projectID] = append(existing, plannedRuleCall{
		toolUseID: toolUseID,
		relPath:   relPath,
	})
	b.byRun[runID] = entry
}

func (b *stepRuleBarrier) markRuleCommitted(runID string, stepNo int, projectID, toolUseID, relPath string) {
	if runID == "" || stepNo <= 0 || projectID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.byRun[runID]
	if !ok || entry.stepNo != stepNo {
		return
	}
	list := entry.pendingByP[projectID]
	if len(list) == 0 {
		return
	}
	remaining := make([]plannedRuleCall, 0, len(list))
	removed := false
	for _, p := range list {
		if !removed && ((toolUseID != "" && p.toolUseID == toolUseID) || (toolUseID == "" && p.relPath == relPath)) {
			removed = true
			continue
		}
		remaining = append(remaining, p)
	}
	if len(remaining) == 0 {
		delete(entry.pendingByP, projectID)
	} else {
		entry.pendingByP[projectID] = remaining
	}
	b.byRun[runID] = entry
}

func (b *stepRuleBarrier) recordFailure(runID string, stepNo int, projectID, toolUseID, relPath string) {
	if runID == "" || stepNo <= 0 || projectID == "" || relPath == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	entry := b.ensureRunStepLocked(runID, stepNo)
	if _, already := entry.failedByP[projectID]; !already {
		entry.failedByP[projectID] = relPath
	}
	b.byRun[runID] = entry
	_ = toolUseID
}

func (b *stepRuleBarrier) failedRule(runID string, stepNo int, projectID string) string {
	if runID == "" || stepNo <= 0 || projectID == "" {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.byRun[runID]
	if !ok || entry.stepNo != stepNo {
		return ""
	}
	return entry.failedByP[projectID]
}

func (b *stepRuleBarrier) pendingRule(runID string, stepNo int, projectID string) string {
	if runID == "" || stepNo <= 0 || projectID == "" {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.byRun[runID]
	if !ok || entry.stepNo != stepNo {
		return ""
	}
	list := entry.pendingByP[projectID]
	if len(list) == 0 {
		return ""
	}
	return list[0].relPath
}

type stepRuleBarrierTool struct {
	inner   classifierTool
	barrier *stepRuleBarrier
}

func (t *stepRuleBarrierTool) Name() string                { return t.inner.Name() }
func (t *stepRuleBarrierTool) Description() string         { return t.inner.Description() }
func (t *stepRuleBarrierTool) Schema() json.RawMessage     { return t.inner.Schema() }
func (t *stepRuleBarrierTool) SideEffect() core.SideEffect { return t.inner.SideEffect() }

func (t *stepRuleBarrierTool) ClassifyCall(ctx context.Context, call core.Call) (core.CallMetadata, error) {
	meta, err := t.inner.ClassifyCall(ctx, call)
	if err == nil {
		relPath, projectID, isRule, _ := extractProjectMutationRole(call.Input)
		if isRule && call.RunID != "" && call.StepNo > 0 && projectID != "" {
			t.barrier.recordPlannedRule(call.RunID, call.StepNo, projectID, call.ToolUseID, relPath)
		}
	}
	return meta, err
}

func (t *stepRuleBarrierTool) Execute(ctx context.Context, call core.Call) (core.Result, error) {
	relPath, projectID, isRule, isDeliverable := extractProjectMutationRole(call.Input)
	if isDeliverable && call.RunID != "" && call.StepNo > 0 {
		if failedPath := t.barrier.failedRule(call.RunID, call.StepNo, projectID); failedPath != "" {
			resolvedTarget := tools.TargetPrefixWorkspace + relPath
			msg := fmt.Sprintf(
				"%v: deliverable %s deferred because prerequisite rule/ledger update %s failed validation in the same step; fix and commit %s first, then submit the deliverable draft in the next step",
				guard.ErrValidationFailed,
				relPath,
				failedPath,
				failedPath,
			)
			return rmErrorResult("validation_failed", resolvedTarget, relPath, msg), nil
		}
		if pendingPath := t.barrier.pendingRule(call.RunID, call.StepNo, projectID); pendingPath != "" {
			resolvedTarget := tools.TargetPrefixWorkspace + relPath
			msg := fmt.Sprintf(
				"%v: deliverable %s deferred because rule/ledger update %s is also scheduled later in the same step; commit %s first, then submit the deliverable draft in the next step so firewall audits against the latest rules",
				guard.ErrValidationFailed,
				relPath,
				pendingPath,
				pendingPath,
			)
			return rmErrorResult("validation_failed", resolvedTarget, relPath, msg), nil
		}
	}

	res, err := t.inner.Execute(ctx, call)
	if isRule && call.RunID != "" && call.StepNo > 0 {
		if err != nil || res.IsError {
			t.barrier.recordFailure(call.RunID, call.StepNo, projectID, call.ToolUseID, relPath)
		} else {
			t.barrier.markRuleCommitted(call.RunID, call.StepNo, projectID, call.ToolUseID, relPath)
		}
	}
	return res, err
}

func extractProjectMutationRole(rawInput json.RawMessage) (relPath, projectID string, isRule, isDeliverable bool) {
	trimmed := bytes.TrimSpace(rawInput)
	if len(trimmed) == 0 {
		return "", "", false, false
	}
	var in policyPathInput
	if err := json.Unmarshal(trimmed, &in); err != nil || in.Path == nil {
		return "", "", false, false
	}
	norm, err := NormalizeVisibleRelPath(*in.Path, false)
	if err != nil {
		return "", "", false, false
	}
	parts := strings.Split(norm, "/")
	if len(parts) < 3 || parts[0] != "projects" || parts[1] == "" {
		return norm, "", false, false
	}
	pid := parts[1]
	if len(parts) == 3 && (parts[2] == "project.json" || parts[2] == "people.json" || parts[2] == "AGENT.md") {
		return norm, pid, true, false
	}
	if len(parts) >= 4 && parts[2] == "deliverables" {
		return norm, pid, false, true
	}
	return norm, pid, false, false
}

// SessionProjectResolver maps an Eri session ID to its owning workspace project ID.
type SessionProjectResolver func(ctx context.Context, sessionID string) (string, bool)

// NewGuardPolicyHook constructs a pre-execution PolicyHook that blocks unauthorized tools,
// out-of-scope targets, read-only mutations, raw source overwrites, and non-deliverable deletes.
func NewGuardPolicyHook(g MutationGuard) core.PolicyHook {
	return NewScopedGuardPolicyHook(g, nil)
}

// NewScopedGuardPolicyHook constructs a PolicyHook that additionally restricts mutating tools
// (write, edit, rm) to the active session's own project directory while keeping read tools cross-project.
func NewScopedGuardPolicyHook(g MutationGuard, resolveProject SessionProjectResolver) core.PolicyHook {
	return core.PolicyHookFunc(func(ctx context.Context, req core.PolicyRequest) (core.PolicyDecision, error) {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return core.PolicyDecision{}, err
			}
		}

		toolName := cmp.Or(strings.TrimSpace(req.Call.ToolName), strings.TrimSpace(req.Definition.Name))
		if !policyAllowedTool(toolName) {
			return policyDeny(fmt.Sprintf("tool %q is not permitted in this workspace", toolName)), nil
		}

		allowRoot := toolName == ToolNameLS || toolName == ToolNameGrep
		relPath, denyReason := policyExtractRelPath(req, allowRoot)
		if denyReason != "" {
			return policyDeny(denyReason), nil
		}

		switch toolName {
		case ToolNameLS, ToolNameGrep, tools.ToolNameRead:
			return policyAllow(), nil
		case tools.ToolNameWrite, tools.ToolNameEdit, ToolNameRM:
			if deny := policyCheckSessionProjectScope(ctx, resolveProject, req.Call.SessionID, relPath); deny != "" {
				return policyDeny(deny), nil
			}
			switch toolName {
			case tools.ToolNameWrite:
				return policyEvaluateMutatingTarget(g, relPath, false, false)
			case tools.ToolNameEdit:
				return policyEvaluateMutatingTarget(g, relPath, true, false)
			default:
				return policyEvaluateMutatingTarget(g, relPath, false, true)
			}
		default:
			return policyDeny(fmt.Sprintf("tool %q is not permitted in this workspace", toolName)), nil
		}
	})
}

func policyCheckSessionProjectScope(
	ctx context.Context,
	resolveProject SessionProjectResolver,
	sessionID string,
	relPath string,
) string {
	if resolveProject == nil {
		return ""
	}
	parts := strings.Split(relPath, "/")
	if len(parts) < 2 || parts[0] != "projects" || parts[1] == "" {
		return ""
	}
	trimmedSessionID := strings.TrimSpace(sessionID)
	if trimmedSessionID == "" {
		return fmt.Sprintf(
			"project scope check failed: missing session_id while attempting to mutate %q",
			relPath,
		)
	}
	sessionProjID, ok := resolveProject(ctx, trimmedSessionID)
	sessionProjID = strings.TrimSpace(sessionProjID)
	if !ok || sessionProjID == "" {
		return fmt.Sprintf(
			"project scope check failed: unable to resolve bound project for session %q while attempting to mutate %q",
			trimmedSessionID, relPath,
		)
	}
	if parts[1] != sessionProjID {
		return fmt.Sprintf(
			"cross-project write is forbidden: this session belongs to project %q and cannot modify %q (read other projects freely and record a cross_project board item in %q for salesperson transfer)",
			sessionProjID, relPath, sessionProjID,
		)
	}
	return ""
}

type writeGuardAdapter struct {
	mgr   *workspace.Manager
	guard MutationGuard

	locksMu sync.Mutex
	locks   map[string]*sync.Mutex
}

func (a *writeGuardAdapter) writePathLock(relPath string) *sync.Mutex {
	a.locksMu.Lock()
	defer a.locksMu.Unlock()
	mu, ok := a.locks[relPath]
	if !ok {
		mu = &sync.Mutex{}
		a.locks[relPath] = mu
	}
	return mu
}

func (a *writeGuardAdapter) WriteFile(ctx context.Context, req tools.WriteFileRequest) (tools.WriteFileResult, error) {
	ctx = rmNormalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return tools.WriteFileResult{}, err
	}

	relPath, err := NormalizeVisibleRelPath(req.Path, false)
	if err != nil {
		return tools.WriteFileResult{}, fmt.Errorf("%w: %w", tools.ErrInvalidResourceTarget, err)
	}
	if _, err := a.mgr.ResolvePath(relPath); err != nil {
		return tools.WriteFileResult{}, fmt.Errorf("%w: %w", tools.ErrInvalidResourceTarget, err)
	}

	mu := a.writePathLock(relPath)
	mu.Lock()
	defer mu.Unlock()
	if err := ctx.Err(); err != nil {
		return tools.WriteFileResult{}, err
	}

	if err := a.guard.CheckTargetAllowed(relPath, false); err != nil {
		return tools.WriteFileResult{}, writeMapGuardError(relPath, err, false)
	}

	res, err := a.guard.Write(ctx, guard.WriteRequest{
		RelPath:         relPath,
		Content:         req.Content,
		CreateOnly:      req.CreateOnly,
		ExpectedVersion: req.ExpectedVersion,
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return tools.WriteFileResult{}, ctxErr
		}
		return tools.WriteFileResult{}, writeMapGuardError(relPath, err, false)
	}

	canonicalPath := cmp.Or(res.RelPath, relPath)
	version := res.Version
	bytesWritten := cmp.Or(res.BytesWritten, len(req.Content))
	totalLines := cmp.Or(res.TotalLines, writeCountLines(req.Content))
	// Prefer the version computed inside Guard's lock so concurrent human writes immediately after unlock
	// can never leak their newer version back to this agent call. Fall back to reading disk only for test stubs.
	if version == "" {
		diskContent, exists, err := writeReadVisibleFile(a.mgr, canonicalPath)
		if err != nil {
			return tools.WriteFileResult{}, err
		}
		if exists {
			version = ComputeContentVersion(diskContent)
			bytesWritten = len(diskContent)
			totalLines = writeCountLines(diskContent)
		} else {
			version = ComputeContentVersion(req.Content)
		}
	}

	return tools.WriteFileResult{
		Path:         canonicalPath,
		Version:      version,
		Created:      res.Created,
		BytesWritten: bytesWritten,
		TotalLines:   totalLines,
		DiffSummary:  writeFormatAuditSummary(res.AuditRecord),
	}, nil
}

func (a *writeGuardAdapter) EditFile(ctx context.Context, req tools.EditFileRequest) (tools.EditFileResult, error) {
	ctx = rmNormalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return tools.EditFileResult{}, err
	}

	relPath, err := NormalizeVisibleRelPath(req.Path, false)
	if err != nil {
		return tools.EditFileResult{}, fmt.Errorf("%w: %w", tools.ErrInvalidResourceTarget, err)
	}
	if _, err := a.mgr.ResolvePath(relPath); err != nil {
		return tools.EditFileResult{}, fmt.Errorf("%w: %w", tools.ErrInvalidResourceTarget, err)
	}

	mu := a.writePathLock(relPath)
	mu.Lock()
	defer mu.Unlock()
	if err := ctx.Err(); err != nil {
		return tools.EditFileResult{}, err
	}

	if err := a.guard.CheckTargetAllowed(relPath, true); err != nil {
		return tools.EditFileResult{}, writeMapGuardError(relPath, err, true)
	}

	res, err := a.guard.Edit(ctx, guard.EditRequest{
		RelPath:         relPath,
		OldText:         req.OldText,
		NewText:         req.NewText,
		ReplaceAll:      req.ReplaceAll,
		ExpectedVersion: req.ExpectedVersion,
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return tools.EditFileResult{}, ctxErr
		}
		return tools.EditFileResult{}, writeMapGuardError(relPath, err, true)
	}

	canonicalPath := cmp.Or(res.RelPath, relPath)
	version := res.Version
	if version == "" {
		diskContent, exists, err := writeReadVisibleFile(a.mgr, canonicalPath)
		if err != nil {
			return tools.EditFileResult{}, err
		}
		if exists {
			version = ComputeContentVersion(diskContent)
		}
	}

	return tools.EditFileResult{
		Path:         canonicalPath,
		Version:      version,
		Replacements: res.Replacements,
		DiffSummary:  writeFormatAuditSummary(res.AuditRecord),
	}, nil
}

func writeIsNilGuard(g MutationGuard) bool {
	if g == nil {
		return true
	}
	v := reflect.ValueOf(g)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}

func writeReadVisibleFile(mgr *workspace.Manager, relPath string) (string, bool, error) {
	absPath, err := mgr.ResolvePath(relPath)
	if err != nil {
		return "", false, fmt.Errorf("%w: %w", tools.ErrInvalidResourceTarget, err)
	}
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("agent: stat %s: %w", relPath, err)
	}
	if info.IsDir() {
		return "", false, fmt.Errorf("%w: %s is a directory", tools.ErrInvalidResourceTarget, relPath)
	}
	//nolint:gosec // absPath is canonicalized and verified inside workspace root by mgr.ResolvePath.
	data, err := os.ReadFile(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("agent: read %s: %w", relPath, err)
	}
	return string(data), true, nil
}

func writeMapGuardError(relPath string, err error, isEdit bool) error {
	if err == nil {
		return nil
	}
	var guardVC *guard.VersionConflictError
	if errors.As(err, &guardVC) {
		return &tools.VersionConflictError{
			Path:            cmp.Or(guardVC.RelPath, relPath),
			ExpectedVersion: guardVC.ExpectedVersion,
			CurrentVersion:  guardVC.CurrentVersion,
			Missing:         guardVC.Missing,
		}
	}
	if errors.Is(err, tools.ErrVersionConflict) ||
		errors.Is(err, tools.ErrAlreadyExists) ||
		errors.Is(err, tools.ErrNotFound) ||
		errors.Is(err, tools.ErrEditMatchNotFound) ||
		errors.Is(err, tools.ErrEditAmbiguousMatch) ||
		errors.Is(err, tools.ErrInvalidResourceTarget) {
		return err
	}
	if errors.Is(err, workspace.ErrAlreadyExists) {
		return fmt.Errorf("%w: %w", tools.ErrAlreadyExists, err)
	}
	if isEdit && errors.Is(err, guard.ErrValidationFailed) {
		msg := err.Error()
		if strings.Contains(msg, "edit target text not found") {
			return fmt.Errorf("%w: %w", tools.ErrEditMatchNotFound, err)
		}
		if strings.Contains(msg, "edit target text has ambiguous match") {
			return &tools.AmbiguousMatchError{
				Path:       relPath,
				MatchCount: editParseAmbiguousCount(msg),
			}
		}
	}
	// Preserve guard domain errors verbatim so Eri surfaces structured diagnostics for self-correction.
	if errors.Is(err, guard.ErrReadOnlyTarget) ||
		errors.Is(err, guard.ErrSourceImmutable) ||
		errors.Is(err, guard.ErrValidationFailed) ||
		errors.Is(err, guard.ErrDecisionRegression) ||
		errors.Is(err, guard.ErrFirewallRejected) ||
		errors.Is(err, guard.ErrReviewerUnavailable) {
		return err
	}
	if errors.Is(err, workspace.ErrNotFound) {
		return fmt.Errorf("%w: %w", tools.ErrNotFound, err)
	}
	if errors.Is(err, workspace.ErrPathEscape) || errors.Is(err, workspace.ErrInvalidPath) {
		return fmt.Errorf("%w: %w", tools.ErrInvalidResourceTarget, err)
	}
	return err
}

func editParseAmbiguousCount(msg string) int {
	const prefix = "ambiguous match ("
	_, rest, ok := strings.Cut(msg, prefix)
	if !ok {
		return 0
	}
	numStr, _, ok := strings.Cut(rest, " ")
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(numStr)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func writeCountLines(s string) int {
	if len(s) == 0 {
		return 0
	}
	n := strings.Count(s, "\n")
	if s[len(s)-1] != '\n' {
		n++
	}
	return n
}

func writeFormatAuditSummary(rec *workspace.FirewallAuditRecord) string {
	if rec == nil || !rec.Passed {
		return ""
	}
	return fmt.Sprintf("firewall audit passed (%d checks)", len(rec.Checks))
}

type rmTool struct {
	guard    MutationGuard
	lockPath func(relPath string) *sync.Mutex
}

type rmInput struct {
	Path string `json:"path"`
}

func (t *rmTool) Name() string { return ToolNameRM }

func (t *rmTool) Description() string {
	return "Delete an obsolete outbound deliverable draft under projects/<project_id>/deliverables/<person_id|_shared>/<name>.md that is no longer referenced by board.json, and clean up its .audits.json record. Never permitted on company/*, sources/*, AGENT.md, or core JSON files."
}

func (t *rmTool) Schema() json.RawMessage { return bytes.Clone(rmToolSchema) }

func (t *rmTool) SideEffect() core.SideEffect { return core.SideEffectMutating }

func (t *rmTool) ClassifyCall(ctx context.Context, call core.Call) (core.CallMetadata, error) {
	ctx = rmNormalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return core.CallMetadata{SideEffect: core.SideEffectUnknown}, err
	}
	in, err := rmDecodeInput(call.Input)
	if err != nil {
		return core.CallMetadata{SideEffect: core.SideEffectUnknown}, err
	}
	target, err := tools.ParseResourceTarget(in.Path)
	if err != nil {
		return core.CallMetadata{SideEffect: core.SideEffectUnknown}, err
	}
	return core.CallMetadata{
		ResolvedTarget: target.ResolvedTarget,
		SideEffect:     core.SideEffectMutating,
	}, nil
}

func (t *rmTool) Execute(ctx context.Context, call core.Call) (core.Result, error) {
	ctx = rmNormalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return core.Result{}, err
	}

	in, err := rmDecodeInput(call.Input)
	if err != nil {
		return rmErrorResult("invalid_arguments", "", "", fmt.Sprintf("invalid rm arguments: %v", err)), nil
	}
	target, err := tools.ParseResourceTarget(in.Path)
	if err != nil {
		return rmErrorResult("invalid_arguments", "", "", fmt.Sprintf("invalid rm target: %v", err)), nil
	}
	if target.Kind != tools.ResourceKindWorkspaceFile {
		return rmErrorResult(
			"unsupported_target",
			target.ResolvedTarget,
			"",
			fmt.Sprintf("rm only supports workspace deliverable drafts, got %s (%s)", target.Kind, target.ResolvedTarget),
		), nil
	}
	relPath, err := NormalizeVisibleRelPath(in.Path, false)
	if err != nil {
		return rmErrorResult("invalid_arguments", target.ResolvedTarget, "", fmt.Sprintf("invalid rm target %s: %v", target.ResolvedTarget, err)), nil
	}
	if writeIsNilGuard(t.guard) {
		return rmErrorResult("capability_unavailable", tools.TargetPrefixWorkspace+relPath, relPath, "mutation guard is not configured for rm"), nil
	}

	if t.lockPath != nil {
		mu := t.lockPath(relPath)
		mu.Lock()
		defer mu.Unlock()
		if err := ctx.Err(); err != nil {
			return core.Result{}, err
		}
	}

	resolvedTarget := tools.TargetPrefixWorkspace + relPath
	if err := t.guard.Delete(ctx, relPath); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return core.Result{}, ctxErr
		}
		code := rmErrorCode(err)
		return rmErrorResult(code, resolvedTarget, relPath, fmt.Sprintf("failed to delete %s: %v", resolvedTarget, err)), nil
	}

	var b strings.Builder
	b.WriteString("status: deleted\n")
	fmt.Fprintf(&b, "target: %s", resolvedTarget)
	return core.Result{
		Output: b.String(),
		Metadata: map[string]string{
			"resource_kind": string(tools.ResourceKindWorkspaceFile),
			"target":        resolvedTarget,
			"path":          relPath,
			"deleted":       "true",
		},
	}, nil
}

func rmDecodeInput(raw json.RawMessage) (rmInput, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return rmInput{}, fmt.Errorf("%w: input JSON object is required", tools.ErrInvalidResourceTarget)
	}
	if trimmed[0] != '{' {
		return rmInput{}, fmt.Errorf("%w: input must be a JSON object", tools.ErrInvalidResourceTarget)
	}
	var in rmInput
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return rmInput{}, fmt.Errorf("%w: invalid input JSON: %w", tools.ErrInvalidResourceTarget, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return rmInput{}, fmt.Errorf("%w: input must contain a single JSON object", tools.ErrInvalidResourceTarget)
	}
	if strings.TrimSpace(in.Path) == "" {
		return rmInput{}, fmt.Errorf("%w: path is required", tools.ErrInvalidResourceTarget)
	}
	return in, nil
}

func rmErrorCode(err error) string {
	switch {
	case errors.Is(err, guard.ErrReadOnlyTarget):
		return "read_only"
	case errors.Is(err, guard.ErrSourceImmutable):
		return "source_immutable"
	case errors.Is(err, guard.ErrValidationFailed):
		return "validation_failed"
	case errors.Is(err, workspace.ErrNotFound), errors.Is(err, tools.ErrNotFound):
		return "not_found"
	case errors.Is(err, workspace.ErrPathEscape), errors.Is(err, workspace.ErrInvalidPath), errors.Is(err, tools.ErrInvalidResourceTarget):
		return "invalid_arguments"
	default:
		return "delete_failed"
	}
}

func rmErrorResult(code, target, relPath, msg string) core.Result {
	meta := map[string]string{
		"error_code": code,
	}
	if target != "" {
		meta["target"] = target
	}
	if relPath != "" {
		meta["path"] = relPath
	}
	return core.Result{
		Output:   msg,
		IsError:  true,
		Metadata: meta,
	}
}

func rmNormalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

type policyPathInput struct {
	Path *string `json:"path"`
}

func policyAllowedTool(name string) bool {
	switch name {
	case ToolNameLS, ToolNameGrep, tools.ToolNameRead, tools.ToolNameWrite, tools.ToolNameEdit, ToolNameRM:
		return true
	default:
		return false
	}
}

func policyAllow() core.PolicyDecision {
	dec := core.AllowDecision()
	dec.Hook = policyHookName
	return dec
}

func policyDeny(reason string) core.PolicyDecision {
	dec := core.DenyDecision(reason)
	dec.Hook = policyHookName
	return dec
}

// policyExtractRelPath inspects both ResolvedTarget and raw Call.Input.path so
// path traversal segments folded by ParseResourceTarget cannot bypass the policy hook.
func policyExtractRelPath(req core.PolicyRequest, allowRoot bool) (relPath string, denyReason string) {
	var resolvedRel string
	hasResolved := false
	if rt := strings.TrimSpace(req.ResolvedTarget); rt != "" {
		norm, reason := policyNormalizeCandidate(rt, allowRoot)
		if reason != "" {
			return "", reason
		}
		resolvedRel = norm
		hasResolved = true
	}

	var inputRel string
	hasInput := false
	trimmedInput := bytes.TrimSpace(req.Call.Input)
	if len(trimmedInput) > 0 {
		var in policyPathInput
		if err := json.Unmarshal(trimmedInput, &in); err != nil {
			return "", fmt.Sprintf("invalid tool input JSON: %v", err)
		}
		if in.Path != nil {
			norm, reason := policyNormalizeCandidate(*in.Path, allowRoot)
			if reason != "" {
				return "", reason
			}
			inputRel = norm
			hasInput = true
		}
	}

	if hasResolved && hasInput && resolvedRel != inputRel {
		return "", fmt.Sprintf("resolved target %q does not match input path %q", resolvedRel, inputRel)
	}
	if hasInput {
		return inputRel, ""
	}
	if hasResolved {
		return resolvedRel, ""
	}
	if allowRoot {
		return ".", ""
	}
	return "", "target path is required"
}

func policyNormalizeCandidate(raw string, allowRoot bool) (string, string) {
	trimmed := strings.TrimSpace(raw)
	if policyHasForbiddenPrefix(trimmed) {
		return "", fmt.Sprintf("target %q is outside visible workspace scope", raw)
	}
	rel, err := NormalizeVisibleRelPath(trimmed, allowRoot)
	if err != nil {
		return "", err.Error()
	}
	return rel, ""
}

func policyHasForbiddenPrefix(s string) bool {
	lower := strings.ToLower(s)
	return strings.HasPrefix(lower, tools.TargetPrefixFile) ||
		strings.HasPrefix(lower, tools.TargetPrefixWeb) ||
		strings.HasPrefix(lower, tools.TargetPrefixMemory) ||
		strings.HasPrefix(lower, tools.TargetPrefixBlob) ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "memory://") ||
		strings.HasPrefix(lower, "blob://") ||
		strings.HasPrefix(lower, "file://")
}

func policyEvaluateMutatingTarget(g MutationGuard, relPath string, isEdit, isDelete bool) (core.PolicyDecision, error) {
	if writeIsNilGuard(g) {
		return policyDeny("mutation guard is not configured"), nil
	}

	var err error
	if isDelete {
		err = g.CheckDeleteAllowed(relPath)
	} else {
		err = g.CheckTargetAllowed(relPath, isEdit)
	}
	if err == nil {
		return policyAllow(), nil
	}
	if errors.Is(err, guard.ErrReadOnlyTarget) ||
		errors.Is(err, guard.ErrSourceImmutable) ||
		errors.Is(err, workspace.ErrPathEscape) {
		return policyDeny(err.Error()), nil
	}
	// Let non-existent deliverable deletes and content/alias validation errors reach tool Execute
	// so the model receives self-correctable tool results instead of a security BLOCKED verdict.
	if errors.Is(err, workspace.ErrNotFound) || errors.Is(err, guard.ErrValidationFailed) {
		return policyAllow(), nil
	}
	if errors.Is(err, workspace.ErrInvalidPath) {
		return policyDeny(err.Error()), nil
	}
	return core.PolicyDecision{}, err
}
