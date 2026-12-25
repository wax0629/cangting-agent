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

	s.resetMu.RLock()
	defer s.resetMu.RUnlock()

	s.mu.RLock()
	err := s.ensureExactProjectExistsLocked(projectID)
	s.mu.RUnlock()
	if err != nil {
		writeMappedError(w, err)
		return
	}

	if len(s.fullAgent.ListModels()) == 0 {
		writeError(w, http.StatusServiceUnavailable, ErrCodeModelUnavailable, "no model provider configured")
		return
	}

	sess, err := s.fullAgent.SetProjectModel(r.Context(), projectID, req.Model)
	if err != nil {
		writeMappedError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, PutSessionModelResponse{
		ProjectID:   projectID,
		SessionID:   sess.ID,
		ActiveModel: sess.ActiveModel,
	})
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

	s.resetMu.RLock()
	defer s.resetMu.RUnlock()

	s.mu.RLock()
	err := s.ensureExactProjectExistsLocked(projectID)
	s.mu.RUnlock()
	if err != nil {
		writeMappedError(w, err)
		return
	}

	sub, err := s.fullAgent.SubmitPrompt(r.Context(), agent.PromptRequest{
		ProjectID:      projectID,
		Prompt:         req.Prompt,
		IdempotencyKey: req.IdempotencyKey,
		ThinkingLevel:  req.ThinkingLevel,
	})
	if err != nil {
		writeMappedError(w, err)
		return
	}

	writeJSON(w, http.StatusAccepted, sub)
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

	s.resetMu.RLock()
	defer s.resetMu.RUnlock()

	s.mu.RLock()
	err := s.ensureExactProjectExistsLocked(projectID)
	s.mu.RUnlock()
	if err != nil {
		writeMappedError(w, err)
		return
	}

	aborted, err := s.fullAgent.AbortProject(r.Context(), projectID)
	if err != nil {
		writeMappedError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, AbortProjectRunResponse{
		ProjectID: projectID,
		Aborted:   aborted,
	})
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	if err := decodeOptionalStrictJSON(w, r, &struct{}{}); err != nil {
		writeError(w, http.StatusBadRequest, ErrCodeInvalidInput, err.Error())
		return
	}

	s.resetMu.Lock()
	defer s.resetMu.Unlock()

	if s.fullAgent != nil {
		// Detach from client disconnect so disk seed reset and SQLite cleanup always complete atomically.
		// Service.Reset drains active runs that may briefly take guard.WorkspaceLock,
		// so s.mu must not be held across fullAgent.Reset.
		resetCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), resetTimeout)
		defer cancel()
		if err := s.fullAgent.Reset(resetCtx); err != nil {
			writeMappedError(w, err)
			return
		}
	} else {
		s.mu.Lock()
		err := seed.Reset(s.mgr.DataDir())
		s.mu.Unlock()
		if err != nil {
			writeMappedError(w, err)
			return
		}
	}

	s.mu.RLock()
	projects, err := s.mgr.ListProjects()
	s.mu.RUnlock()
	if err != nil {
		writeMappedError(w, err)
		return
	}
	if projects == nil {
		projects = []workspace.ProjectSummary{}
	}

	writeJSON(w, http.StatusOK, ResetResponse{
		Reset:    true,
		Projects: projects,
	})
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

	sub, err := bus.Subscribe(r.Context(), subOpts)
	if err != nil {
		writeMappedError(w, err)
		return
	}
	defer func() { _ = sub.Close() }()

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
	ticker := time.NewTicker(s.sseKeepAlive)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.closedCh:
			return
		case ev, ok := <-sub.Events():
			if !ok {
				return
			}
			env, deliver := s.buildSSEEnvelope(r.Context(), ev, projectFilter, sessionProjectCache)
			if !deliver {
				continue
			}
			frame, err := formatSSEFrame(env)
			if err != nil {
				continue
			}
			if _, err := w.Write(frame); err != nil {
				return
			}
			if err := flushSSE(rc); err != nil {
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

func parseSSESubscribeOptions(r *http.Request) (core.SubscribeOptions, error) {
	opts := core.SubscribeOptions{
		BufferSize: sseDefaultBufferSize,
	}

	if lastEventID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); lastEventID != "" {
		instID, seq, ok := parseLastEventID(lastEventID)
		if !ok {
			// Force EventBus to issue resync_required instead of leaving browser EventSource in a 400 loop.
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
