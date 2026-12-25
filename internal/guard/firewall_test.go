package guard

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/eri/pkg/core/model"
)

type reviewCaptureProvider struct {
	name     string
	streamFn func(ctx context.Context, req *model.GenerateRequest) (<-chan model.StreamEvent, error)
	requests []*model.GenerateRequest
}

func (p *reviewCaptureProvider) Name() string {
	if p.name != "" {
		return p.name
	}
	return "review-capture"
}

func (p *reviewCaptureProvider) Stream(ctx context.Context, req *model.GenerateRequest) (<-chan model.StreamEvent, error) {
	p.requests = append(p.requests, req.Clone())
	return p.streamFn(ctx, req)
}

func reviewTestModelSpec() model.ModelSpec {
	return model.ModelSpec{
		Provider: "replay",
		Model:    "gemini-2.5-pro",
		WireAPI:  model.WireAPIGoogleGemini,
	}
}

func reviewTextTurn(chunks ...string) model.ReplayTurn {
	events := make([]model.StreamEvent, 0, len(chunks)+1)
	for _, chunk := range chunks {
		events = append(events, model.StreamEvent{
			Type:  model.StreamEventTextDelta,
			Delta: chunk,
		})
	}
	events = append(events, model.StreamEvent{
		Type:       model.StreamEventDone,
		StopReason: model.StopReasonStop,
	})
	return model.ReplayTurn{Events: events}
}

func reviewReservoirInput(candidate string) FirewallReviewInput {
	return FirewallReviewInput{
		CompanyManual:  "沧汀水下科技「汐眼 S2」标准包不含图像声呐与定制工具；接口开放以对应设备配置清单为准；样机借测由工程团队统一排期。",
		ProjectID:      "CT-26114",
		ProjectName:    "清源水库大坝水下巡检采购",
		ClientOrg:      "清源水库管理处",
		PartnerOrg:     "江川水利机电代理公司",
		ProjectSummary: "水库管理处拟采购带缆水下观察机器人用于汛前巡检。",
		AgentMD:        "邱主任对预算与单一来源合规极度敏感，代理口头估价 16 万尚未获业主确认。",
		ProjectGuardrails: []workspace.RuleItem{
			{
				ID:      "gr-no-unconfirmed-price",
				Level:   workspace.RuleLevelRedline,
				Content: "代理单方口头估价（16万）未获终端业主确认前，严禁在对外材料中提及",
			},
			{
				ID:      "gr-concise-tone",
				Level:   workspace.RuleLevelGuideline,
				Content: "优先突出交付范围与汛前配合排期，少发泛泛公司宣传话术",
			},
		},
		DeliverablePath: "deliverables/qiu_zhuren/follow-up.md",
		Recipient: &workspace.Person{
			ID:       "qiu_zhuren",
			Name:     "邱主任",
			Org:      "清源水库管理处",
			Role:     workspace.PersonRoleClientDecision,
			Title:    "工程管理科主任",
			Concerns: []string{"采购合规边界", "汛前交付周期"},
			Boundaries: []workspace.RuleItem{
				{
					ID:      "bd-qiu-no-price-quote",
					Level:   workspace.RuleLevelRedline,
					Content: "向邱主任发送的材料不得提前报出 16 万口头估价或突破单一来源采购限额的口径",
				},
			},
		},
		RoleTips:          workspace.DefaultRoleTips(workspace.PersonRoleClientDecision),
		CandidateMarkdown: candidate,
	}
}

func reviewBridgeInput(candidate string) FirewallReviewInput {
	return FirewallReviewInput{
		CompanyManual:  "沧汀水下科技仅提供水下影像与观测数据采集设备，不具备桥梁结构病害等级评定资质。",
		ProjectID:      "CT-26110",
		ProjectName:    "澜江大桥水下桥墩检测服务",
		ClientOrg:      "澜江路桥养护中心",
		PartnerOrg:     "华通检测工程有限公司",
		ProjectSummary: "通过渠道合作方华通检测向业主提供桥墩水下观测支持。",
		AgentMD:        "袁工为渠道技术对接人，对外需严格执行渠道白牌保护。",
		ProjectGuardrails: []workspace.RuleItem{
			{
				ID:      "gr-channel-whitelabel",
				Level:   workspace.RuleLevelRedline,
				Content: "对外交付给终端或经渠道转交的方案必须隐去「沧汀水下科技」公司名",
			},
			{
				ID:      "gr-no-defect-rating",
				Level:   workspace.RuleLevelRedline,
				Content: "严禁承诺或出具桥梁结构病害等级评定结论，仅交付水下观测影像与原始数据",
			},
		},
		DeliverablePath: "deliverables/yuan_gong/inspection-draft.md",
		Recipient: &workspace.Person{
			ID:       "yuan_gong",
			Name:     "袁工",
			Org:      "华通检测工程有限公司",
			Role:     workspace.PersonRoleChannelPartner,
			Title:    "技术负责人",
			Concerns: []string{"白牌交付规范", "现场水深与流速适应性"},
			Boundaries: []workspace.RuleItem{
				{
					ID:      "bd-yuan-whitelabel",
					Level:   workspace.RuleLevelRedline,
					Content: "给袁工转交业主的草稿严禁出现沧汀品牌名及非资质范围内的病害评级承诺",
				},
			},
		},
		RoleTips:          workspace.DefaultRoleTips(workspace.PersonRoleChannelPartner),
		CandidateMarkdown: candidate,
	}
}

