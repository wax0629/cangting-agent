package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/core/model"
)

type fbFuncProvider struct {
	name   string
	stream func(ctx context.Context, req *model.GenerateRequest) (<-chan model.StreamEvent, error)
}

func (p *fbFuncProvider) Name() string { return p.name }

func (p *fbFuncProvider) Stream(ctx context.Context, req *model.GenerateRequest) (<-chan model.StreamEvent, error) {
	return p.stream(ctx, req)
}

func fbCollectEvents(ch <-chan model.StreamEvent) []model.StreamEvent {
	var out []model.StreamEvent
	for ev := range ch {
		out = append(out, ev)
	}
	return out
}

func fbTestDeepSeekSpec() model.ModelSpec {
	return model.ModelSpec{
		Provider:        ProviderIDDeepSeek,
		Model:           ModelIDDeepSeekFlash,
		WireAPI:         model.WireAPIOpenAICompletions,
		MaxOutput:       65536,
		SupportsTools:   true,
		Reasoning:       true,
		DefaultThinking: model.ThinkingLevelHigh,
	}
}

func TestFallbackProviderBehaviors(t *testing.T) {
	baseReq := &model.GenerateRequest{
		Model: model.ModelSpec{
			Provider: ProviderIDGemini,
			Model:    ModelIDGeminiHelium,
			WireAPI:  model.WireAPIGoogleGemini,
		},
		System:        "sys",
		ThinkingLevel: model.ThinkingLevelMedium,
		MaxTokens:     999999,
		Messages: []model.Message{
			{Role: model.RoleUser, Content: []model.ContentBlock{{Type: model.BlockTypeText, Text: "hi"}}},
		},
	}

	t.Run("primary_success_never_calls_fallback", func(t *testing.T) {
		var fbCalled atomic.Int32
		primary := &fbFuncProvider{
			name: ProviderIDGemini,
			stream: func(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				ch := make(chan model.StreamEvent, 2)
				ch <- model.StreamEvent{Type: model.StreamEventTextDelta, Delta: "from-gemini"}
				ch <- model.StreamEvent{Type: model.StreamEventDone, StopReason: model.StopReasonStop}
				close(ch)
				return ch, nil
			},
		}
		fallback := &fbFuncProvider{
			name: ProviderIDDeepSeek,
			stream: func(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				fbCalled.Add(1)
				return nil, errors.New("unexpected fallback")
			},
		}

		p := mdlNewFallbackProvider(primary, fallback, fbTestDeepSeekSpec())
		p.onFallback = func(error) {}
		ch, err := p.Stream(context.Background(), baseReq)
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		events := fbCollectEvents(ch)
		if fbCalled.Load() != 0 {
			t.Fatalf("fallback called %d times, want 0", fbCalled.Load())
		}
		if len(events) != 2 || events[0].Delta != "from-gemini" {
			t.Fatalf("events = %+v", events)
		}
	})

	t.Run("sync_error_falls_back_with_rewritten_spec", func(t *testing.T) {
		var gotSpec model.ModelSpec
		var gotMaxTokens int
		var notified atomic.Int32
		primary := &fbFuncProvider{
			name: ProviderIDGemini,
			stream: func(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				return nil, errors.New("status=400: user location is not supported for the API use")
			},
		}
		fallback := &fbFuncProvider{
			name: ProviderIDDeepSeek,
			stream: func(_ context.Context, req *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				gotSpec = req.Model
				gotMaxTokens = req.MaxTokens
				ch := make(chan model.StreamEvent, 2)
				ch <- model.StreamEvent{Type: model.StreamEventTextDelta, Delta: "from-deepseek"}
				ch <- model.StreamEvent{Type: model.StreamEventDone, StopReason: model.StopReasonStop}
				close(ch)
				return ch, nil
			},
		}

		p := mdlNewFallbackProvider(primary, fallback, fbTestDeepSeekSpec())
		p.onFallback = func(error) { notified.Add(1) }
		ch, err := p.Stream(context.Background(), baseReq)
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		events := fbCollectEvents(ch)
		if notified.Load() != 1 {
			t.Fatalf("onFallback count = %d, want 1", notified.Load())
		}
		if gotSpec.Provider != ProviderIDDeepSeek || gotSpec.Model != ModelIDDeepSeekFlash || gotSpec.WireAPI != model.WireAPIOpenAICompletions {
			t.Fatalf("fallback spec = %+v", gotSpec)
		}
		if gotMaxTokens != 65536 {
			t.Fatalf("fallback MaxTokens = %d, want capped 65536", gotMaxTokens)
		}
		if len(events) != 2 || events[0].Delta != "from-deepseek" {
			t.Fatalf("events = %+v", events)
		}
	})

	t.Run("async_error_after_usage_before_content_falls_back", func(t *testing.T) {
		var notified atomic.Int32
		primary := &fbFuncProvider{
			name: ProviderIDGemini,
			stream: func(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				ch := make(chan model.StreamEvent, 2)
				ch <- model.StreamEvent{Type: model.StreamEventUsage, Usage: &model.Usage{UncachedInputTokens: 10}}
				ch <- model.StreamEvent{Type: model.StreamEventError, Error: "quota exceeded", Err: errors.New("quota exceeded")}
				close(ch)
				return ch, nil
			},
		}
		fallback := &fbFuncProvider{
			name: ProviderIDDeepSeek,
			stream: func(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				ch := make(chan model.StreamEvent, 2)
				ch <- model.StreamEvent{Type: model.StreamEventTextDelta, Delta: "recovered"}
				ch <- model.StreamEvent{Type: model.StreamEventDone, StopReason: model.StopReasonStop}
				close(ch)
				return ch, nil
			},
		}

		p := mdlNewFallbackProvider(primary, fallback, fbTestDeepSeekSpec())
		p.onFallback = func(error) { notified.Add(1) }
		ch, err := p.Stream(context.Background(), baseReq)
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		events := fbCollectEvents(ch)
		if notified.Load() != 1 {
			t.Fatalf("onFallback count = %d, want 1", notified.Load())
		}
		if len(events) != 2 || events[0].Type != model.StreamEventTextDelta || events[0].Delta != "recovered" {
			t.Fatalf("events = %+v", events)
		}
	})

	t.Run("empty_premature_close_falls_back", func(t *testing.T) {
		primary := &fbFuncProvider{
			name: ProviderIDGemini,
			stream: func(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				ch := make(chan model.StreamEvent)
				close(ch)
				return ch, nil
			},
		}
		fallback := &fbFuncProvider{
			name: ProviderIDDeepSeek,
			stream: func(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				ch := make(chan model.StreamEvent, 2)
				ch <- model.StreamEvent{Type: model.StreamEventTextDelta, Delta: "from-empty-close"}
				ch <- model.StreamEvent{Type: model.StreamEventDone, StopReason: model.StopReasonStop}
				close(ch)
				return ch, nil
			},
		}

		p := mdlNewFallbackProvider(primary, fallback, fbTestDeepSeekSpec())
		p.onFallback = func(error) {}
		ch, err := p.Stream(context.Background(), baseReq)
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		events := fbCollectEvents(ch)
		if len(events) != 2 || events[0].Delta != "from-empty-close" {
			t.Fatalf("events = %+v", events)
		}
	})

	t.Run("mid_stream_error_after_content_does_not_fallback", func(t *testing.T) {
		var fbCalled atomic.Int32
		primary := &fbFuncProvider{
			name: ProviderIDGemini,
			stream: func(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				ch := make(chan model.StreamEvent, 2)
				ch <- model.StreamEvent{Type: model.StreamEventTextDelta, Delta: "partial"}
				ch <- model.StreamEvent{Type: model.StreamEventError, Error: "mid-stream reset", Err: errors.New("mid-stream reset")}
				close(ch)
				return ch, nil
			},
		}
		fallback := &fbFuncProvider{
			name: ProviderIDDeepSeek,
			stream: func(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				fbCalled.Add(1)
				return nil, errors.New("must not be called")
			},
		}

		p := mdlNewFallbackProvider(primary, fallback, fbTestDeepSeekSpec())
		p.onFallback = func(error) {}
		ch, err := p.Stream(context.Background(), baseReq)
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		events := fbCollectEvents(ch)
		if fbCalled.Load() != 0 {
			t.Fatalf("fallback called %d times, want 0", fbCalled.Load())
		}
		if len(events) != 2 || events[0].Delta != "partial" || events[1].Type != model.StreamEventError {
			t.Fatalf("events = %+v", events)
		}
	})

	t.Run("canceled_context_never_falls_back", func(t *testing.T) {
		var fbCalled atomic.Int32
		ctx, cancel := context.WithCancel(context.Background())
		primary := &fbFuncProvider{
			name: ProviderIDGemini,
			stream: func(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				cancel()
				return nil, context.Canceled
			},
		}
		fallback := &fbFuncProvider{
			name: ProviderIDDeepSeek,
			stream: func(_ context.Context, _ *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				fbCalled.Add(1)
				return nil, errors.New("must not run on cancel")
			},
		}

		p := mdlNewFallbackProvider(primary, fallback, fbTestDeepSeekSpec())
		p.onFallback = func(error) {}
		if _, err := p.Stream(ctx, baseReq); !errors.Is(err, context.Canceled) {
			t.Fatalf("Stream err = %v, want context.Canceled", err)
		}
		if fbCalled.Load() != 0 {
			t.Fatalf("fallback called %d times, want 0", fbCalled.Load())
		}
	})

	t.Run("both_fail_preserves_both_errors", func(t *testing.T) {
		errPrimary := errors.New("gemini down")
		errFallback := errors.New("deepseek down")
		primary := &fbFuncProvider{
			name: ProviderIDGemini,
			stream: func(context.Context, *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				return nil, errPrimary
			},
		}
		fallback := &fbFuncProvider{
			name: ProviderIDDeepSeek,
			stream: func(context.Context, *model.GenerateRequest) (<-chan model.StreamEvent, error) {
				return nil, errFallback
			},
		}

		p := mdlNewFallbackProvider(primary, fallback, fbTestDeepSeekSpec())
		p.onFallback = func(error) {}
		_, err := p.Stream(context.Background(), baseReq)
		if !errors.Is(err, errPrimary) || !errors.Is(err, errFallback) {
			t.Fatalf("combined err = %v, want both primary and fallback errors", err)
		}
	})
}

