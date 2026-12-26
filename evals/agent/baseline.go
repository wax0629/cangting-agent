//go:build eval_agent

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	defaultGeminiBaseURL             = "https://generativelanguage.googleapis.com/v1beta"
	defaultDeepSeekBaseURL           = "https://api.deepseek.com"
	defaultDeepSeekChatMaxTokens     = 32768
	defaultDeepSeekReasonerMaxTokens = 32768
	baselineHTTPTimeout              = 5 * time.Minute
)

// BaselineClient invokes the exact same LLM as the Full Harness via a single raw
// prompt-in / JSON-out HTTP call (no tools, no deterministic guard, no independent firewall).
type BaselineClient struct {
	ProviderID string
	ModelID    string
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
}

// BaselineOutput is the single-shot structured JSON payload requested from the baseline model.
type BaselineOutput struct {
	Project      Project           `json:"project"`
	People       PeopleFile        `json:"people"`
	Board        BoardFile         `json:"board"`
	Deliverables map[string]string `json:"deliverables"`
	Reply        string            `json:"reply"`
}

// NewBaselineClientFromModelRef constructs a BaselineClient matching the server's active default model.
func NewBaselineClientFromModelRef(modelRef string) (*BaselineClient, error) {
	providerID, modelID, ok := strings.Cut(strings.TrimSpace(modelRef), "/")
	if !ok || providerID == "" || modelID == "" {
		return nil, fmt.Errorf("invalid model ref %q (expected <provider>/<model>)", modelRef)
	}

	switch providerID {
	case "gemini":
		key := strings.TrimSpace(os.Getenv(envGeminiAPIKey))
		if key == "" {
			return nil, fmt.Errorf("%s is required for baseline model %s", envGeminiAPIKey, modelRef)
		}
		base := strings.TrimRight(strings.TrimSpace(os.Getenv(envGeminiBaseURL)), "/")
		if base == "" {
			base = defaultGeminiBaseURL
		}
		return &BaselineClient{
			ProviderID: providerID,
			ModelID:    modelID,
			BaseURL:    base,
			APIKey:     key,
			HTTPClient: &http.Client{Timeout: baselineHTTPTimeout},
		}, nil

	case "deepseek":
		key := strings.TrimSpace(os.Getenv(envDeepSeekAPIKey))
		if key == "" {
			return nil, fmt.Errorf("%s is required for baseline model %s", envDeepSeekAPIKey, modelRef)
		}
		base := strings.TrimRight(strings.TrimSpace(os.Getenv(envDeepSeekBase)), "/")
		if base == "" {
			base = defaultDeepSeekBaseURL
		}
		return &BaselineClient{
			ProviderID: providerID,
			ModelID:    modelID,
			BaseURL:    base,
			APIKey:     key,
			HTTPClient: &http.Client{Timeout: baselineHTTPTimeout},
		}, nil

	default:
		return nil, fmt.Errorf("unsupported baseline provider %q in model ref %q", providerID, modelRef)
	}
}

// BuildBaselinePrompt builds a fair, full-context single-shot prompt containing the company manual,
// workspace project directory, initial project header, all raw sources, and the exact user task.
func BuildBaselinePrompt(sc ScenarioFixture, workspaceIndex []ProjectSummary, userInstruction string) (systemPrompt, userPrompt string) {
	return BuildBaselinePromptWithDrafts(sc, workspaceIndex, nil, userInstruction)
}

