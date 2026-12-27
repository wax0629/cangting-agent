package agent

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/cangting-agent/internal/workspace/seed"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/core/model"
	"github.com/wax0629/eri/pkg/core/store"
)

const (
	svcStateDBFile         = "state.db"
	svcEriHomeDirName      = ".eri"
	svcEriDirPerm          = 0o700
	svcEventWatchBuffer    = 256
	svcResetPollInterval   = 10 * time.Millisecond
	svcResetResumeTimeout  = 5 * time.Second
	svcMaxSessionRetries   = 4
	svcDiffHookSource      = "cangting_diff_hook"
	svcProjectIDHashPrefix = "cangting-workspace-project:"
)

var (
	// ErrEmptyPrompt indicates a submitted user prompt contains no non-whitespace content.
	ErrEmptyPrompt = errors.New("agent: prompt must not be empty")
	// ErrServiceClosed indicates an operation was invoked after Service.Close.
	ErrServiceClosed = errors.New("agent: service is closed")
)

// SessionStatus reports whether a project's persistent session is idle or executing a Run.
type SessionStatus string

const (
	// SessionStatusIdle indicates no queued or running Run is currently active on the session.
	SessionStatusIdle SessionStatus = "idle"
	// SessionStatusRunning indicates the session has an active queued or running Run.
	SessionStatusRunning SessionStatus = "running"
)

// Config configures the Cangting Agent runtime service.
type Config struct {
	Workspace        *workspace.Manager
	DataDir          string
	GeminiAPIKey     string
	GeminiBaseURL    string
	DeepSeekAPIKey   string
	DeepSeekBaseURL  string
	DefaultModel     string
	FirewallModel    string
	ModelsFile       string
	Providers        map[string]model.Provider
	Models           []model.ModelSpec
	FirewallProvider model.Provider
	FirewallReviewer guard.Reviewer
	WireObservers    []model.WireObserver
	Clock            func() time.Time
	LookupEnv        func(string) (string, bool)
	DisableEnv       bool
	MaxSteps         int
	WorkerCount      int
	PollInterval     time.Duration
}

// PromptRequest describes a user prompt submitted to a project's persistent session.
type PromptRequest struct {
	ProjectID      string              `json:"project_id"`
	Prompt         string              `json:"prompt"`
	IdempotencyKey string              `json:"idempotency_key,omitempty"`
	ThinkingLevel  model.ThinkingLevel `json:"thinking_level,omitempty"`
}

// PromptSubmission reports the accepted inbox event metadata for SubmitPrompt.
type PromptSubmission struct {
	ProjectID    string `json:"project_id"`
	SessionID    string `json:"session_id"`
	EventID      string `json:"event_id"`
	Deduplicated bool   `json:"deduplicated"`
}

// SessionMessageView represents one persisted conversation message for UI hydration.
type SessionMessageView struct {
	ID           string               `json:"id"`
	Seq          int64                `json:"seq"`
	RunID        string               `json:"run_id,omitempty"`
	StepNo       int                  `json:"step_no"`
	Role         model.Role           `json:"role"`
	Content      []model.ContentBlock `json:"content"`
	Model        string               `json:"model,omitempty"`
	StopReason   model.StopReason     `json:"stop_reason,omitempty"`
	ErrorMessage string               `json:"error_message,omitempty"`
	CreatedAt    time.Time            `json:"created_at"`
}