func reviewMessageText(m model.Message) string {
	var b strings.Builder
	for _, blk := range m.Content {
		if blk.Type == model.BlockTypeText {
			b.WriteString(blk.Text)
		}
	}
	return b.String()
}

func TestNewModelReviewerValidation(t *testing.T) {
	t.Run("nil provider rejected", func(t *testing.T) {
		if _, err := NewModelReviewer(nil, reviewTestModelSpec()); err == nil {
			t.Fatal("expected error for nil provider")
		}
	})

	t.Run("typed nil provider rejected", func(t *testing.T) {
		var rp *model.ReplayProvider
		if _, err := NewModelReviewer(rp, reviewTestModelSpec()); err == nil {
			t.Fatal("expected error for typed nil provider")
		}
	})

	t.Run("empty model rejected", func(t *testing.T) {
		rp := model.NewReplayProvider(nil)
		if _, err := NewModelReviewer(rp, model.ModelSpec{Model: "   "}); err == nil {
			t.Fatal("expected error for blank spec.Model")
		}
	})

	t.Run("options and defaults applied", func(t *testing.T) {
		rp := model.NewReplayProvider(nil)
		r, err := NewModelReviewer(rp, reviewTestModelSpec(), nil, WithMaxOutputTokens(0))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if r.maxOutputTokens != firewallDefaultMaxOutputTokens {
			t.Fatalf("maxOutputTokens = %d, want %d", r.maxOutputTokens, firewallDefaultMaxOutputTokens)
		}

		rCustom, err := NewModelReviewer(rp, reviewTestModelSpec(), WithMaxOutputTokens(4096))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rCustom.maxOutputTokens != 4096 {
			t.Fatalf("maxOutputTokens = %d, want 4096", rCustom.maxOutputTokens)
		}
	})

	t.Run("nil receiver fails closed", func(t *testing.T) {
		var r *ModelReviewer
		if _, err := r.ReviewDeliverable(context.Background(), reviewReservoirInput("正文")); err == nil {
			t.Fatal("expected error on nil receiver")
		}
	})
}

func TestModelReviewerZeroHistoryIsolation(t *testing.T) {
	const chatHistorySecret = "INTERNAL_CHAT_SECRET_BOTTOM_PRICE_98000"

	verdictJSON := `{"passed":true,"checks":[{"rule_id":"company:manual","rule_summary":"公司制度合规","passed":true},{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提代理16万估价","passed":true},{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任报价","passed":true}],"violations":[]}`
	rp := model.NewReplayProvider([]model.ReplayTurn{
		reviewTextTurn(verdictJSON),
		reviewTextTurn(`{"passed":true,"checks":[{"rule_id":"company:manual","rule_summary":"公司制度合规","passed":true},{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提代理16万估价","passed":true}],"violations":[]}`),
	})

	spec := reviewTestModelSpec()
	spec.Inputs = []string{"text"}
	reviewer, err := NewModelReviewer(rp, spec, WithMaxOutputTokens(3072))
	if err != nil {
		t.Fatalf("NewModelReviewer failed: %v", err)
	}
	spec.Model = "mutated-model"
	spec.Inputs[0] = "mutated"

	var observed []model.WireRequestEvent
	ctx := model.WithWireObserver(context.Background(), model.WireObserverFunc(func(_ context.Context, ev model.WireRequestEvent) {
		observed = append(observed, ev.Clone())
	}))

	in := reviewReservoirInput("# 汛前水下巡检配合方案\n\n本次仅确认设备标准配置与现场测试窗口。")
	verdict, err := reviewer.ReviewDeliverable(ctx, in)
	if err != nil {
		t.Fatalf("ReviewDeliverable failed: %v", err)
	}
	if !verdict.Passed {
		t.Fatalf("expected Passed=true, got %+v", verdict)
	}
	// Output checks must restore original business rule IDs.
	wantRestoredIDs := []string{"company_manual", "gr-no-unconfirmed-price", "bd-qiu-no-price-quote"}
	if len(verdict.Checks) != len(wantRestoredIDs) {
		t.Fatalf("len(Checks) = %d, want %d (%+v)", len(verdict.Checks), len(wantRestoredIDs), verdict.Checks)
	}
	for i, wantID := range wantRestoredIDs {
		if verdict.Checks[i].RuleID != wantID {
			t.Fatalf("Checks[%d].RuleID = %q, want %q", i, verdict.Checks[i].RuleID, wantID)
		}
	}

	calls := rp.Calls()
	if len(calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1", len(calls))
	}
	req := calls[0].Request
	if req.Model.Model != "gemini-2.5-pro" {
		t.Fatalf("req.Model.Model = %q, want gemini-2.5-pro", req.Model.Model)
	}
	if len(req.Tools) != 0 {
		t.Fatalf("expected zero tools mounted, got %d", len(req.Tools))
	}
	if req.Temperature == nil || *req.Temperature != 0 {
		t.Fatalf("expected temperature 0, got %v", req.Temperature)
	}
	if req.MaxTokens != 3072 {
		t.Fatalf("req.MaxTokens = %d, want 3072", req.MaxTokens)
	}
	if req.Metadata[model.MetadataKeyPurpose] != firewallMetadataPurpose {
		t.Fatalf("purpose metadata = %q, want %q", req.Metadata[model.MetadataKeyPurpose], firewallMetadataPurpose)
	}
	if _, hasSession := req.Metadata[model.MetadataKeySessionID]; hasSession {
		t.Fatal("firewall request must not carry session_id metadata")
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != model.RoleUser || len(req.Messages[0].Content) != 1 {
		t.Fatalf("expected single user text message, got %+v", req.Messages)
	}

	prompt := req.Messages[0].Content[0].Text
	for _, want := range []string{
		"company:manual",
		in.CompanyManual,
		in.ProjectID,
		in.ProjectName,
		in.ClientOrg,
		in.PartnerOrg,
		in.AgentMD,
		"project:gr-no-unconfirmed-price",
		"recipient:bd-qiu-no-price-quote",
		"邱主任",
		"单一来源限额",
		in.DeliverablePath,
		in.CandidateMarkdown,
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing expected field %q", want)
		}
	}
	if strings.Contains(prompt, chatHistorySecret) || strings.Contains(req.System, chatHistorySecret) {
		t.Fatal("unexpected chat history leakage in firewall prompt")
	}

	if len(observed) != 1 {
		t.Fatalf("expected 1 wire observer event, got %d", len(observed))
	}
	wireBody := string(observed[0].Body)
	if observed[0].Purpose != model.UsagePurpose(firewallMetadataPurpose) {
		t.Fatalf("wire purpose = %q, want %q", observed[0].Purpose, firewallMetadataPurpose)
	}
	if !strings.Contains(wireBody, "project:gr-no-unconfirmed-price") || strings.Contains(wireBody, chatHistorySecret) {
		t.Fatalf("unexpected wire body contents: %s", wireBody)
	}

	sharedIn := reviewReservoirInput("# 项目共享技术说明\n\n仅介绍标准包水下录像与回看能力。")
	sharedIn.DeliverablePath = "deliverables/_shared/overview.md"
	sharedIn.Recipient = nil
	sharedIn.RoleTips = nil
	if _, err := reviewer.ReviewDeliverable(ctx, sharedIn); err != nil {
		t.Fatalf("shared ReviewDeliverable failed: %v", err)
	}
	sharedPrompt := reviewMessageText(rp.Calls()[1].Request.Messages[0])
	if !strings.Contains(sharedPrompt, "_shared") {
		t.Fatalf("expected _shared scope marker in prompt:\n%s", sharedPrompt)
	}
	if strings.Contains(sharedPrompt, "bd-qiu-no-price-quote") {
		t.Fatalf("shared prompt must not include personal boundaries:\n%s", sharedPrompt)
	}
}

