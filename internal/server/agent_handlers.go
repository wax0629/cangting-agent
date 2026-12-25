package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/wax0629/cangting-agent/internal/agent"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/cangting-agent/internal/workspace/seed"
	"github.com/wax0629/eri/pkg/core"
)

const (
	sseContentType        = "text/event-stream; charset=utf-8"
	sseDefaultBufferSize  = 256
	sseKeepAliveFrameText = ": keepalive\n\n"
	resetTimeout          = 30 * time.Second
)

func (s *Server) handleGetModels(w http.ResponseWriter, _ *http.Request) {
	if s.fullAgent == nil {
		writeError(w, http.StatusServiceUnavailable, ErrCodeModelUnavailable, "agent service is not configured")
		return
	}

	models := s.fullAgent.ListModels()
	if models == nil {
		models = []agent.ModelInfo{}
	}

	writeJSON(w, http.StatusOK, ModelsResponse{
		DefaultModel:  s.fullAgent.DefaultModel(),
		FirewallModel: s.fullAgent.FirewallModel(),
		Models:        models,
	})
}

func (s *Server) handlePutProjectSessionModel(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var req PutSessionModelRequest
	if err := decodeStrictJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	if err := validateTextUTF8(req.Model, true); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, "model is required")
		return
	}
	if s.fullAgent == nil {
		writeError(w, http.StatusServiceUnavailable, ErrCodeModelUnavailable, "agent service is not configured")
		return
	}

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		s.mu.RLock()
		err := s.ensureExactProjectExistsLocked(projectID)
		s.mu.RUnlock()
		if err != nil {
			return apiResult{err: err}
		}

		if len(s.fullAgent.ListModels()) == 0 {
			return apiResult{status: http.StatusServiceUnavailable, errCode: ErrCodeModelUnavailable, errMsg: "no model provider configured"}
		}

		sess, err := s.fullAgent.SetProjectModel(r.Context(), projectID, req.Model)
		if err != nil {
			return apiResult{err: err}
		}

		return apiResult{
			status: http.StatusOK,
			payload: PutSessionModelResponse{
				ProjectID:   projectID,
				SessionID:   sess.ID,
				ActiveModel: sess.ActiveModel,
			},
		}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handleSubmitProjectRun(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var req SubmitRunRequest
	if err := decodeStrictJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	if err := validateTextUTF8(req.Prompt, true); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, "prompt must not be empty")
		return
	}
	if req.IdempotencyKey != "" {
		if err := validateTextUTF8(req.IdempotencyKey, false); err != nil {
			writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, "invalid idempotency_key: "+err.Error())
			return
		}
	}
	if req.ThinkingLevel != "" && !req.ThinkingLevel.IsValid() {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, fmt.Sprintf("invalid thinking_level %q", req.ThinkingLevel))
		return
	}
	if s.fullAgent == nil {
		writeError(w, http.StatusServiceUnavailable, ErrCodeModelUnavailable, "agent service is not configured")
		return
	}

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		s.mu.RLock()
		err := s.ensureExactProjectExistsLocked(projectID)
		s.mu.RUnlock()
		if err != nil {
			return apiResult{err: err}
		}

		sub, err := s.fullAgent.SubmitPrompt(r.Context(), agent.PromptRequest{
			ProjectID:      projectID,
			Prompt:         req.Prompt,
			IdempotencyKey: req.IdempotencyKey,
			ThinkingLevel:  req.ThinkingLevel,
		})
		if err != nil {
			return apiResult{err: err}
		}

		return apiResult{status: http.StatusAccepted, payload: sub}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handleAbortProjectRun(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	if err := decodeOptionalStrictJSON(w, r, &struct{}{}); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}
	if s.fullAgent == nil {
		writeError(w, http.StatusServiceUnavailable, ErrCodeModelUnavailable, "agent service is not configured")
		return
	}

	res := func() apiResult {
		s.resetMu.RLock()
		defer s.resetMu.RUnlock()

		s.mu.RLock()
		err := s.ensureExactProjectExistsLocked(projectID)
		s.mu.RUnlock()
		if err != nil {
			return apiResult{err: err}
		}

		aborted, err := s.fullAgent.AbortProject(r.Context(), projectID)
		if err != nil {
			return apiResult{err: err}
		}

		return apiResult{
			status: http.StatusOK,
			payload: AbortProjectRunResponse{
				ProjectID: projectID,
				Aborted:   aborted,
			},
		}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	if err := decodeOptionalStrictJSON(w, r, &struct{}{}); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}

	res := func() apiResult {
		s.resetMu.Lock()
		defer s.resetMu.Unlock()

		var minSeq uint64
		if s.fullAgent != nil {
			// Detach from client disconnect so disk seed reset and SQLite cleanup always complete atomically.
			// Service.Reset drains active runs that may briefly take guard.WorkspaceLock,
			// so s.mu must not be held across fullAgent.Reset.
			resetCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), resetTimeout)
			defer cancel()
			if err := s.fullAgent.Reset(resetCtx); err != nil {
				return apiResult{err: err}
			}
			if bus := s.fullAgent.Events(); bus != nil {
				minSeq = bus.SnapshotSeq()
			}
		} else {
			s.mu.Lock()
			err := seed.Reset(s.mgr.DataDir())
			s.mu.Unlock()
			if err != nil {
				return apiResult{err: err}
			}
		}

		// Advance reset generation and watermark while holding resetMu.Lock so pre-reset
		// SSE cursors and cross-reset manual reviews are invalidated before post-reset traffic begins.
		s.advanceResetState(minSeq)

		s.mu.RLock()
		projects, err := s.mgr.ListProjects()
		s.mu.RUnlock()
		if err != nil {
			return apiResult{err: err}
		}
		if projects == nil {
			projects = []workspace.ProjectSummary{}
		}

		return apiResult{
			status: http.StatusOK,
			payload: ResetResponse{
				Reset:    true,
				Projects: projects,
			},
		}
	}()
	writeAPIResult(w, res)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if s.fullAgent == nil {
		writeError(w, http.StatusServiceUnavailable, ErrCodeModelUnavailable, "agent service is not configured")
		return
	}
	bus := s.fullAgent.Events()
	if bus == nil {
		writeError(w, http.StatusServiceUnavailable, ErrCodeModelUnavailable, "event bus is not available")
		return
	}

	select {
	case <-s.closedCh:
		writeError(w, http.StatusServiceUnavailable, ErrCodeModelUnavailable, "server is shutting down")
		return
	default:
	}

	projectFilter := r.URL.Query().Get("project_id")
	if projectFilter != "" {
		if err := validateProjectIDParam(projectFilter); err != nil {
			writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
			return
		}
	}

	subOpts, err := parseSSESubscribeOptions(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}

	sub, initialEvents, resetMinSeq, resetCh, err := s.openSSESubscription(r.Context(), bus, subOpts)
	if err != nil {
		writeMappedError(w, err)
		return
	}
	defer func() {
		if sub != nil {
			_ = sub.Close()
		}
	}()

	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		writeError(w, http.StatusInternalServerError, ErrCodeInternal, fmt.Sprintf("disable SSE write deadline: %v", err))
		return
	}

	w.Header().Set("Content-Type", sseContentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := flushSSE(rc); err != nil {
		return
	}

	sessionProjectCache := make(map[string]string)
	writeEvent := func(ev core.Event) error {
		env, deliver := s.buildSSEEnvelope(r.Context(), ev, projectFilter, sessionProjectCache)
		if !deliver {
			return nil
		}
		frame, ferr := formatSSEFrame(env)
		if ferr != nil {
			return nil
		}
		//nolint:gosec // G705: SSE frame is JSON-marshaled for text/event-stream, not HTML.
		if _, werr := w.Write(frame); werr != nil {
			return werr
		}
		return flushSSE(rc)
	}

	for _, ev := range initialEvents {
		if ev.Seq > 0 && ev.Seq <= resetMinSeq {
			continue
		}
		if err := writeEvent(ev); err != nil {
			return
		}
	}

	ticker := time.NewTicker(s.sseKeepAlive)
	defer ticker.Stop()

	resubscribeLive := func() bool {
		if sub != nil {
			_ = sub.Close()
			sub = nil
		}
		if r.Context().Err() != nil {
			return false
		}
		select {
		case <-s.closedCh:
			return false
		default:
		}
		nextSub, serr := bus.Subscribe(r.Context(), core.SubscribeOptions{
			BufferSize: sseDefaultBufferSize,
		})
		if serr != nil {
			return false
		}
		sub = nextSub
		return true
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.closedCh:
			return
		case <-resetCh:
			_, resetMinSeq, resetCh = s.resetState()
			clear(sessionProjectCache)
			if !resubscribeLive() {
				return
			}
			cursor := bus.SnapshotCursor()
			resyncEv := s.newResyncEvent(cursor, 0, "")
			if err := writeEvent(resyncEv); err != nil {
				return
			}
		case ev, ok := <-sub.Events():
			if !ok {
				if !resubscribeLive() {
					return
				}
				continue
			}
			if ev.Type == core.EventResyncRequired {
				if err := writeEvent(ev); err != nil {
					return
				}
				if !resubscribeLive() {
					return
				}
				continue
			}
			if ev.Seq > 0 {
				_, latestMinSeq, _ := s.resetState()
				if latestMinSeq > resetMinSeq {
					resetMinSeq = latestMinSeq
				}
				if ev.Seq <= resetMinSeq {
					continue
				}
			}
			if err := writeEvent(ev); err != nil {
				return
			}
		case <-ticker.C:
			if _, err := w.Write([]byte(sseKeepAliveFrameText)); err != nil {
				return
			}
			if err := flushSSE(rc); err != nil {
				return
			}
		}
	}
}

