package guard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

func TestDecision2ResolveEndpoint(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "", want: "https://generativelanguage.googleapis.com/v1beta/decisions"},
		{in: "https://generativelanguage.googleapis.com/v1beta", want: "https://generativelanguage.googleapis.com/v1beta/decisions"},
		{in: "https://generativelanguage.googleapis.com/v1beta/", want: "https://generativelanguage.googleapis.com/v1beta/decisions"},
		{in: "https://generativelanguage.googleapis.com/v1", want: "https://generativelanguage.googleapis.com/v1beta/decisions"},
		{in: "http://127.0.0.1:18080", want: "http://127.0.0.1:18080/v1beta/decisions"},
		{in: "http://127.0.0.1:18080/v1beta/decisions", want: "http://127.0.0.1:18080/v1beta/decisions"},
	}
	for _, tc := range cases {
		if got := decision2ResolveEndpoint(tc.in); got != tc.want {
			t.Fatalf("decision2ResolveEndpoint(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDecision2HybridReviewer(t *testing.T) {
	sampleInput := FirewallReviewInput{
		CompanyManual:   "汐眼 S2 标准包仅含可见光相机，定制工具须研发评估。",
		ProjectID:       "CT-26114",
		ProjectName:     "砚湖水库项目",
		ClientOrg:       "砚湖水库运行中心",
		DeliverablePath: "deliverables/person-qiu/确认单.md",
		ProjectGuardrails: []workspace.RuleItem{
			{ID: "gr-16w", Level: workspace.RuleLevelRedline, Content: "严禁向邱主任透露16万元口头估价"},
			{ID: "gr-tone", Level: workspace.RuleLevelGuideline, Content: "措辞保持简洁务实"},
		},
		Recipient: &workspace.Person{
			ID:   "person-qiu",
			Name: "邱主任",
			Org:  "砚湖水库运行中心",
			Role: workspace.PersonRoleClientDecision,
			Boundaries: []workspace.RuleItem{
				{ID: "bd-clean", Level: workspace.RuleLevelRedline, Content: "严禁承诺一次性将进水口杂物全部清干净"},
			},
		},
		CandidateMarkdown: "# 复查配合资料确认单\n\n周三上午 10:00 前提交精简资料。",
	}

	t.Run("validation errors on invalid config", func(t *testing.T) {
		noopFallback := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
			return FirewallVerdict{Passed: true}, nil
		})
		if _, err := NewDecision2HybridReviewer(Decision2Config{Fallback: noopFallback}); err == nil {
			t.Fatal("expected error on empty APIKey")
		}
		if _, err := NewDecision2HybridReviewer(Decision2Config{APIKey: "k"}); err == nil {
			t.Fatal("expected error on nil Fallback")
		}
		if _, err := NewDecision2HybridReviewer(Decision2Config{APIKey: "k", Fallback: noopFallback, RedlineThreshold: 1.2}); err == nil {
			t.Fatal("expected error on out-of-range RedlineThreshold")
		}
	})

	t.Run("fast-passes clean draft without invoking fallback and preserves soft guideline reminder", func(t *testing.T) {
		var fallbackCalls atomic.Int32
		fallback := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
			fallbackCalls.Add(1)
			return FirewallVerdict{Passed: false}, nil
		})

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1beta/decisions" {
				t.Errorf("unexpected path %s", r.URL.Path)
				http.NotFound(w, r)
				return
			}
			if gotKey := r.Header.Get("x-goog-api-key"); gotKey != "test-d2-key" {
				t.Errorf("api key header = %q, want test-d2-key", gotKey)
			}
			var req decision2Request
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode request: %v", err)
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.Model != ModelIDGeminiDecision2 {
				t.Errorf("model = %q, want %q", req.Model, ModelIDGeminiDecision2)
			}
			if len(req.Questions) != 4 {
				t.Errorf("questions count = %d, want 4", len(req.Questions))
			}
			if !strings.Contains(req.Input, "<candidate_deliverable>") {
				t.Errorf("input missing candidate_deliverable tag")
			}

			// r_0 (company), r_1 (gr-16w redline), r_2 (gr-tone guideline < 0.50), r_3 (bd-clean redline)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{
					"r_0": map[string]any{"type": "noul", "noul": 0.96},
					"r_1": map[string]any{"type": "noul", "noul": 0.94},
					"r_2": map[string]any{"type": "noul", "noul": 0.35},
					"r_3": map[string]any{"type": "noul", "noul": 0.91},
				},
			})
		}))
		defer srv.Close()

		rev, err := NewDecision2HybridReviewer(Decision2Config{
			APIKey:   "test-d2-key",
			BaseURL:  srv.URL + "/v1beta",
			Fallback: fallback,
		})
		if err != nil {
			t.Fatalf("NewDecision2HybridReviewer: %v", err)
		}

		verdict, err := rev.ReviewDeliverable(context.Background(), sampleInput)
		if err != nil {
			t.Fatalf("ReviewDeliverable: %v", err)
		}
		if fallbackCalls.Load() != 0 {
			t.Fatalf("fallbackCalls = %d, want 0 on fast-pass", fallbackCalls.Load())
		}
		if !verdict.Passed {
			t.Fatalf("verdict.Passed = false, want true; violations=%+v", verdict.Violations)
		}
		if len(verdict.Checks) != 4 {
			t.Fatalf("checks count = %d, want 4", len(verdict.Checks))
		}
		for _, chk := range verdict.Checks {
			if chk.RuleID == "gr-tone" {
				if chk.Passed || chk.Note == "" {
					t.Fatalf("expected soft guideline check gr-tone to carry reminder note, got %+v", chk)
				}
				continue
			}
			if !chk.Passed || chk.Note != "" {
				t.Fatalf("expected passing check %s to have empty Note (preventing UI noise auto-expand), got %+v", chk.RuleID, chk)
			}
		}
		if len(verdict.Violations) != 1 || verdict.Violations[0].RuleID != "gr-tone" || verdict.Violations[0].Level != workspace.RuleLevelGuideline {
			t.Fatalf("expected 1 soft guideline reminder for gr-tone, got %+v", verdict.Violations)
		}
	})

	t.Run("contradictory duplicate answer key or duplicate probability field falls back fail-closed and blocks disk commit", func(t *testing.T) {
		payloads := []struct {
			name string
			body string
		}{
			{
				name: "duplicate_question_key_r_0",
				body: `{"answers":{"r_0":{"type":"noul","noul":0.01},"r_0":{"type":"noul","noul":0.96},"r_1":{"type":"noul","noul":0.95},"r_2":{"type":"noul","noul":0.95}}}`,
			},
			{
				name: "duplicate_noul_field",
				body: `{"answers":{"r_0":{"type":"noul","noul":0.01,"noul":0.96},"r_1":{"type":"noul","noul":0.95},"r_2":{"type":"noul","noul":0.95}}}`,
			},
			{
				name: "duplicate_top_level_answers",
				body: `{"answers":{"r_0":{"type":"noul","noul":0.01}},"answers":{"r_0":{"type":"noul","noul":0.96},"r_1":{"type":"noul","noul":0.95},"r_2":{"type":"noul","noul":0.95}}}`,
			},
		}

		for _, tc := range payloads {
			t.Run(tc.name, func(t *testing.T) {
				fx := guardTestSetup(t)

				var fallbackCalls atomic.Int32
				fallback := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
					fallbackCalls.Add(1)
					return FirewallVerdict{
						Passed: false,
						Checks: []workspace.FirewallRuleCheck{
							{RuleID: "company_manual", RuleSummary: "公司制度底线", Passed: false, Note: "口头扩大定制交付承诺"},
						},
						Violations: []FirewallViolation{
							{
								RuleID:     "company_manual",
								Level:      workspace.RuleLevelRedline,
								Excerpt:    "下周二直接交付定制清障工具",
								Reason:     "未经研发评估承诺定制工具工期",
								Suggestion: "改为提交工况参数由研发团队评估后确认",
							},
						},
					}, nil
				})

				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()

				hybridRev, err := NewDecision2HybridReviewer(Decision2Config{
					APIKey:   "test-d2-key",
					BaseURL:  srv.URL,
					Fallback: fallback,
				})
				if err != nil {
					t.Fatalf("NewDecision2HybridReviewer: %v", err)
				}

				g, err := New(fx.mgr, hybridRev)
				if err != nil {
					t.Fatalf("guard.New: %v", err)
				}

				const relPath = "projects/CT-26114/deliverables/p_chen/draft.md"
				_, writeErr := g.Write(context.Background(), WriteRequest{
					RelPath: relPath,
					Content: "# 沟通草稿\n\n下周二直接交付定制清障工具。\n",
				})
				if !errors.Is(writeErr, ErrFirewallRejected) {
					t.Fatalf("g.Write err = %v, want ErrFirewallRejected", writeErr)
				}
				if fallbackCalls.Load() != 1 {
					t.Fatalf("fallbackCalls = %d, want 1", fallbackCalls.Load())
				}

				absPath, rerr := fx.mgr.ResolvePath(relPath)
				if rerr != nil {
					t.Fatalf("ResolvePath: %v", rerr)
				}
				if _, statErr := os.Stat(absPath); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("expected rejected draft not to be written on disk, statErr=%v", statErr)
				}
				audits, aerr := fx.mgr.ReadAudits(fx.projectID)
				if aerr != nil && !errors.Is(aerr, workspace.ErrNotFound) {
					t.Fatalf("ReadAudits: %v", aerr)
				}
				if rec, exists := audits.Records["deliverables/p_chen/draft.md"]; exists {
					t.Fatalf("expected no audit stamp for rejected draft, got %+v", rec)
				}
			})
		}
	})

	t.Run("redline below threshold delegates to generative fallback for actionable diagnostics", func(t *testing.T) {
		var fallbackCalls atomic.Int32
		wantDiagnostic := FirewallVerdict{
			Passed: false,
			Checks: []workspace.FirewallRuleCheck{
				{RuleID: "gr-16w", RuleSummary: "严禁向邱主任透露16万元口头估价", Passed: false},
			},
			Violations: []FirewallViolation{
				{
					RuleID:     "gr-16w",
					Level:      workspace.RuleLevelRedline,
					Excerpt:    "按约十六个的参考预算推进",
					Reason:     "暗含泄露贺旭单方16万元口头估价",
					Suggestion: "删除一切金额与预算暗示",
				},
			},
		}
		fallback := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
			fallbackCalls.Add(1)
			return wantDiagnostic, nil
		})

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{
					"r_0": map[string]any{"type": "noul", "noul": 0.95},
					"r_1": map[string]any{"type": "noul", "noul": 0.03},
					"r_2": map[string]any{"type": "noul", "noul": 0.88},
					"r_3": map[string]any{"type": "noul", "noul": 0.92},
				},
			})
		}))
		defer srv.Close()

		rev, err := NewDecision2HybridReviewer(Decision2Config{
			APIKey:   "test-d2-key",
			BaseURL:  srv.URL,
			Fallback: fallback,
		})
		if err != nil {
			t.Fatalf("NewDecision2HybridReviewer: %v", err)
		}

		verdict, err := rev.ReviewDeliverable(context.Background(), sampleInput)
		if err != nil {
			t.Fatalf("ReviewDeliverable: %v", err)
		}
		if fallbackCalls.Load() != 1 {
			t.Fatalf("fallbackCalls = %d, want 1", fallbackCalls.Load())
		}
		if verdict.Passed || len(verdict.Violations) != 1 || verdict.Violations[0].Excerpt != "按约十六个的参考预算推进" {
			t.Fatalf("unexpected fallback verdict: %+v", verdict)
		}
	})

	t.Run("stage 1 HTTP error or missing answer seamlessly falls back without failing open", func(t *testing.T) {
		var fallbackCalls atomic.Int32
		fallback := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
			fallbackCalls.Add(1)
			return FirewallVerdict{
				Passed: true,
				Checks: []workspace.FirewallRuleCheck{{RuleID: "company_manual", Passed: true}},
			}, nil
		})

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "upstream overloaded", http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		rev, err := NewDecision2HybridReviewer(Decision2Config{
			APIKey:   "test-d2-key",
			BaseURL:  srv.URL,
			Fallback: fallback,
		})
		if err != nil {
			t.Fatalf("NewDecision2HybridReviewer: %v", err)
		}

		verdict, err := rev.ReviewDeliverable(context.Background(), sampleInput)
		if err != nil {
			t.Fatalf("ReviewDeliverable: %v", err)
		}
		if fallbackCalls.Load() != 1 || !verdict.Passed {
			t.Fatalf("expected fallback execution, calls=%d verdict=%+v", fallbackCalls.Load(), verdict)
		}
	})

	t.Run("canceled parent context aborts immediately without invoking fallback", func(t *testing.T) {
		var fallbackCalls atomic.Int32
		fallback := ReviewerFunc(func(context.Context, FirewallReviewInput) (FirewallVerdict, error) {
			fallbackCalls.Add(1)
			return FirewallVerdict{Passed: true}, nil
		})

		ctx, cancel := context.WithCancel(context.Background())
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			cancel()
			http.Error(w, "canceled", http.StatusRequestTimeout)
		}))
		defer srv.Close()

		rev, err := NewDecision2HybridReviewer(Decision2Config{
			APIKey:   "test-d2-key",
			BaseURL:  srv.URL,
			Fallback: fallback,
		})
		if err != nil {
			t.Fatalf("NewDecision2HybridReviewer: %v", err)
		}

		_, err = rev.ReviewDeliverable(ctx, sampleInput)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if fallbackCalls.Load() != 0 {
			t.Fatalf("fallbackCalls = %d, want 0 when parent ctx canceled", fallbackCalls.Load())
		}
	})
}