// SessionActionView represents one persisted tool execution trace entry for UI hydration.
type SessionActionView struct {
	ID             string            `json:"id"`
	RunID          string            `json:"run_id"`
	MessageID      string            `json:"message_id"`
	StepNo         int               `json:"step_no"`
	ActionIndex    int               `json:"action_index"`
	ToolUseID      string            `json:"tool_use_id"`
	ToolName       string            `json:"tool_name"`
	ResolvedTarget string            `json:"resolved_target,omitempty"`
	Args           json.RawMessage   `json:"args,omitempty"`
	SideEffect     bool              `json:"side_effect"`
	State          store.ActionState `json:"state"`
	ResultSummary  string            `json:"result_summary,omitempty"`
	ErrorMessage   string            `json:"error_message,omitempty"`
	ResultIsError  bool              `json:"result_is_error,omitempty"`
	ResultMetadata map[string]string `json:"result_metadata,omitempty"`
	StartedAt      *time.Time        `json:"started_at,omitempty"`
	FinishedAt     *time.Time        `json:"finished_at,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
}

// SessionRunView summarizes a Run executed inside a project's persistent session.
type SessionRunView struct {
	ID           string           `json:"id"`
	Status       store.RunStatus  `json:"status"`
	CurrentStep  int              `json:"current_step"`
	StopReason   model.StopReason `json:"stop_reason,omitempty"`
	ErrorMessage string           `json:"error_message,omitempty"`
	CreatedAt    time.Time        `json:"created_at"`
	FinishedAt   *time.Time       `json:"finished_at,omitempty"`
}

// ProjectSessionView aggregates a project's persistent session metadata, run status, messages, and tool actions.
type ProjectSessionView struct {
	ProjectID   string               `json:"project_id"`
	SessionID   string               `json:"session_id"`
	ActiveModel string               `json:"active_model"`
	Status      SessionStatus        `json:"status"`
	ActiveRunID string               `json:"active_run_id,omitempty"`
	Messages    []SessionMessageView `json:"messages"`
	Actions     []SessionActionView  `json:"actions"`
	Runs        []SessionRunView     `json:"runs"`
}

type svcRunSnapshot struct {
	projectID             string
	before                workspace.ProjectSnapshot
	resetGen              uint64
	finalizedBeforeRunEnd bool
}

type svcDiffTracker struct {
	mgr *workspace.Manager
	now func() time.Time

	mu        sync.Mutex
	resetting bool
	resetGen  uint64
	snapshots map[string]*svcRunSnapshot
}

type svcDiffLoopHook struct {
	tracker *svcDiffTracker
}

type svcSessionUpdatedPayload struct {
	Action          string              `json:"action"`
	SessionID       string              `json:"session_id"`
	ProjectID       string              `json:"project_id"`
	ParentSessionID string              `json:"parent_session_id"`
	ForkedUpToSeq   int64               `json:"forked_up_to_seq"`
	Title           string              `json:"title"`
	ActiveModel     string              `json:"active_model"`
	ThinkingLevel   model.ThinkingLevel `json:"thinking_level"`
	Paused          bool                `json:"paused"`
	ArchivedAt      *time.Time          `json:"archived_at"`
	Version         int64               `json:"version"`
	UpdatedAt       time.Time           `json:"updated_at"`
}

// Service owns the Cangting Eri runtime, controlled workspace toolset, dual-model registry,
// persistent 1-project-to-1-session lifecycle, automatic non-empty ProjectDiff tracking, and global Reset.
type Service struct {
	mgr           *workspace.Manager
	guard         *guard.Guard
	reviewer      guard.Reviewer
	store         *store.Store
	rt            *core.Runtime
	eriHomeDir    string
	now           func() time.Time
	defaultModel  string
	firewallModel string
	modelInfos    []ModelInfo

	diffTracker *svcDiffTracker

	resetMu            sync.RWMutex
	sessionMu          sync.Mutex
	sessionProjMu      sync.RWMutex
	sessionProjs       map[string]string
	clearStoreTablesFn func(context.Context) error

	watchCtx    context.Context
	watchCancel context.CancelFunc
	watchWG     sync.WaitGroup

	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

// NewService constructs and wires the complete Cangting Eri runtime without starting scheduler workers yet.
func NewService(ctx context.Context, cfg Config) (*Service, error) {
	ctx = svcNormalizeContext(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	mgr := cfg.Workspace
	if mgr == nil {
		var err error
		mgr, err = workspace.New(cfg.DataDir)
		if err != nil {
			return nil, fmt.Errorf("agent: open workspace: %w", err)
		}
	}
	dataDir := mgr.DataDir()

	nowFn := cfg.Clock
	if nowFn == nil {
		nowFn = time.Now
	}

	assembled, err := mdlAssembleModels(cfg, dataDir)
	if err != nil {
		return nil, err
	}

	var guardOpts []guard.Option
	if cfg.Clock != nil {
		guardOpts = append(guardOpts, guard.WithClock(cfg.Clock))
	}
	g, err := guard.New(mgr, assembled.reviewer, guardOpts...)
	if err != nil {
		return nil, fmt.Errorf("agent: init guard: %w", err)
	}

	readTools, err := NewReadOnlyTools(mgr)
	if err != nil {
		return nil, err
	}
	mutTools, err := NewMutatingTools(mgr, g)
	if err != nil {
		return nil, err
	}
	allTools := make([]core.Tool, 0, len(readTools)+len(mutTools))
	allTools = append(allTools, readTools...)
	allTools = append(allTools, mutTools...)

	var svc *Service
	policyHook := NewScopedGuardPolicyHook(g, func(ctx context.Context, sessionID string) (string, bool) {
		if svc == nil {
			return "", false
		}
		return svc.ResolveSessionProjectID(ctx, sessionID)
	})
	contextHook, err := NewWorkspaceContextHook(mgr)
	if err != nil {
		return nil, err
	}

	eriHomeDir := filepath.Join(dataDir, svcEriHomeDirName)
	if err := os.MkdirAll(eriHomeDir, svcEriDirPerm); err != nil {
		return nil, fmt.Errorf("agent: create eri home dir: %w", err)
	}

	var (
		st      *store.Store
		rt      *core.Runtime
		sub     *core.Subscription
		success bool
	)
	defer func() {
		if success {
			return
		}
		if sub != nil {
			_ = sub.Close()
		}
		if rt != nil {
			_ = rt.Close()
		}
		if st != nil {
			_ = st.Close()
		}
	}()

	st, err = store.Open(filepath.Join(dataDir, svcStateDBFile))
	if err != nil {
		return nil, fmt.Errorf("agent: open state store: %w", err)
	}

	rtModels, err := model.OpenModelRegistry(filepath.Join(eriHomeDir, mdlModelsFileName))
	if err != nil {
		return nil, fmt.Errorf("agent: open runtime model registry: %w", err)
	}
	if err := rtModels.SaveConfig(assembled.modelsConfig); err != nil {
		return nil, fmt.Errorf("agent: sync runtime model registry: %w", err)
	}

	rtAuth, err := model.OpenAuthStore(filepath.Join(eriHomeDir, "auth.json"))
	if err != nil {
		return nil, fmt.Errorf("agent: open runtime auth store: %w", err)
	}

	tracker := &svcDiffTracker{
		mgr:       mgr,
		now:       nowFn,
		snapshots: make(map[string]*svcRunSnapshot),
	}
	diffHook := &svcDiffLoopHook{tracker: tracker}

	rtOpts := []core.Option{
		core.WithHome(eriHomeDir),
		core.WithStore(st),
		core.WithModelRegistry(rtModels),
		core.WithAuthStore(rtAuth),
		core.WithTools(allTools...),
		core.WithDefaultToolProfile(core.ToolProfileFull),
		core.WithPolicyHooks(policyHook),
		core.WithContextHooks(contextHook),
		core.WithSystemPrompt(BuildSystemPrompt()),
		core.WithLoopHooks(diffHook),
	}
	if assembled.defaultModel != "" {
		rtOpts = append(rtOpts, core.WithDefaultModel(assembled.defaultModel))
	}
	for key, prov := range assembled.providers {
		rtOpts = append(rtOpts, core.WithProvider(key, prov))
	}
	if len(cfg.WireObservers) > 0 {
		rtOpts = append(rtOpts, core.WithWireObservers(cfg.WireObservers...))
	}
	if cfg.MaxSteps > 0 {
		rtOpts = append(rtOpts, core.WithMaxSteps(cfg.MaxSteps))
	}
	if cfg.WorkerCount > 0 {
		rtOpts = append(rtOpts, core.WithWorkerCount(cfg.WorkerCount))
	}
	if cfg.PollInterval > 0 {
		rtOpts = append(rtOpts, core.WithPollInterval(cfg.PollInterval))
	}

	rt, err = core.New(rtOpts...)
	if err != nil {
		return nil, fmt.Errorf("agent: init eri runtime: %w", err)
	}

	watchCtx, watchCancel := context.WithCancel(context.Background())
	sub, err = rt.Events().Subscribe(watchCtx, core.SubscribeOptions{
		BufferSize: svcEventWatchBuffer,
	})
	if err != nil {
		watchCancel()
		return nil, fmt.Errorf("agent: subscribe run events: %w", err)
	}

	svc = &Service{
		mgr:           mgr,
		guard:         g,
		reviewer:      assembled.reviewer,
		store:         st,
		rt:            rt,
		eriHomeDir:    eriHomeDir,
		now:           nowFn,
		defaultModel:  assembled.defaultModel,
		firewallModel: assembled.firewallModel,
		modelInfos:    assembled.modelInfos,
		diffTracker:   tracker,
		sessionProjs:  make(map[string]string),
		watchCtx:      watchCtx,
		watchCancel:   watchCancel,
	}

	svc.watchWG.Add(1)
	go svc.svcWatchRunFinished(sub)

	success = true
	return svc, nil
}

// Start idempotently starts the underlying Eri scheduler worker pool.
func (s *Service) Start(ctx context.Context) error {
	if s == nil || s.closed.Load() {
		return ErrServiceClosed
	}
	return s.rt.Start(svcNormalizeContext(ctx))
}

// Close idempotently shuts down the Eri runtime, stops background diff watchers, and closes SQLite.
func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		// Serialize closing with any in-flight Reset or API read-lock section before shutting down.
		s.resetMu.Lock()
		s.closed.Store(true)
		s.resetMu.Unlock()

		var errs []error
		if s.rt != nil {
			if err := s.rt.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		if s.watchCancel != nil {
			s.watchCancel()
		}
		s.watchWG.Wait()
		if s.store != nil {
			if err := s.store.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		s.closeErr = errors.Join(errs...)
	})
	return s.closeErr
}

// Workspace returns the bound workspace.Manager.
func (s *Service) Workspace() *workspace.Manager {
	if s == nil {
		return nil
	}
	return s.mgr
}

// Guard returns the deterministic write/edit/delete guard wired into this service.
func (s *Service) Guard() *guard.Guard {
	if s == nil {
		return nil
	}
	return s.guard
}

// Reviewer returns the context-isolated outbound firewall reviewer (nil when no model provider is configured).
func (s *Service) Reviewer() guard.Reviewer {
	if s == nil {
		return nil
	}
	return s.reviewer
}

// Events returns the single-connection Eri EventBus for SSE fan-out.
func (s *Service) Events() *core.EventBus {
	if s == nil || s.rt == nil {
		return nil
	}
	return s.rt.Events()
}

// Runtime returns the underlying Eri Runtime instance.
func (s *Service) Runtime() *core.Runtime {
	if s == nil {
		return nil
	}
	return s.rt
}

// DefaultModel returns the canonical default model reference, or empty when no provider is configured.
func (s *Service) DefaultModel() string {
	if s == nil {
		return ""
	}
	return s.defaultModel
}

// FirewallModel returns the canonical model reference used by the isolated firewall reviewer.
func (s *Service) FirewallModel() string {
	if s == nil {
		return ""
	}
	return s.firewallModel
}

// ListModels returns a defensive copy of all registered non-sensitive selectable models.
func (s *Service) ListModels() []ModelInfo {
	if s == nil || len(s.modelInfos) == 0 {
		return []ModelInfo{}
	}
	return slices.Clone(s.modelInfos)
}

// ResolveSessionProjectID resolves the Cangting workspace project ID bound to sessionID.
func (s *Service) ResolveSessionProjectID(ctx context.Context, sessionID string) (string, bool) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return "", false
	}
	s.sessionProjMu.RLock()
	if projID, ok := s.sessionProjs[sessionID]; ok && projID != "" {
		s.sessionProjMu.RUnlock()
		return projID, true
	}
	s.sessionProjMu.RUnlock()

	if s.closed.Load() || s.store == nil {
		return "", false
	}
	sess, err := s.store.GetSession(svcNormalizeContext(ctx), sessionID)
	if err != nil {
		return "", false
	}
	projID := ResolveWorkspaceProjectID(sess)
	if projID == "" {
		return "", false
	}
	s.svcRememberSessionProject(sess.ID, projID)
	return projID, true
}

// EnsureProjectSession verifies projectID exists on disk and idempotently returns its unique persistent Eri session.
func (s *Service) EnsureProjectSession(ctx context.Context, projectID string) (store.Session, error) {
	ctx = svcNormalizeContext(ctx)
	if err := s.svcCheckOpen(ctx); err != nil {
		return store.Session{}, err
	}
	s.resetMu.RLock()
	defer s.resetMu.RUnlock()
	if err := s.svcCheckOpen(ctx); err != nil {
		return store.Session{}, err
	}
	return s.svcEnsureProjectSessionLocked(ctx, projectID)
}

// SetProjectModel validates modelRef against Runtime.Models and available providers, then updates the project's ActiveModel.
func (s *Service) SetProjectModel(ctx context.Context, projectID, modelRef string) (store.Session, error) {
	ctx = svcNormalizeContext(ctx)
	if err := s.svcCheckOpen(ctx); err != nil {
		return store.Session{}, err
	}
	s.resetMu.RLock()
	defer s.resetMu.RUnlock()
	if err := s.svcCheckOpen(ctx); err != nil {
		return store.Session{}, err
	}

	canonicalRef, err := s.svcValidateModelRef(modelRef)
	if err != nil {
		return store.Session{}, err
	}

	sess, err := s.svcEnsureProjectSessionLocked(ctx, projectID)
	if err != nil {
		return store.Session{}, err
	}
	if sess.ActiveModel == canonicalRef {
		return sess, nil
	}

	updated, err := s.svcUpdateSessionModel(ctx, sess, canonicalRef)
	if err != nil {
		return store.Session{}, err
	}
	return updated, nil
}

// SubmitPrompt enqueues a user message onto the project's persistent session for asynchronous Run execution.
func (s *Service) SubmitPrompt(ctx context.Context, req PromptRequest) (PromptSubmission, error) {
	ctx = svcNormalizeContext(ctx)
	if err := s.svcCheckOpen(ctx); err != nil {
		return PromptSubmission{}, err
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return PromptSubmission{}, ErrEmptyPrompt
	}

	s.resetMu.RLock()
	defer s.resetMu.RUnlock()
	if err := s.svcCheckOpen(ctx); err != nil {
		return PromptSubmission{}, err
	}

	sess, err := s.svcEnsureProjectSessionLocked(ctx, req.ProjectID)
	if err != nil {
		return PromptSubmission{}, err
	}

	effectiveModel := cmp.Or(strings.TrimSpace(sess.ActiveModel), s.defaultModel)
	if effectiveModel == "" {
		return PromptSubmission{}, fmt.Errorf("%w: no model provider configured", ErrModelUnavailable)
	}
	if _, _, err := s.rt.ResolveProvider(effectiveModel); err != nil {
		return PromptSubmission{}, fmt.Errorf("%w: %s: %w", ErrModelUnavailable, effectiveModel, err)
	}

	idemKey := strings.TrimSpace(req.IdempotencyKey)
	if idemKey == "" {
		idemKey = "prompt:" + store.NewEventID()
	}

	thinkingLevel := cmp.Or(req.ThinkingLevel, sess.ThinkingLevel, model.ThinkingLevelMedium)

	ev, inserted, err := s.rt.SendUserMessage(ctx, core.SendUserMessageRequest{
		IdempotencyKey: idemKey,
		SessionID:      sess.ID,
		Text:           req.Prompt,
		ThinkingLevel:  thinkingLevel,
	})
	if err != nil {
		return PromptSubmission{}, err
	}

	return PromptSubmission{
		ProjectID:    ResolveWorkspaceProjectID(sess),
		SessionID:    sess.ID,
		EventID:      ev.ID,
		Deduplicated: !inserted,
	}, nil
}

// AbortProject cancels any currently active Run belonging to projectID.
func (s *Service) AbortProject(ctx context.Context, projectID string) (bool, error) {
	ctx = svcNormalizeContext(ctx)
	if err := s.svcCheckOpen(ctx); err != nil {
		return false, err
	}
	s.resetMu.RLock()
	defer s.resetMu.RUnlock()
	if err := s.svcCheckOpen(ctx); err != nil {
		return false, err
	}

	proj, err := s.mgr.ReadProject(projectID)
	if err != nil {
		return false, err
	}

	sessions, err := s.store.ListSessions(ctx, store.ListSessionsFilter{
		ProjectID: svcStoreProjectID(proj.ID),
	})
	if err != nil {
		return false, err
	}
	if len(sessions) == 0 {
		return false, nil
	}

	aborted := false
	for _, sess := range sessions {
		ok, err := s.rt.AbortSession(ctx, sess.ID)
		if err != nil {
			return aborted, err
		}
		if ok {
			aborted = true
		}
		pending, err := s.store.ListPendingEvents(ctx, sess.ID)
		if err != nil {
			return aborted, err
		}
		for _, ev := range pending {
			_, canceled, err := s.rt.CancelInboxEvent(ctx, ev.ID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrInvalidTransition) {
					continue
				}
				return aborted, err
			}
			if canceled {
				aborted = true
			}
		}
	}
	return aborted, nil
}

// GetProjectSessionView returns the project's persistent session metadata, run status, ordered messages, and tool trace.
func (s *Service) GetProjectSessionView(ctx context.Context, projectID string) (ProjectSessionView, error) {
	ctx = svcNormalizeContext(ctx)
	if err := s.svcCheckOpen(ctx); err != nil {
		return ProjectSessionView{}, err
	}
	s.resetMu.RLock()
	defer s.resetMu.RUnlock()
	if err := s.svcCheckOpen(ctx); err != nil {
		return ProjectSessionView{}, err
	}

	sess, err := s.svcEnsureProjectSessionLocked(ctx, projectID)
	if err != nil {
		return ProjectSessionView{}, err
	}

	msgs, err := s.store.ListMessages(ctx, sess.ID)
	if err != nil {
		return ProjectSessionView{}, err
	}
	runs, err := s.store.ListRuns(ctx, sess.ID)
	if err != nil {
		return ProjectSessionView{}, err
	}
	pendingEvents, err := s.store.ListPendingEvents(ctx, sess.ID)
	if err != nil {
		return ProjectSessionView{}, err
	}

	slices.SortFunc(runs, func(a, b store.Run) int {
		if cmpTime := a.CreatedAt.Compare(b.CreatedAt); cmpTime != 0 {
			return cmpTime
		}
		return strings.Compare(a.ID, b.ID)
	})

	msgViews := make([]SessionMessageView, 0, len(msgs))
	for _, m := range msgs {
		blocks := make([]model.ContentBlock, len(m.Content))
		for i, blk := range m.Content {
			blocks[i] = blk.Clone()
		}
		msgViews = append(msgViews, SessionMessageView{
			ID:           m.ID,
			Seq:          m.Seq,
			RunID:        m.RunID,
			StepNo:       m.StepNo,
			Role:         m.Role,
			Content:      blocks,
			Model:        m.Model,
			StopReason:   m.StopReason,
			ErrorMessage: m.ErrorMessage,
			CreatedAt:    m.CreatedAt.UTC(),
		})
	}

	runViews := make([]SessionRunView, 0, len(runs))
	actionViews := make([]SessionActionView, 0)
	for _, run := range runs {
		runViews = append(runViews, SessionRunView{
			ID:           run.ID,
			Status:       run.Status,
			CurrentStep:  run.CurrentStep,
			StopReason:   run.StopReason,
			ErrorMessage: run.ErrorMessage,
			CreatedAt:    run.CreatedAt.UTC(),
			FinishedAt:   svcCloneTimePtr(run.FinishedAt),
		})

		actions, err := s.store.ListActionsByRun(ctx, run.ID)
		if err != nil {
			return ProjectSessionView{}, err
		}
		for _, act := range actions {
			actionViews = append(actionViews, SessionActionView{
				ID:             act.ID,
				RunID:          act.RunID,
				MessageID:      act.MessageID,
				StepNo:         act.StepNo,
				ActionIndex:    act.ActionIndex,
				ToolUseID:      act.ToolUseID,
				ToolName:       act.ToolName,
				ResolvedTarget: act.ResolvedTarget,
				Args:           bytes.Clone(act.ArgsJSON),
				SideEffect:     act.SideEffect,
				State:          act.State,
				ResultSummary:  act.ResultSummary,
				ErrorMessage:   act.ErrorMessage,
				ResultIsError:  act.ResultIsError,
				ResultMetadata: svcCloneStringMap(act.ResultMetadata),
				StartedAt:      svcCloneTimePtr(act.StartedAt),
				FinishedAt:     svcCloneTimePtr(act.FinishedAt),
				CreatedAt:      act.CreatedAt.UTC(),
			})
		}
	}

	status := SessionStatusIdle
	activeRunID := ""
	for i := len(runs) - 1; i >= 0; i-- {
		if !runs[i].Status.IsTerminal() {
			status = SessionStatusRunning
			activeRunID = runs[i].ID
			if runs[i].Status == store.RunStatusRunning {
				break
			}
		}
	}
	if status == SessionStatusIdle && len(pendingEvents) > 0 {
		status = SessionStatusRunning
	}

	activeModel := cmp.Or(strings.TrimSpace(sess.ActiveModel), s.defaultModel)
	if activeModel != "" {
		if _, err := s.svcValidateModelRef(activeModel); err != nil {
			activeModel = s.defaultModel
		}
	}

	return ProjectSessionView{
		ProjectID:   ResolveWorkspaceProjectID(sess),
		SessionID:   sess.ID,
		ActiveModel: activeModel,
		Status:      status,
		ActiveRunID: activeRunID,
		Messages:    msgViews,
		Actions:     actionViews,
		Runs:        runViews,
	}, nil
}

// Reset atomically aborts all active Runs, waits for them to settle, restores factory seed files,
// and wipes all persisted Eri sessions, messages, actions, runs, projects, and inbox events.
func (s *Service) Reset(ctx context.Context) error {
	ctx = svcNormalizeContext(ctx)
	if err := s.svcCheckOpen(ctx); err != nil {
		return err
	}

	s.resetMu.Lock()
	defer s.resetMu.Unlock()
	if err := s.svcCheckOpen(ctx); err != nil {
		return err
	}

	s.diffTracker.svcBeginReset()
	defer s.diffTracker.svcEndReset()

	var pausedSessionIDs []string
	cleared := false
	defer func() {
		if cleared || len(pausedSessionIDs) == 0 {
			return
		}
		// Roll back paused sessions when Reset fails or times out before wiping SQLite so they never freeze permanently.
		resumeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), svcResetResumeTimeout)
		defer cancel()
		for _, sid := range pausedSessionIDs {
			_, _ = s.rt.ResumeSession(resumeCtx, sid)
		}
	}()

	var err error
	pausedSessionIDs, err = s.svcAbortAndDrainAllRuns(ctx)
	if err != nil {
		return err
	}

	// Stage and activate factory seed assets (keeping pre-reset backup intact) before clearing SQLite.
	// If activation fails, SQLite is untouched; if SQLite clearing fails, defer staged.Abort() restores
	// the backed-up workspace directories so files and session history never split.
	staged, err := seed.StageReset(s.mgr.DataDir())
	if err != nil {
		return fmt.Errorf("agent: stage workspace seed: %w", err)
	}
	defer staged.Abort()

	if err := staged.Activate(); err != nil {
		return fmt.Errorf("agent: activate workspace seed: %w", err)
	}

	clearFn := s.svcClearStoreTables
	if s.clearStoreTablesFn != nil {
		clearFn = s.clearStoreTablesFn
	}
	if err := clearFn(ctx); err != nil {
		return fmt.Errorf("agent: clear runtime store: %w", err)
	}
	cleared = true

	_ = os.RemoveAll(filepath.Join(s.eriHomeDir, "blobs"))

	s.sessionProjMu.Lock()
	clear(s.sessionProjs)
	s.sessionProjMu.Unlock()

	staged.Finalize()

	return nil
}

func (s *Service) svcCheckOpen(ctx context.Context) error {
	if s == nil || s.closed.Load() {
		return ErrServiceClosed
	}
	return ctx.Err()
}

func (s *Service) svcEnsureProjectSessionLocked(ctx context.Context, projectID string) (store.Session, error) {
	proj, err := s.mgr.ReadProject(projectID)
	if err != nil {
		return store.Session{}, err
	}

	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()

	storeProjID := svcStoreProjectID(proj.ID)
	projTitle := cmp.Or(strings.TrimSpace(proj.Name), proj.ID)
	metaJSON, err := json.Marshal(map[string]string{
		SessionMetadataKeyWorkspaceProjectID: proj.ID,
	})
	if err != nil {
		return store.Session{}, fmt.Errorf("agent: marshal session metadata: %w", err)
	}

	if _, err := s.store.GetProject(ctx, storeProjID); err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			return store.Session{}, err
		}
		_, createErr := s.store.CreateProject(ctx, store.Project{
			ID:       storeProjID,
			Name:     projTitle,
			RepoRef:  proj.ID,
			Metadata: metaJSON,
		})
		if createErr != nil && !errors.Is(createErr, store.ErrConflict) {
			return store.Session{}, createErr
		}
	}

	sessions, err := s.store.ListSessions(ctx, store.ListSessionsFilter{
		ProjectID: storeProjID,
	})
	if err != nil {
		return store.Session{}, err
	}
	if len(sessions) > 0 {
		slices.SortFunc(sessions, func(a, b store.Session) int {
			if cmpTime := a.CreatedAt.Compare(b.CreatedAt); cmpTime != 0 {
				return cmpTime
			}
			return strings.Compare(a.ID, b.ID)
		})
		sess := sessions[0]
		if sess.Paused {
			if resumed, rerr := s.rt.ResumeSession(ctx, sess.ID); rerr == nil {
				sess = resumed
			}
		}
		if s.defaultModel != "" {
			if strings.TrimSpace(sess.ActiveModel) == "" {
				if updated, uerr := s.svcUpdateSessionModel(ctx, sess, s.defaultModel); uerr == nil {
					sess = updated
				}
			} else if _, verr := s.svcValidateModelRef(sess.ActiveModel); verr != nil {
				if updated, uerr := s.svcUpdateSessionModel(ctx, sess, s.defaultModel); uerr == nil {
					sess = updated
				}
			}
		}
		s.svcRememberSessionProject(sess.ID, proj.ID)
		return sess, nil
	}

	created, err := s.store.CreateSession(ctx, store.Session{
		ProjectID:     storeProjID,
		Title:         projTitle,
		ActiveModel:   s.defaultModel,
		ThinkingLevel: model.ThinkingLevelMedium,
		Metadata:      metaJSON,
	})
	if err != nil {
		return store.Session{}, err
	}
	s.svcRememberSessionProject(created.ID, proj.ID)
	return created, nil
}

func (s *Service) svcUpdateSessionModel(ctx context.Context, sess store.Session, canonicalRef string) (store.Session, error) {
	if sess.ActiveModel == canonicalRef {
		return sess, nil
	}

	var (
		updated store.Session
		err     error
	)
	for attempt := range svcMaxSessionRetries {
		sess.ActiveModel = canonicalRef
		updated, err = s.store.UpdateSession(ctx, sess)
		if err == nil {
			break
		}
		if !errors.Is(err, store.ErrConflict) || attempt+1 >= svcMaxSessionRetries {
			return store.Session{}, err
		}
		sess, err = s.store.GetSession(ctx, sess.ID)
		if err != nil {
			return store.Session{}, err
		}
		if sess.ActiveModel == canonicalRef {
			return sess, nil
		}
	}

	s.svcPublishSessionUpdated("model_changed", updated)
	return updated, nil
}

func (s *Service) svcValidateModelRef(raw string) (string, error) {
	ref := strings.TrimSpace(raw)
	if ref == "" {
		return "", fmt.Errorf("%w: model reference is required", ErrInvalidModel)
	}
	spec, err := s.rt.Models().Resolve(ref)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrInvalidModel, ref)
	}
	canonicalRef := model.FormatModelRef(spec.Provider, spec.Model)
	if _, _, err := s.rt.ResolveProvider(canonicalRef); err != nil {
		return "", fmt.Errorf("%w: %s: %w", ErrInvalidModel, canonicalRef, err)
	}
	return canonicalRef, nil
}

func (s *Service) svcRememberSessionProject(sessionID, projectID string) {
	if sessionID == "" || projectID == "" {
		return
	}
	s.sessionProjMu.Lock()
	s.sessionProjs[sessionID] = projectID
	s.sessionProjMu.Unlock()
}

func (s *Service) svcPublishSessionUpdated(action string, sess store.Session) {
	if s == nil || s.rt == nil || s.rt.Events() == nil {
		return
	}
	payload, err := json.Marshal(svcSessionUpdatedPayload{
		Action:          action,
		SessionID:       sess.ID,
		ProjectID:       sess.ProjectID,
		ParentSessionID: sess.ParentSessionID,
		ForkedUpToSeq:   sess.ForkedUpToSeq,
		Title:           sess.Title,
		ActiveModel:     sess.ActiveModel,
		ThinkingLevel:   sess.ThinkingLevel,
		Paused:          sess.Paused,
		ArchivedAt:      svcCloneTimePtr(sess.ArchivedAt),
		Version:         sess.Version,
		UpdatedAt:       sess.UpdatedAt.UTC(),
	})
	if err != nil {
		return
	}
	_, _ = s.rt.Events().Publish(core.Event{
		Type:      core.EventSessionUpdated,
		SessionID: sess.ID,
		Data:      payload,
	})
}

func (s *Service) svcAbortAndDrainAllRuns(ctx context.Context) ([]string, error) {
	sessions, err := s.store.ListSessions(ctx, store.ListSessionsFilter{IncludeArchived: true})
	if err != nil {
		return nil, err
	}

	pausedIDs := make([]string, 0, len(sessions))
	// Pause sessions first, then abort active runs before canceling queued inbox events to avoid claim races.
	for _, sess := range sessions {
		if !sess.Paused {
			if _, err := s.rt.PauseSession(ctx, sess.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
				return pausedIDs, err
			}
			pausedIDs = append(pausedIDs, sess.ID)
		}
		if _, err := s.rt.AbortSession(ctx, sess.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return pausedIDs, err
		}
		pending, err := s.store.ListPendingEvents(ctx, sess.ID)
		if err != nil {
			return pausedIDs, err
		}
		for _, ev := range pending {
			if _, _, err := s.rt.CancelInboxEvent(ctx, ev.ID); err != nil {
				if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrInvalidTransition) {
					continue
				}
				return pausedIDs, err
			}
		}
	}

	ticker := time.NewTicker(svcResetPollInterval)
	defer ticker.Stop()

	for {
		activeRuns, err := s.store.ListActiveRuns(ctx)
		if err != nil {
			return pausedIDs, err
		}
		if len(activeRuns) == 0 {
			return pausedIDs, nil
		}
		for _, run := range activeRuns {
			_, _ = s.rt.AbortRun(ctx, run.ID)
			_, _ = s.rt.AbortSession(ctx, run.SessionID)
		}
		select {
		case <-ctx.Done():
			return pausedIDs, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (s *Service) svcClearStoreTables(ctx context.Context) error {
	return s.store.WithTx(ctx, func(tx *sql.Tx) error {
		for _, stmt := range []string{
			`DELETE FROM event_inbox`,
			`DELETE FROM actions`,
			`DELETE FROM messages`,
			`DELETE FROM runs`,
			`DELETE FROM sessions`,
			`DELETE FROM projects`,
		} {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) svcWatchRunFinished(initialSub *core.Subscription) {
	defer s.watchWG.Done()
	sub := initialSub
	for {
		for ev := range sub.Events() {
			if ev.Type == core.EventRunFinished && ev.RunID != "" {
				s.diffTracker.svcHandleRunFinished(ev.RunID)
			}
		}
		_ = sub.Close()
		if s.watchCtx.Err() != nil || s.closed.Load() || s.rt.IsClosed() {
			return
		}
		nextSub, err := s.rt.Events().Subscribe(s.watchCtx, core.SubscribeOptions{
			BufferSize: svcEventWatchBuffer,
		})
		if err != nil {
			s.svcSweepFinishedSnapshots()
			return
		}
		sub = nextSub
		// Sweep after re-subscribing so runs that finished during eviction are finalized without missing new ones.
		s.svcSweepFinishedSnapshots()
	}
}

func (s *Service) svcSweepFinishedSnapshots() {
	runIDs := s.diffTracker.svcTrackedRunIDs()
	if len(runIDs) == 0 {
		return
	}
	ctx := context.Background()
	for _, runID := range runIDs {
		run, err := s.store.GetRun(ctx, runID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && run.Status.IsTerminal()) {
			s.diffTracker.svcHandleRunFinished(runID)
		}
	}
}

func (h *svcDiffLoopHook) BeforeStep(ctx context.Context, info core.StepHookContext) (core.LoopDecision, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return core.LoopDecision{}, err
		}
	}
	projectID := ResolveWorkspaceProjectID(info.Session)
	if projectID == "" || info.Run.ID == "" {
		return core.ProceedDecision().WithSource(svcDiffHookSource), nil
	}
	if info.StepNo > 1 {
		h.tracker.svcMarkStepEntered(info.Run.ID)
	}
	if err := h.tracker.svcCaptureBefore(info.Run.ID, projectID); err != nil {
		if !errors.Is(err, workspace.ErrNotFound) {
			return core.LoopDecision{}, err
		}
	}
	return core.ProceedDecision().WithSource(svcDiffHookSource), nil
}

func (h *svcDiffLoopHook) BeforeRunEnd(ctx context.Context, info core.RunEndHookContext) (core.LoopDecision, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return core.LoopDecision{}, err
		}
	}
	if info.Run.ID != "" {
		if err := h.tracker.svcFinalizeBeforeRunEnd(info.Run.ID); err != nil {
			if !errors.Is(err, workspace.ErrNotFound) {
				return core.LoopDecision{}, err
			}
		}
	}
	return core.ProceedDecision().WithSource(svcDiffHookSource), nil
}

func (t *svcDiffTracker) svcBeginReset() {
	t.mu.Lock()
	t.resetting = true
	t.resetGen++
	clear(t.snapshots)
	t.mu.Unlock()
}

func (t *svcDiffTracker) svcEndReset() {
	t.mu.Lock()
	clear(t.snapshots)
	t.resetting = false
	t.mu.Unlock()
}

func (t *svcDiffTracker) svcCaptureBefore(runID, projectID string) error {
	t.mu.Lock()
	if t.resetting {
		t.mu.Unlock()
		return nil
	}
	if _, exists := t.snapshots[runID]; exists {
		t.mu.Unlock()
		return nil
	}
	gen := t.resetGen
	t.mu.Unlock()

	snap, err := t.mgr.SnapshotProject(projectID)
	if err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.resetting || t.resetGen != gen {
		return nil
	}
	if _, exists := t.snapshots[runID]; !exists {
		t.snapshots[runID] = &svcRunSnapshot{
			projectID: projectID,
			before:    snap,
			resetGen:  gen,
		}
	}
	return nil
}

func (t *svcDiffTracker) svcMarkStepEntered(runID string) {
	t.mu.Lock()
	if entry, ok := t.snapshots[runID]; ok {
		entry.finalizedBeforeRunEnd = false
	}
	t.mu.Unlock()
}

// svcFinalizeBeforeRunEnd synchronously persists a non-empty ProjectDiff before EventRunFinished is emitted,
// keeping the baseline snapshot alive in case a concurrent steer continues the Run to another step.
func (t *svcDiffTracker) svcFinalizeBeforeRunEnd(runID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.resetting {
		return nil
	}
	entry, ok := t.snapshots[runID]
	if !ok || entry.resetGen != t.resetGen {
		return nil
	}

	after, err := t.mgr.SnapshotProject(entry.projectID)
	if err != nil {
		return err
	}
	diff := workspace.ComputeDiff(entry.before, after, t.now())
	if !svcDiffIsEmpty(diff) {
		if err := t.mgr.SaveLastDiff(entry.projectID, diff); err != nil {
			return err
		}
	}
	entry.finalizedBeforeRunEnd = true
	return nil
}

// svcHandleRunFinished cleans up tracked snapshots and performs fallback diff persistence
// for runs that exited via abort or error without reaching BeforeRunEnd.
func (t *svcDiffTracker) svcHandleRunFinished(runID string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	entry, ok := t.snapshots[runID]
	if !ok {
		return
	}
	delete(t.snapshots, runID)

	if t.resetting || entry.resetGen != t.resetGen || entry.finalizedBeforeRunEnd {
		return
	}
	after, err := t.mgr.SnapshotProject(entry.projectID)
	if err != nil {
		return
	}
	diff := workspace.ComputeDiff(entry.before, after, t.now())
	if !svcDiffIsEmpty(diff) {
		_ = t.mgr.SaveLastDiff(entry.projectID, diff)
	}
}

func svcDiffIsEmpty(d workspace.ProjectDiff) bool {
	return len(d.SourcesChanged) == 0 &&
		len(d.CardUpdatesAdded) == 0 &&
		len(d.PeopleChanged) == 0 &&
		len(d.BoardTransitions) == 0 &&
		len(d.DeliverablesUpdated) == 0 &&
		!d.AgentMDChanged
}

func (t *svcDiffTracker) svcTrackedRunIDs() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.snapshots) == 0 {
		return nil
	}
	ids := make([]string, 0, len(t.snapshots))
	for id := range t.snapshots {
		ids = append(ids, id)
	}
	return ids
}

func svcStoreProjectID(workspaceProjectID string) string {
	sum := sha256.Sum256([]byte(svcProjectIDHashPrefix + workspaceProjectID))
	return store.IDPrefixProject + "_" + hex.EncodeToString(sum[:12])
}

func svcNormalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func svcCloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := t.UTC()
	return &cp
}

func svcCloneStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