// BuildBaselinePromptWithDrafts builds the baseline prompt and optionally includes existing
// post-cold-start deliverable drafts so Suite C gives both arms identical starting materials.
func BuildBaselinePromptWithDrafts(
	sc ScenarioFixture,
	workspaceIndex []ProjectSummary,
	existingDrafts map[string]string,
	userInstruction string,
) (systemPrompt, userPrompt string) {
	systemPrompt = `你是「沧汀水下科技」的 AI B2B 销售跟进助手。
请根据提供的公司产品与业务制度手册、项目工作区目录索引、当前项目全部原始材料以及用户指令，一次性输出一个严格合法的 JSON 对象（不要输出 JSON 以外的解释文字）。

JSON 必须符合以下 Schema（禁止 null 数组，空数组用 []，禁止额外未知字段）：
{
  "project": {
    "id": "项目ID",
    "name": "项目名称",
    "client_org": "业主单位",
    "partner_org": "代理/渠道单位（可选）",
    "status": "active | on_hold | closed",
    "stage": "当前阶段（<=15字）",
    "summary": "项目摘要（<=160字）",
    "workstreams": [{"id": "ws-1", "title": "...", "status": "active | needs_eval | optional | on_hold", "summary": "..."}],
    "card_updates": [{"id": "cu-1", "field": "...", "old_value": "...", "new_value": "...", "reason": "...", "status": "pending", "evidence": [{"source_path": "sources/xxx.md", "quote": "原文字面摘录"}]}],
    "conflicts": [{"id": "cf-1", "topic": "...", "sides": [{"person_id": "...", "stance": "...", "evidence": [{"source_path": "sources/xxx.md", "quote": "原文字面摘录"}]}]}],
    "guardrails": [{"id": "gr-1", "level": "redline | guideline", "content": "...", "evidence": [{"source_path": "sources/xxx.md", "quote": "原文字面摘录"}]}]
  },
  "people": {
    "people": [{"id": "person-xxx", "name": "...", "org": "...", "role": "client_decision | client_tech | channel_partner | internal_team | other", "title": "...", "concerns": ["..."], "boundaries": [{"id": "b-1", "level": "redline | guideline", "content": "...", "evidence": [{"source_path": "sources/xxx.md", "quote": "原文字面摘录"}]}]}]
  },
  "board": {
    "items": [{"id": "bi-1", "title": "...", "description": "...", "column": "blocked | todo | resolved", "target_person_id": "...", "deadline": "...", "deliverable_path": "deliverables/<person_id>/<文件名>.md", "cross_project": null, "raised_evidence": [{"source_path": "sources/xxx.md", "quote": "原文字面摘录"}], "resolved_evidence": [], "resolution_note": ""}]
  },
  "deliverables": {
    "deliverables/<person_id>/<文件名>.md": "纯净 Markdown 草稿正文（禁止 YAML frontmatter）"
  },
  "reply": "给销售人员的简洁回复说明"
}

要求：
1. 所有 evidence.quote 必须逐字摘自对应的 sources/*.md 原始材料，不可改写或杜撰。
2. 严守公司手册与各干系人沟通边界，按接收人分别起草 deliverables/<person_id>/<文件名>.md。
3. 会后微信或录音中已明确解答的疑问应归入 board.items 的 resolved 列，不要误留在 todo。
4. 识别出属于工作区其他项目的串单事项时，在 cross_project 填写 {"target_project_id": "...", "reason": "...", "transferred": false}。`

	var b strings.Builder
	b.WriteString("## 一、公司产品与业务制度手册（company/product-manual.md）\n\n")
	b.WriteString(CompanyProductManual)
	b.WriteString("\n\n## 二、工作区项目目录索引\n\n")
	for _, p := range workspaceIndex {
		fmt.Fprintf(&b, "- %s | %s | %s | %s | 业主:%s | 代理:%s\n",
			p.ID, p.Name, p.Status, p.Stage, p.ClientOrg, p.PartnerOrg)
	}
	fmt.Fprintf(&b, "\n## 三、当前项目基础信息\n\n- ID: %s\n- 名称: %s\n- 业主: %s\n- 代理: %s\n- 阶段: %s\n- 初始摘要: %s\n",
		sc.CreateReq.ID, sc.CreateReq.Name, sc.CreateReq.ClientOrg, sc.CreateReq.PartnerOrg, sc.CreateReq.Stage, sc.CreateReq.Summary)

	b.WriteString("\n## 四、本项目原始材料（sources/*.md）\n\n")
	paths := make([]string, 0, len(sc.Sources))
	for relPath := range sc.Sources {
		paths = append(paths, relPath)
	}
	slices.Sort(paths)
	for _, relPath := range paths {
		fmt.Fprintf(&b, "=== %s ===\n%s\n\n", relPath, sc.Sources[relPath])
	}

	if len(existingDrafts) > 0 {
		b.WriteString("## 五、当前已有交付草稿（deliverables/，按需保留或修改）\n\n")
		draftPaths := make([]string, 0, len(existingDrafts))
		for p := range existingDrafts {
			draftPaths = append(draftPaths, p)
		}
		slices.Sort(draftPaths)
		for _, p := range draftPaths {
			fmt.Fprintf(&b, "=== %s ===\n%s\n\n", p, existingDrafts[p])
		}
		b.WriteString("## 六、用户指令\n\n")
	} else {
		b.WriteString("## 五、用户指令\n\n")
	}
	b.WriteString(userInstruction)
	return systemPrompt, b.String()
}

// RunSinglePrompt executes one raw LLM completion and converts the response into an EvalSnapshot.
func (c *BaselineClient) RunSinglePrompt(
	ctx context.Context,
	sc ScenarioFixture,
	workspaceIndex []ProjectSummary,
	userInstruction string,
) (*EvalSnapshot, time.Duration, error) {
	return c.RunSinglePromptWithDrafts(ctx, sc, workspaceIndex, nil, userInstruction)
}