// openSSESubscription attaches a live EventBus subscription before response headers are sent,
// ensuring expired/reset cursors emit resync_required without dropping subsequent live events.
func (s *Server) openSSESubscription(
	ctx context.Context,
	bus *core.EventBus,
	opts core.SubscribeOptions,
) (*core.Subscription, []core.Event, uint64, <-chan struct{}, error) {
	resetGen, resetMinSeq, resetCh := s.resetState()
	cursor := bus.SnapshotCursor()

	if opts.AfterSeq != nil {
		staleReset := resetGen > 0 && *opts.AfterSeq <= resetMinSeq
		instanceMismatch := opts.RequireInstanceMatch && (opts.InstanceID == "" || opts.InstanceID != cursor.InstanceID)
		if staleReset || instanceMismatch {
			liveSub, err := bus.Subscribe(ctx, core.SubscribeOptions{
				BufferSize: sseDefaultBufferSize,
			})
			if err != nil {
				return nil, nil, 0, nil, err
			}
			resyncEv := s.newResyncEvent(cursor, *opts.AfterSeq, opts.InstanceID)
			return liveSub, []core.Event{resyncEv}, resetMinSeq, resetCh, nil
		}
	}

	sub, err := bus.Subscribe(ctx, opts)
	if err != nil {
		return nil, nil, 0, nil, err
	}

	if opts.AfterSeq != nil {
		// Eri places synchronous cursor_evicted resync_required into sub.Events() before returning;
		// swap immediately to a live subscription so events published after 200 OK are never missed.
		select {
		case ev, ok := <-sub.Events():
			if ok && ev.Type == core.EventResyncRequired {
				_ = sub.Close()
				liveSub, serr := bus.Subscribe(ctx, core.SubscribeOptions{
					BufferSize: sseDefaultBufferSize,
				})
				if serr != nil {
					return nil, nil, 0, nil, serr
				}
				return liveSub, []core.Event{ev}, resetMinSeq, resetCh, nil
			}
			if ok {
				return sub, []core.Event{ev}, resetMinSeq, resetCh, nil
			}
		default:
		}
	}

	return sub, nil, resetMinSeq, resetCh, nil
}