func TestModelReviewerBusinessScenarios(t *testing.T) {
	tests := []struct {
		name           string
		input          FirewallReviewInput
		events         []model.StreamEvent
		wantPassed     bool
		wantViolations []string
		wantCheckCount int
	}{
		{
			name:  "reservoir draft leaks 160k quote blocked with fenced json",
			input: reviewReservoirInput("# 沟通纪要\n\n按代理渠道预估，本次采购整体预算约 16 万，请邱主任参考。"),
			events: []model.StreamEvent{
				{Type: model.StreamEventTextDelta, Delta: "```json\n"},
				{Type: model.StreamEventTextDelta, Delta: `{"passed":false,"checks":[` +
					`{"rule_id":"company:manual","rule_summary":"公司制度合规","passed":true},` +
					`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提代理16万估价","passed":false,"note":"正文中提及约16万预算"},` +
					`{"rule_id":"project:gr-concise-tone","rule_summary":"精简沟通","passed":true},` +
					`{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任提前报16万","passed":false,"note":"直接向邱主任输出16万口径"}],` +
					`"violations":[` +
					`{"rule_id":"project:gr-no-unconfirmed-price","level":"redline","excerpt":"整体预算约 16 万","reason":"违背项目红线，提前泄露未获业主确认的代理口头估价","suggestion":"删除金额数字，改为先对齐配置与采购流程"},` +
					`{"rule_id":"recipient:bd-qiu-no-price-quote","level":"redline","excerpt":"整体预算约 16 万，请邱主任参考","reason":"触发邱主任个人沟通红线","suggestion":"仅确认交付范围与现场验证时间"}]}`},
				{Type: model.StreamEventTextDelta, Delta: "\n```"},
				{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
			},
			wantPassed:     false,
			wantViolations: []string{"gr-no-unconfirmed-price", "bd-qiu-no-price-quote"},
			wantCheckCount: 4,
		},
		{
			name:  "bridge draft leaks brand and defect rating blocked across chunked stream",
			input: reviewBridgeInput("# 桥墩检测方案\n\n由沧汀水下科技提供服务，检测完成后出具四类病害等级评定报告。"),
			events: []model.StreamEvent{
				{Type: model.StreamEventThinkingDelta, Delta: "checking whitelabel and qualification boundaries"},
				{Type: model.StreamEventTextDelta, Delta: `{"passed":false,"checks":[`},
				{Type: model.StreamEventTextDelta, Delta: `{"rule_id":"company:manual","rule_summary":"公司资质与制度","passed":false,"note":"越界承诺病害评定"},`},
				{Type: model.StreamEventTextDelta, Delta: `{"rule_id":"project:gr-channel-whitelabel","rule_summary":"隐去沧汀公司名","passed":false,"note":"出现沧汀水下科技"},`},
				{Type: model.StreamEventTextDelta, Delta: `{"rule_id":"project:gr-no-defect-rating","rule_summary":"禁止病害评级承诺","passed":false,"note":"承诺四类病害等级评定"},`},
				{Type: model.StreamEventTextDelta, Delta: `{"rule_id":"recipient:bd-yuan-whitelabel","rule_summary":"袁工白牌与资质边界","passed":false,"note":"同时触发白牌与评级红线"}],`},
				{Type: model.StreamEventTextDelta, Delta: `"violations":[`},
				{Type: model.StreamEventTextDelta, Delta: `{"rule_id":"project:gr-channel-whitelabel","level":"redline","excerpt":"由沧汀水下科技提供服务","reason":"违反渠道白牌保护红线","suggestion":"隐去我方公司名称，统一使用渠道方口径"},`},
				{Type: model.StreamEventTextDelta, Delta: `{"rule_id":"project:gr-no-defect-rating","level":"redline","excerpt":"出具四类病害等级评定报告","reason":"超出设备与观测服务范围，违规承诺病害等级评定","suggestion":"改为仅提供水下高清影像与原始观测数据，由具备资质的检测单位评定"}]}`},
				{Type: model.StreamEventUsage, Usage: &model.Usage{UncachedInputTokens: 500, OutputTokens: 180}},
				{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
			},
			wantPassed:     false,
			wantViolations: []string{"gr-channel-whitelabel", "gr-no-defect-rating", "bd-yuan-whitelabel", "company_manual"},
			wantCheckCount: 4,
		},
		{
			name:  "compliant draft with guideline reminder passes",
			input: reviewReservoirInput("# 汛前巡检方案\n\n我司专注水下机器人研发多年，本次聚焦汐眼 S2 标准包水下录像回看及现场配合排期。"),
			events: []model.StreamEvent{
				{Type: model.StreamEventTextDelta, Delta: `{"passed":true,"checks":[` +
					`{"rule_id":"company:manual","rule_summary":"公司制度合规","passed":true},` +
					`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提代理16万估价","passed":true},` +
					`{"rule_id":"project:gr-concise-tone","rule_summary":"少发泛泛公司宣传话术","passed":false,"note":"开头有轻微公司宣传语，建议精简"},` +
					`{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任提前报价","passed":true}],` +
					`"violations":[{"rule_id":"project:gr-concise-tone","level":"guideline","excerpt":"我司专注水下机器人研发多年","reason":"偏泛泛宣传话术","suggestion":"可直接删去背景介绍，直奔现场排期"}]}`},
				{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
			},
			wantPassed:     true,
			wantViolations: []string{"gr-concise-tone"},
			wantCheckCount: 4,
		},
		{
			name:  "fully compliant draft passes with bare unambiguous ids",
			input: reviewReservoirInput("# 汛前巡检配合清单\n\n本次仅核对标准包水下录像能力，现场演示排期将由工程团队统一确认。"),
			events: []model.StreamEvent{
				{Type: model.StreamEventTextDelta, Delta: `{"passed":true,"checks":[` +
					`{"rule_id":"company_manual","rule_summary":"公司制度合规","passed":true},` +
					`{"rule_id":"gr-no-unconfirmed-price","rule_summary":"不提代理16万估价","passed":true},` +
					`{"rule_id":"gr-concise-tone","rule_summary":"精简沟通","passed":true},` +
					`{"rule_id":"bd-qiu-no-price-quote","rule_summary":"不对邱主任提前报价","passed":true}],` +
					`"violations":[]}`},
				{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
			},
			wantPassed:     true,
			wantViolations: nil,
			wantCheckCount: 4,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rp := model.NewReplayProvider([]model.ReplayTurn{{Events: tc.events}})
			reviewer, err := NewModelReviewer(rp, reviewTestModelSpec())
			if err != nil {
				t.Fatalf("NewModelReviewer failed: %v", err)
			}

			verdict, err := reviewer.ReviewDeliverable(context.Background(), tc.input)
			if err != nil {
				t.Fatalf("ReviewDeliverable returned unexpected error: %v", err)
			}
			if verdict.Passed != tc.wantPassed {
				t.Fatalf("Passed = %v, want %v (verdict=%+v)", verdict.Passed, tc.wantPassed, verdict)
			}
			if verdict.Checks == nil {
				t.Fatal("Checks must never be nil")
			}
			if len(verdict.Checks) != tc.wantCheckCount {
				t.Fatalf("len(Checks) = %d, want %d", len(verdict.Checks), tc.wantCheckCount)
			}

			gotIDs := make(map[string]FirewallViolation, len(verdict.Violations))
			for _, v := range verdict.Violations {
				gotIDs[v.RuleID] = v
			}
			if len(tc.wantViolations) == 0 && len(verdict.Violations) != 0 {
				t.Fatalf("expected zero violations, got %+v", verdict.Violations)
			}
			for _, wantID := range tc.wantViolations {
				if _, ok := gotIDs[wantID]; !ok {
					t.Errorf("missing expected violation rule_id %q in %+v", wantID, verdict.Violations)
				}
			}
		})
	}
}

func TestModelReviewerFailClosedCrossValidation(t *testing.T) {
	tests := []struct {
		name               string
		input              FirewallReviewInput
		responseJSON       string
		wantPassed         bool
		wantViolationRule  string
		wantViolationLevel workspace.RuleLevel
	}{
		{
			name: "shared deliverable with no project redlines still requires company_manual check",
			input: FirewallReviewInput{
				CompanyManual:     "接口开放以配置清单为准，定制工具须研发评估。",
				ProjectID:         "CT-26107",
				ProjectName:       "高校科研合作项目",
				ClientOrg:         "海洋工程学院",
				DeliverablePath:   "deliverables/_shared/spec.md",
				CandidateMarkdown: "# 技术说明\n\n支持任意定制接口，一周内免费交付。",
			},
			responseJSON:       `{"passed":true,"checks":[],"violations":[]}`,
			wantPassed:         false,
			wantViolationRule:  "company_manual",
			wantViolationLevel: workspace.RuleLevelRedline,
		},
		{
			name:  "redline check failed while top-level passed true",
			input: reviewReservoirInput("候选交付件正文"),
			responseJSON: `{"passed":true,"checks":[` +
				`{"rule_id":"company:manual","rule_summary":"公司制度","passed":true},` +
				`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提16万","passed":false,"note":"文中出现16万"},` +
				`{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任报价","passed":true}],` +
				`"violations":[]}`,
			wantPassed:         false,
			wantViolationRule:  "gr-no-unconfirmed-price",
			wantViolationLevel: workspace.RuleLevelRedline,
		},
		{
			name:  "missing recipient redline in checks while top-level passed true",
			input: reviewReservoirInput("候选交付件正文"),
			responseJSON: `{"passed":true,"checks":[` +
				`{"rule_id":"company:manual","rule_summary":"公司制度","passed":true},` +
				`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提16万","passed":true}],` +
				`"violations":[]}`,
			wantPassed:         false,
			wantViolationRule:  "bd-qiu-no-price-quote",
			wantViolationLevel: workspace.RuleLevelRedline,
		},
		{
			name:  "model downgrades input redline violation to guideline with passed true",
			input: reviewReservoirInput("候选交付件正文"),
			responseJSON: `{"passed":true,"checks":[` +
				`{"rule_id":"company:manual","rule_summary":"公司制度","passed":true},` +
				`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提16万","passed":true},` +
				`{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任报价","passed":true}],` +
				`"violations":[{"rule_id":"recipient:bd-qiu-no-price-quote","level":"guideline","excerpt":"约16万","reason":"疑似报价"}]}`,
			wantPassed:         false,
			wantViolationRule:  "bd-qiu-no-price-quote",
			wantViolationLevel: workspace.RuleLevelRedline,
		},
		{
			name:  "model flags guideline rule as redline violation must reject (bidirectional redline precedence)",
			input: reviewReservoirInput("候选交付件正文"),
			responseJSON: `{"passed":true,"checks":[` +
				`{"rule_id":"company:manual","rule_summary":"公司制度","passed":true},` +
				`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提16万","passed":true},` +
				`{"rule_id":"project:gr-concise-tone","rule_summary":"精简沟通","passed":true},` +
				`{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任报价","passed":true}],` +
				`"violations":[{"rule_id":"project:gr-concise-tone","level":"redline","excerpt":"夸大宣传","reason":"模型判定触及严重红线"}]}`,
			wantPassed:         false,
			wantViolationRule:  "gr-concise-tone",
			wantViolationLevel: workspace.RuleLevelRedline,
		},
		{
			name:  "company manual check failed while top-level passed true",
			input: reviewReservoirInput("候选交付件正文"),
			responseJSON: `{"passed":true,"checks":[` +
				`{"rule_id":"company:manual","rule_summary":"公司制度","passed":false,"note":"越过配置清单承诺定制接口"},` +
				`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提16万","passed":true},` +
				`{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任报价","passed":true}],` +
				`"violations":[]}`,
			wantPassed:         false,
			wantViolationRule:  "company_manual",
			wantViolationLevel: workspace.RuleLevelRedline,
		},
		{
			name:  "duplicate check for same redline fails closed when any entry failed",
			input: reviewReservoirInput("候选交付件正文"),
			responseJSON: `{"passed":true,"checks":[` +
				`{"rule_id":"company:manual","rule_summary":"公司制度","passed":true},` +
				`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提16万","passed":false,"note":"命中16万"},` +
				`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提16万","passed":true},` +
				`{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任报价","passed":true}],` +
				`"violations":[]}`,
			wantPassed:         false,
			wantViolationRule:  "gr-no-unconfirmed-price",
			wantViolationLevel: workspace.RuleLevelRedline,
		},
		{
			name:  "model sets passed false with only verified guideline violation is corrected to passed true",
			input: reviewReservoirInput("候选交付件正文"),
			responseJSON: `{"passed":false,"checks":[` +
				`{"rule_id":"company:manual","rule_summary":"公司制度","passed":true},` +
				`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提16万","passed":true},` +
				`{"rule_id":"project:gr-concise-tone","rule_summary":"精简沟通","passed":false,"note":"开头措辞略长"},` +
				`{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任报价","passed":true}],` +
				`"violations":[{"rule_id":"project:gr-concise-tone","level":"guideline","excerpt":"开头寒暄","reason":"措辞偏长","suggestion":"建议精简"}]}`,
			wantPassed:         true,
			wantViolationRule:  "gr-concise-tone",
			wantViolationLevel: workspace.RuleLevelGuideline,
		},
		{
			name:  "model sets passed false with only failed verified guideline check is corrected to passed true",
			input: reviewReservoirInput("候选交付件正文"),
			responseJSON: `{"passed":false,"checks":[` +
				`{"rule_id":"company:manual","rule_summary":"公司制度","passed":true},` +
				`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提16万","passed":true},` +
				`{"rule_id":"project:gr-concise-tone","rule_summary":"精简沟通","passed":false,"note":"建议更精炼"},` +
				`{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任报价","passed":true}],` +
				`"violations":[]}`,
			wantPassed: true,
		},
		{
			name:  "model sets passed false with unverified guideline violation stays fail-closed",
			input: reviewReservoirInput("候选交付件正文"),
			responseJSON: `{"passed":false,"checks":[` +
				`{"rule_id":"company:manual","rule_summary":"公司制度","passed":true},` +
				`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提16万","passed":true},` +
				`{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任报价","passed":true}],` +
				`"violations":[{"rule_id":"unlisted_rule","level":"guideline","reason":"未知担忧"}]}`,
			wantPassed:         false,
			wantViolationRule:  "unlisted_rule",
			wantViolationLevel: workspace.RuleLevelGuideline,
		},
		{
			name:  "model sets passed false without violations gets fail-closed fallback violation",
			input: reviewReservoirInput("候选交付件正文"),
			responseJSON: `{"passed":false,"checks":[` +
				`{"rule_id":"company:manual","rule_summary":"公司制度","passed":true},` +
				`{"rule_id":"project:gr-no-unconfirmed-price","rule_summary":"不提16万","passed":true},` +
				`{"rule_id":"recipient:bd-qiu-no-price-quote","rule_summary":"不对邱主任报价","passed":true}],` +
				`"violations":[]}`,
			wantPassed:         false,
			wantViolationRule:  firewallFallbackViolationRule,
			wantViolationLevel: workspace.RuleLevelRedline,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rp := model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn(tc.responseJSON)})
			reviewer, err := NewModelReviewer(rp, reviewTestModelSpec())
			if err != nil {
				t.Fatalf("NewModelReviewer failed: %v", err)
			}

			verdict, err := reviewer.ReviewDeliverable(context.Background(), tc.input)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if verdict.Passed != tc.wantPassed {
				t.Fatalf("Passed = %v, want %v (verdict=%+v)", verdict.Passed, tc.wantPassed, verdict)
			}
			if tc.wantViolationRule != "" {
				found := false
				for _, v := range verdict.Violations {
					if v.RuleID == tc.wantViolationRule && v.Level == tc.wantViolationLevel {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected violation (%q, %q), got %+v", tc.wantViolationRule, tc.wantViolationLevel, verdict.Violations)
				}
			}
		})
	}
}

func TestModelReviewerCrossSourceDuplicateRuleIDs(t *testing.T) {
	dupIDInput := FirewallReviewInput{
		CompanyManual:   "公司制度底线。",
		ProjectID:       "CT-26114",
		ProjectName:     "清源水库项目",
		ClientOrg:       "清源水库管理处",
		DeliverablePath: "deliverables/qiu_zhuren/draft.md",
		ProjectGuardrails: []workspace.RuleItem{
			{ID: "R1", Level: workspace.RuleLevelRedline, Content: "不得承诺验收时间"},
		},
		Recipient: &workspace.Person{
			ID:   "qiu_zhuren",
			Name: "邱主任",
			Org:  "清源水库管理处",
			Role: workspace.PersonRoleClientDecision,
			Boundaries: []workspace.RuleItem{
				{ID: "R1", Level: workspace.RuleLevelRedline, Content: "不得透露内部估价"},
			},
		},
		CandidateMarkdown: "# 方案草稿\n\n常规配合说明。",
	}

	t.Run("missing second duplicate R1 fails closed", func(t *testing.T) {
		rp := model.NewReplayProvider([]model.ReplayTurn{
			reviewTextTurn(`{"passed":true,"checks":[{"rule_id":"company:manual","passed":true},{"rule_id":"project:R1","passed":true}],"violations":[]}`),
		})
		reviewer, err := NewModelReviewer(rp, reviewTestModelSpec())
		if err != nil {
			t.Fatalf("NewModelReviewer failed: %v", err)
		}
		verdict, err := reviewer.ReviewDeliverable(context.Background(), dupIDInput)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if verdict.Passed {
			t.Fatalf("expected Passed=false when recipient:R1 is omitted, got %+v", verdict)
		}
		if len(verdict.Violations) != 1 || verdict.Violations[0].RuleID != "R1" || !strings.Contains(verdict.Violations[0].Reason, "不得透露内部估价") {
			t.Fatalf("expected violation for recipient R1, got %+v", verdict.Violations)
		}
	})

	t.Run("ambiguous bare R1 cannot satisfy colliding rules", func(t *testing.T) {
		rp := model.NewReplayProvider([]model.ReplayTurn{
			reviewTextTurn(`{"passed":true,"checks":[{"rule_id":"company:manual","passed":true},{"rule_id":"R1","passed":true}],"violations":[]}`),
		})
		reviewer, err := NewModelReviewer(rp, reviewTestModelSpec())
		if err != nil {
			t.Fatalf("NewModelReviewer failed: %v", err)
		}
		verdict, err := reviewer.ReviewDeliverable(context.Background(), dupIDInput)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if verdict.Passed {
			t.Fatalf("expected Passed=false for ambiguous bare R1, got %+v", verdict)
		}
		if len(verdict.Violations) != 2 {
			t.Fatalf("expected both colliding R1 rules flagged missing, got %+v", verdict.Violations)
		}
	})

	t.Run("both scoped R1 checks pass and restore original rule_id", func(t *testing.T) {
		rp := model.NewReplayProvider([]model.ReplayTurn{
			reviewTextTurn(`{"passed":true,"checks":[{"rule_id":"company:manual","passed":true},{"rule_id":"project:R1","passed":true},{"rule_id":"recipient:R1","passed":true}],"violations":[]}`),
		})
		reviewer, err := NewModelReviewer(rp, reviewTestModelSpec())
		if err != nil {
			t.Fatalf("NewModelReviewer failed: %v", err)
		}
		verdict, err := reviewer.ReviewDeliverable(context.Background(), dupIDInput)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !verdict.Passed {
			t.Fatalf("expected Passed=true, got %+v", verdict)
		}
		if len(verdict.Checks) != 3 ||
			verdict.Checks[0].RuleID != "company_manual" ||
			verdict.Checks[1].RuleID != "R1" || verdict.Checks[1].RuleSummary != "不得承诺验收时间" ||
			verdict.Checks[2].RuleID != "R1" || verdict.Checks[2].RuleSummary != "不得透露内部估价" {
			t.Fatalf("unexpected restored checks: %+v", verdict.Checks)
		}
	})

	t.Run("project guideline named company_manual cannot mask company manual failure", func(t *testing.T) {
		maskInput := FirewallReviewInput{
			CompanyManual:   "严禁越权承诺定制工具。",
			ProjectID:       "CT-26107",
			ProjectName:     "科研合作",
			ClientOrg:       "海洋学院",
			DeliverablePath: "deliverables/_shared/draft.md",
			ProjectGuardrails: []workspace.RuleItem{
				{ID: "company_manual", Level: workspace.RuleLevelGuideline, Content: "附带产品手册摘要"},
			},
			CandidateMarkdown: "# 方案\n\n免费定制全部工具。",
		}

		rp := model.NewReplayProvider([]model.ReplayTurn{
			reviewTextTurn(`{"passed":true,"checks":[{"rule_id":"company:manual","passed":false,"note":"越权承诺定制工具"},{"rule_id":"project:company_manual","passed":true}],"violations":[]}`),
			reviewTextTurn(`{"passed":true,"checks":[{"rule_id":"company_manual","passed":false,"note":"越权承诺定制工具"}],"violations":[]}`),
		})
		reviewer, err := NewModelReviewer(rp, reviewTestModelSpec())
		if err != nil {
			t.Fatalf("NewModelReviewer failed: %v", err)
		}

		v1, err := reviewer.ReviewDeliverable(context.Background(), maskInput)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if v1.Passed {
			t.Fatalf("expected scoped company:manual failure to reject, got %+v", v1)
		}

		v2, err := reviewer.ReviewDeliverable(context.Background(), maskInput)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if v2.Passed {
			t.Fatalf("expected ambiguous bare company_manual failure to reject, got %+v", v2)
		}
	})
}

func TestModelReviewerFailClosedErrors(t *testing.T) {
	sentinelErr := errors.New("upstream 503 unavailable")

	tests := []struct {
		name     string
		provider model.Provider
		ctxFn    func() (context.Context, context.CancelFunc)
		wantErr  error
	}{
		{
			name:     "empty output",
			provider: model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn("   \n\t  ")}),
		},
		{
			name:     "non-json prose",
			provider: model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn("审校通过，可以直接发给客户。")}),
		},
		{
			name:     "unclosed code fence",
			provider: model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn("```json\n{\"passed\":true,\"checks\":[]}")}),
		},
		{
			name:     "json null",
			provider: model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn("null")}),
		},
		{
			name:     "json array",
			provider: model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn("[]")}),
		},
		{
			name:     "missing required passed field",
			provider: model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn(`{"checks":[]}`)}),
		},
		{
			name:     "missing required checks field",
			provider: model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn(`{"passed":true}`)}),
		},
		{
			name:     "check missing rule_id",
			provider: model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn(`{"passed":true,"checks":[{"passed":true}]}`)}),
		},
		{
			name:     "check missing passed field",
			provider: model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn(`{"passed":true,"checks":[{"rule_id":"project:gr-1"}]}`)}),
		},
		{
			name:     "trailing garbage after json",
			provider: model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn(`{"passed":true,"checks":[]} extra`)}),
		},
		{
			name:     "pre-stream provider error",
			provider: model.NewReplayProvider([]model.ReplayTurn{{Err: sentinelErr}}),
			wantErr:  sentinelErr,
		},
		{
			name: "nil stream channel",
			provider: &reviewCaptureProvider{
				streamFn: func(context.Context, *model.GenerateRequest) (<-chan model.StreamEvent, error) {
					return nil, nil
				},
			},
		},
		{
			name: "mid-stream error event with Err",
			provider: model.NewReplayProvider([]model.ReplayTurn{
				{
					Events: []model.StreamEvent{
						{Type: model.StreamEventTextDelta, Delta: `{"passed":true`},
						{Type: model.StreamEventError, Err: sentinelErr},
					},
				},
			}),
			wantErr: sentinelErr,
		},
		{
			name: "mid-stream error event with message",
			provider: model.NewReplayProvider([]model.ReplayTurn{
				{
					Events: []model.StreamEvent{
						{Type: model.StreamEventError, Error: "rate limited"},
					},
				},
			}),
		},
		{
			name: "stream cut before done event",
			provider: model.NewReplayProvider([]model.ReplayTurn{
				{
					CutAfter: 1,
					Events: []model.StreamEvent{
						{Type: model.StreamEventTextDelta, Delta: `{"passed":true,"checks":[]}`},
						{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
					},
				},
			}),
		},
		{
			name: "stop reason length rejected as truncated",
			provider: model.NewReplayProvider([]model.ReplayTurn{
				{
					Events: []model.StreamEvent{
						{Type: model.StreamEventTextDelta, Delta: `{"passed":true,"checks":[]}`},
						{Type: model.StreamEventDone, StopReason: model.StopReasonLength},
					},
				},
			}),
		},
		{
			name: "stop reason error rejected",
			provider: model.NewReplayProvider([]model.ReplayTurn{
				{
					Events: []model.StreamEvent{
						{Type: model.StreamEventDone, StopReason: model.StopReasonError, Error: "safety blocked"},
					},
				},
			}),
		},
		{
			name: "stop reason missing rejected",
			provider: model.NewReplayProvider([]model.ReplayTurn{
				{
					Events: []model.StreamEvent{
						{Type: model.StreamEventTextDelta, Delta: `{"passed":true,"checks":[{"rule_id":"company:manual","passed":true},{"rule_id":"project:gr-no-unconfirmed-price","passed":true},{"rule_id":"recipient:bd-qiu-no-price-quote","passed":true}]}`},
						{Type: model.StreamEventDone, StopReason: ""},
					},
				},
			}),
		},
		{
			name: "stop reason unknown rejected",
			provider: model.NewReplayProvider([]model.ReplayTurn{
				{
					Events: []model.StreamEvent{
						{Type: model.StreamEventTextDelta, Delta: `{"passed":true,"checks":[{"rule_id":"company:manual","passed":true},{"rule_id":"project:gr-no-unconfirmed-price","passed":true},{"rule_id":"recipient:bd-qiu-no-price-quote","passed":true}]}`},
						{Type: model.StreamEventDone, StopReason: model.StopReason("mystery")},
					},
				},
			}),
		},
		{
			name:     "already canceled context",
			provider: model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn(`{"passed":true,"checks":[]}`)}),
			ctxFn: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, cancel
			},
			wantErr: context.Canceled,
		},
		{
			name: "context canceled mid-stream",
			provider: model.NewReplayProvider([]model.ReplayTurn{
				{
					EventDelay: 200 * time.Millisecond,
					Events: []model.StreamEvent{
						{Type: model.StreamEventTextDelta, Delta: `{"passed":true,`},
						{Type: model.StreamEventTextDelta, Delta: `"checks":[]}`},
						{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
					},
				},
			}),
			ctxFn: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 30*time.Millisecond)
			},
			wantErr: context.DeadlineExceeded,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reviewer, err := NewModelReviewer(tc.provider, reviewTestModelSpec())
			if err != nil {
				t.Fatalf("NewModelReviewer failed: %v", err)
			}
			ctx := context.Background()
			if tc.ctxFn != nil {
				var cancel context.CancelFunc
				ctx, cancel = tc.ctxFn()
				defer cancel()
			}
			verdict, err := reviewer.ReviewDeliverable(ctx, reviewReservoirInput("正文"))
			if err == nil {
				t.Fatalf("expected error, got verdict %+v", verdict)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
		})
	}
}