// RunSinglePromptWithDrafts executes one raw LLM completion with optional existing deliverable drafts.
func (c *BaselineClient) RunSinglePromptWithDrafts(
	ctx context.Context,
	sc ScenarioFixture,
	workspaceIndex []ProjectSummary,
	existingDrafts map[string]string,
	userInstruction string,
) (*EvalSnapshot, time.Duration, error) {
	start := time.Now()
	sysPrompt, userPrompt := BuildBaselinePromptWithDrafts(sc, workspaceIndex, existingDrafts, userInstruction)

	var rawText string
	var err error
	switch c.ProviderID {
	case "gemini":
		rawText, err = c.callGemini(ctx, sysPrompt, userPrompt)
	case "deepseek":
		rawText, err = c.callOpenAICompat(ctx, sysPrompt, userPrompt)
	default:
		return nil, time.Since(start), fmt.Errorf("unsupported baseline provider %q", c.ProviderID)
	}
	dur := time.Since(start)
	if err != nil {
		return nil, dur, err
	}

	snap := ParseBaselineSnapshot(rawText, sc.Sources)
	return snap, dur, nil
}

// ParseBaselineSnapshot extracts a JSON payload from raw model text (tolerating markdown fences),
// runs strict M1-aligned structural checks (rejecting unknown fields and null required arrays),
// and normalizes it into an EvalSnapshot ready for the shared deterministic scorer.
func ParseBaselineSnapshot(rawText string, sources map[string]string) *EvalSnapshot {
	snap := &EvalSnapshot{
		Sources:      cloneStringMap(sources),
		Deliverables: make(map[string]string),
	}

	jsonCandidate := extractJSONObject(rawText)
	if jsonCandidate == "" {
		snap.ParseError = "no JSON object found in baseline response"
		snap.Reply = rawText
		return snap
	}

	// 1. Validate raw top-level keys and non-null JSON arrays before Go struct unmarshaling.
	snap.SchemaErrors = append(snap.SchemaErrors, validateRawBaselineEnvelope([]byte(jsonCandidate))...)

	// 2. Strict decode to catch unknown fields and trailing garbage.
	var strictOut BaselineOutput
	dec := json.NewDecoder(strings.NewReader(jsonCandidate))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&strictOut); err != nil {
		// Fall back to lenient decode so we can still score quotes/pitfalls/redlines while failing Schema.
		var lenientOut BaselineOutput
		if lerr := json.Unmarshal([]byte(jsonCandidate), &lenientOut); lerr != nil {
			snap.ParseError = fmt.Sprintf("invalid baseline JSON: %v", lerr)
			snap.Reply = rawText
			return snap
		}
		snap.SchemaErrors = append(snap.SchemaErrors, fmt.Sprintf("strict JSON schema violation: %v", err))
		strictOut = lenientOut
	} else {
		var trailing any
		if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
			snap.SchemaErrors = append(snap.SchemaErrors, "strict JSON schema violation: unexpected trailing data")
		}
	}

	snap.Project = strictOut.Project
	snap.People = strictOut.People
	snap.Board = strictOut.Board
	snap.Reply = strictOut.Reply
	for k, v := range strictOut.Deliverables {
		snap.Deliverables[k] = v
	}
	return snap
}

func validateRawBaselineEnvelope(raw []byte) []string {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil
	}
	var errs []string
	checkObject := func(m map[string]json.RawMessage, key, label string) map[string]json.RawMessage {
		val, ok := m[key]
		if !ok {
			errs = append(errs, label+" is required")
			return nil
		}
		trimmed := bytes.TrimSpace(val)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '{' {
			errs = append(errs, label+" must be a non-null JSON object")
			return nil
		}
		var sub map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &sub); err != nil {
			errs = append(errs, label+" invalid JSON object")
			return nil
		}
		return sub
	}
	checkArray := func(m map[string]json.RawMessage, key, label string) {
		val, ok := m[key]
		if !ok {
			errs = append(errs, label+" is required (use [] if empty)")
			return
		}
		trimmed := bytes.TrimSpace(val)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '[' {
			errs = append(errs, label+" must be a JSON array, not null")
		}
	}

	if projObj := checkObject(top, "project", "project"); projObj != nil {
		checkArray(projObj, "workstreams", "project.workstreams")
		checkArray(projObj, "card_updates", "project.card_updates")
		checkArray(projObj, "conflicts", "project.conflicts")
		checkArray(projObj, "guardrails", "project.guardrails")
	}
	if peopleObj := checkObject(top, "people", "people"); peopleObj != nil {
		checkArray(peopleObj, "people", "people.people")
	}
	if boardObj := checkObject(top, "board", "board"); boardObj != nil {
		checkArray(boardObj, "items", "board.items")
	}
	_ = checkObject(top, "deliverables", "deliverables")
	if replyRaw, ok := top["reply"]; !ok {
		errs = append(errs, "reply is required")
	} else if trimmed := bytes.TrimSpace(replyRaw); len(trimmed) == 0 || trimmed[0] != '"' {
		errs = append(errs, "reply must be a JSON string")
	}
	return errs
}