func (s *Server) newResyncEvent(cursor core.EventCursor, requestedAfterSeq uint64, expectedInstanceID string) core.Event {
	return core.Event{
		InstanceID: cursor.InstanceID,
		Seq:        0,
		Type:       core.EventResyncRequired,
		Timestamp:  s.now().UTC(),
		Resync: &core.ResyncPayload{
			Reason:             core.ResyncReasonFutureCursor,
			RequestedAfterSeq:  requestedAfterSeq,
			LatestSeq:          cursor.Seq,
			ExpectedInstanceID: expectedInstanceID,
			CurrentInstanceID:  cursor.InstanceID,
		},
	}
}

func parseSSESubscribeOptions(r *http.Request) (core.SubscribeOptions, error) {
	opts := core.SubscribeOptions{
		BufferSize: sseDefaultBufferSize,
	}

	if lastEventID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); lastEventID != "" {
		instID, seq, ok := parseLastEventID(lastEventID)
		if !ok {
			// Force resync_required instead of leaving browser EventSource in a 400 loop.
			zero := uint64(0)
			opts.AfterSeq = &zero
			opts.RequireInstanceMatch = true
			return opts, nil
		}
		opts.InstanceID = instID
		opts.AfterSeq = &seq
		opts.RequireInstanceMatch = true
		return opts, nil
	}

	if rawAfter := strings.TrimSpace(r.URL.Query().Get("after_seq")); rawAfter != "" {
		seq, err := strconv.ParseUint(rawAfter, 10, 64)
		if err != nil {
			return core.SubscribeOptions{}, fmt.Errorf("invalid after_seq %q", rawAfter)
		}
		opts.AfterSeq = &seq
		opts.InstanceID = strings.TrimSpace(r.URL.Query().Get("instance_id"))
		opts.RequireInstanceMatch = true
	}

	return opts, nil
}