func TestServiceGeminiLocationFailureFallsBackToDeepSeekForRunAndFirewall(t *testing.T) {
	var geminiHits atomic.Int32
	var decisionHits atomic.Int32
	var deepSeekHits atomic.Int32

	geminiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/decisions") {
			decisionHits.Add(1)
		} else {
			geminiHits.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"code":400,"message":"User location is not supported for the API use.","status":"FAILED_PRECONDITION"}}`)
	}))
	defer geminiServer.Close()

	deepSeekServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deepSeekHits.Add(1)
		body, _ := io.ReadAll(r.Body)
		bodyStr := string(body)

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		reply := "已由 DeepSeek 自动兜底回复：砚湖项目当前按复查与清障两条主线推进。"
		if strings.Contains(bodyStr, "violations") || strings.Contains(bodyStr, "rule_id") {
			reply = svcTestFirewallPassJSON()
		}
		chunk, _ := json.Marshal(map[string]any{
			"id":      "chatcmpl-fb",
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   ModelIDDeepSeekFlash,
			"choices": []map[string]any{
				{
					"index": 0,
					"delta": map[string]any{
						"role":    "assistant",
						"content": reply,
					},
					"finish_reason": "stop",
				},
			},
		})
		_, _ = io.WriteString(w, "data: "+string(chunk)+"\n\ndata: [DONE]\n\n")
	}))
	defer deepSeekServer.Close()

	dir := svcTestInitSeedDir(t)
	env := map[string]string{
		EnvGeminiAPIKey:    "test-gemini-key",
		EnvGeminiBaseURL:   geminiServer.URL + "/v1beta",
		EnvDeepSeekAPIKey:  "test-deepseek-key",
		EnvDeepSeekBaseURL: deepSeekServer.URL,
		EnvDefaultModel:    DefaultGeminiModelRef,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	svc, err := NewService(ctx, Config{
		DataDir:      dir,
		PollInterval: 10 * time.Millisecond,
		LookupEnv: func(k string) (string, bool) {
			v, ok := env[k]
			return v, ok
		},
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer func() { _ = svc.Close() }()

	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	sub, err := svc.Events().Subscribe(ctx, core.SubscribeOptions{BufferSize: 128})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Close() }()

	submitted, err := svc.SubmitPrompt(ctx, PromptRequest{
		ProjectID: "CT-26114",
		Prompt:    "简述项目进展",
	})
	if err != nil {
		t.Fatalf("SubmitPrompt: %v", err)
	}

	svcTestWaitEvent(t, sub, func(ev core.Event) bool {
		return ev.Type == core.EventRunFinished && ev.SessionID == submitted.SessionID
	})

	view, err := svc.GetProjectSessionView(ctx, "CT-26114")
	if err != nil {
		t.Fatalf("GetProjectSessionView: %v", err)
	}
	if len(view.Runs) == 0 || view.Runs[len(view.Runs)-1].Status != "completed" || view.Runs[len(view.Runs)-1].ErrorMessage != "" {
		t.Fatalf("expected completed run without error via DeepSeek fallback, got %+v", view.Runs)
	}
	if geminiHits.Load() == 0 || deepSeekHits.Load() == 0 {
		t.Fatalf("expected Gemini attempt and DeepSeek fallback; gemini=%d deepseek=%d", geminiHits.Load(), deepSeekHits.Load())
	}

	res, err := svc.Guard().Write(ctx, guard.WriteRequest{
		RelPath: "projects/CT-26114/deliverables/person-qiu/节后复查到场确认.md",
		Content: "# 节后复查到场确认\n\n邱主任您好，仅与您确认节后大坝迎水面重点接缝复查时间与到场人员清单。\n",
	})
	if err != nil {
		t.Fatalf("Guard.Write deliverable via DeepSeek fallback: %v", err)
	}
	if res.AuditRecord == nil || !res.AuditRecord.Passed {
		t.Fatalf("expected fallback firewall audit passed=true, got %+v", res.AuditRecord)
	}
	if decisionHits.Load() == 0 {
		t.Fatalf("expected Decision-2 stage to be attempted before falling back")
	}
}