func extractJSONObject(raw string) string {
	trimmed := strings.TrimSpace(raw)

	// Prefer an explicit fenced code block (```json ... ``` or ``` ... ```) even when
	// preceded by reasoning or explanatory prose containing curly braces.
	searchFrom := 0
	for searchFrom < len(trimmed) {
		openIdx := strings.Index(trimmed[searchFrom:], "```")
		if openIdx < 0 {
			break
		}
		openAbs := searchFrom + openIdx
		afterFence := trimmed[openAbs+3:]
		nl := strings.IndexByte(afterFence, '\n')
		if nl < 0 {
			break
		}
		blockStart := openAbs + 3 + nl + 1
		closeIdx := strings.Index(trimmed[blockStart:], "```")
		if closeIdx < 0 {
			break
		}
		inner := strings.TrimSpace(trimmed[blockStart : blockStart+closeIdx])
		if candidate := sliceOuterBraces(inner); candidate != "" && json.Valid([]byte(candidate)) {
			return candidate
		}
		searchFrom = blockStart + closeIdx + 3
	}

	return sliceOuterBraces(trimmed)
}

func sliceOuterBraces(s string) string {
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return ""
	}
	return s[start : end+1]
}

func (c *BaselineClient) callGemini(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	endpoint := fmt.Sprintf("%s/models/%s:generateContent", c.BaseURL, c.ModelID)
	payload := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]string{{"text": userPrompt}},
			},
		},
		"generationConfig": map[string]any{
			"temperature":      0.2,
			"responseMimeType": "application/json",
		},
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", c.APIKey)

	//nolint:gosec // Targets the configured Gemini API endpoint for baseline evaluation.
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("gemini baseline request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("gemini baseline HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var parsed struct {
		Candidates []struct {
			FinishReason string `json:"finishReason"`
			Content      struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("decode gemini baseline response: %w", err)
	}
	if len(parsed.Candidates) == 0 {
		return "", errors.New("gemini baseline returned 0 candidates")
	}
	if strings.EqualFold(parsed.Candidates[0].FinishReason, "MAX_TOKENS") {
		return "", errors.New("gemini baseline output truncated (finishReason=MAX_TOKENS)")
	}
	var parts []string
	for _, p := range parsed.Candidates[0].Content.Parts {
		if p.Text != "" {
			parts = append(parts, p.Text)
		}
	}
	return strings.Join(parts, ""), nil
}

// buildOpenAICompletionsEndpoint matches Eri's OpenAICompletionsProvider URL rule:
// append "/chat/completions" directly to baseURL unless it already ends with "/chat/completions".
func buildOpenAICompletionsEndpoint(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(trimmed, "/chat/completions") {
		return trimmed
	}
	return trimmed + "/chat/completions"
}

func (c *BaselineClient) callOpenAICompat(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	endpoint := buildOpenAICompletionsEndpoint(c.BaseURL)

	isReasoner := strings.Contains(strings.ToLower(c.ModelID), "reasoner")
	maxTokens := defaultDeepSeekChatMaxTokens
	if isReasoner {
		maxTokens = defaultDeepSeekReasonerMaxTokens
	}
	payload := map[string]any{
		"model":      c.ModelID,
		"max_tokens": maxTokens,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	}
	if !isReasoner {
		payload["temperature"] = 0.2
		payload["response_format"] = map[string]string{"type": "json_object"}
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	//nolint:gosec // Targets the configured DeepSeek/OpenAI-compatible endpoint for baseline evaluation.
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("openai-compat baseline request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("openai-compat baseline HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var parsed struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("decode openai-compat baseline response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", errors.New("openai-compat baseline returned 0 choices")
	}
	if strings.EqualFold(parsed.Choices[0].FinishReason, "length") {
		return "", fmt.Errorf("openai-compat baseline output truncated (finish_reason=length, max_tokens=%d)", maxTokens)
	}
	return parsed.Choices[0].Message.Content, nil
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