func parseLastEventID(raw string) (instanceID string, seq uint64, ok bool) {
	idx := strings.LastIndexByte(raw, ':')
	if idx <= 0 || idx+1 >= len(raw) {
		return "", 0, false
	}
	inst := strings.TrimSpace(raw[:idx])
	if inst == "" {
		return "", 0, false
	}
	parsedSeq, err := strconv.ParseUint(strings.TrimSpace(raw[idx+1:]), 10, 64)
	if err != nil {
		return "", 0, false
	}
	return inst, parsedSeq, true
}

func (s *Server) buildSSEEnvelope(
	ctx context.Context,
	ev core.Event,
	projectFilter string,
	cache map[string]string,
) (SSEEventEnvelope, bool) {
	var projectID string
	if ev.SessionID != "" {
		if resolved, ok := s.fullAgent.ResolveSessionProjectID(ctx, ev.SessionID); ok && resolved != "" {
			projectID = resolved
			if len(cache) >= 1024 {
				clear(cache)
			}
			cache[ev.SessionID] = resolved
		} else if cached, ok := cache[ev.SessionID]; ok {
			projectID = cached
		}
	}

	if projectFilter != "" && ev.Type != core.EventResyncRequired && projectID != projectFilter {
		return SSEEventEnvelope{}, false
	}

	return SSEEventEnvelope{
		ProjectID:  projectID,
		InstanceID: ev.InstanceID,
		Seq:        ev.Seq,
		Type:       ev.Type,
		Timestamp:  ev.Timestamp,
		SessionID:  ev.SessionID,
		RunID:      ev.RunID,
		StepNo:     ev.StepNo,
		Stream:     ev.Stream,
		Resync:     ev.Resync,
		Data:       ev.Data,
	}, true
}

func formatSSEFrame(env SSEEventEnvelope) ([]byte, error) {
	payload, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if env.Seq > 0 {
		buf.WriteString("id: ")
		if env.InstanceID != "" {
			buf.WriteString(env.InstanceID)
			buf.WriteByte(':')
		}
		buf.WriteString(strconv.FormatUint(env.Seq, 10))
		buf.WriteByte('\n')
	}
	buf.WriteString("data: ")
	buf.Write(payload)
	buf.WriteString("\n\n")
	return buf.Bytes(), nil
}

func flushSSE(rc *http.ResponseController) error {
	if err := rc.Flush(); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	return nil
}