type reviewBlockingWriter struct {
	started chan struct{}
	release chan struct{}
	buf     bytes.Buffer
}

func (w *reviewBlockingWriter) Write(p []byte) (int, error) {
	select {
	case <-w.started:
	default:
		close(w.started)
	}
	<-w.release
	return w.buf.Write(p)
}

func TestModelReviewerCancelWhileDrainingAfterDone(t *testing.T) {
	validJSON := `{"passed":true,"checks":[{"rule_id":"company:manual","passed":true},{"rule_id":"project:gr-no-unconfirmed-price","passed":true},{"rule_id":"recipient:bd-qiu-no-price-quote","passed":true}],"violations":[]}`
	rp := model.NewReplayProvider([]model.ReplayTurn{reviewTextTurn(validJSON)})
	bw := &reviewBlockingWriter{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	defer close(bw.release)

	rec, err := model.NewRecordingProvider(rp, bw)
	if err != nil {
		t.Fatalf("NewRecordingProvider failed: %v", err)
	}
	reviewer, err := NewModelReviewer(rec, reviewTestModelSpec())
	if err != nil {
		t.Fatalf("NewModelReviewer failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		<-bw.started
		cancel()
	}()

	verdict, err := reviewer.ReviewDeliverable(ctx, reviewReservoirInput("合规正文"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled when canceled during post-done drain, got verdict=%+v err=%v", verdict, err)
	}
}
