package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/cangting-agent/internal/server"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/cangting-agent/internal/workspace/seed"
	"github.com/wax0629/eri/pkg/core/model"
)

type httpResult struct {
	status int
	header http.Header
	body   []byte
}

type testEnv struct {
	t      *testing.T
	mgr    *workspace.Manager
	srv    *server.Server
	httpTS *httptest.Server
}

type stubSessionBackend struct {
	fn func(ctx context.Context, projectID string) (any, error)
}

func (s *stubSessionBackend) GetProjectSession(ctx context.Context, projectID string) (any, error) {
	return s.fn(ctx, projectID)
}

func newSeededTestEnv(t *testing.T, opts ...func(*server.Config)) *testEnv {
	t.Helper()
	dir := t.TempDir()
	if _, err := seed.EnsureInitialized(dir); err != nil {
		t.Fatalf("seed.EnsureInitialized: %v", err)
	}
	return newTestEnvFromDir(t, dir, opts...)
}

func newEmptyTestEnv(t *testing.T, opts ...func(*server.Config)) *testEnv {
	t.Helper()
	return newTestEnvFromDir(t, t.TempDir(), opts...)
}

func newTestEnvFromDir(t *testing.T, dir string, opts ...func(*server.Config)) *testEnv {
	t.Helper()
	mgr, err := workspace.New(dir)
	if err != nil {
		t.Fatalf("workspace.New: %v", err)
	}
	fixedNow := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	cfg := server.Config{
		Workspace: mgr,
		Now:       func() time.Time { return fixedNow },
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	srv, err := server.New(cfg)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return &testEnv{
		t:      t,
		mgr:    mgr,
		srv:    srv,
		httpTS: ts,
	}
}

func (e *testEnv) doJSON(method, reqPath string, body any) httpResult {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			r = strings.NewReader(v)
		case []byte:
			r = bytes.NewReader(v)
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				e.t.Fatalf("marshal request body: %v", err)
			}
			r = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequestWithContext(context.Background(), method, e.httpTS.URL+reqPath, r)
	if err != nil {
		e.t.Fatalf("NewRequest: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := e.httpTS.Client().Do(req)
	if err != nil {
		e.t.Fatalf("%s %s failed: %v", method, reqPath, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read response body: %v", err)
	}
	return httpResult{
		status: resp.StatusCode,
		header: resp.Header.Clone(),
		body:   raw,
	}
}

func assertErrorEnvelope(t *testing.T, res httpResult, wantStatus int, wantCode string) server.ErrorResponse {
	t.Helper()
	if res.status != wantStatus {
		t.Fatalf("status = %d, want %d; body=%s", res.status, wantStatus, string(res.body))
	}
	if ct := res.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var env server.ErrorResponse
	if err := json.Unmarshal(res.body, &env); err != nil {
		t.Fatalf("decode error envelope %q: %v", string(res.body), err)
	}
	if env.Error.Code != wantCode {
		t.Fatalf("error.code = %q, want %q (message=%q)", env.Error.Code, wantCode, env.Error.Message)
	}
	if strings.TrimSpace(env.Error.Message) == "" {
		t.Fatalf("error.message must not be empty")
	}
	return env
}

func decodeBody[T any](t *testing.T, res httpResult, wantStatus int) T {
	t.Helper()
	if res.status != wantStatus {
		t.Fatalf("status = %d, want %d; body=%s", res.status, wantStatus, string(res.body))
	}
	if ct := res.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var out T
	if err := json.Unmarshal(res.body, &out); err != nil {
		t.Fatalf("unmarshal %T from %q: %v", out, string(res.body), err)
	}
	return out
}

func TestServerConfigValidation(t *testing.T) {
	if _, err := server.New(server.Config{}); err == nil {
		t.Fatal("expected error when Workspace is nil")
	}

	var nilReviewer *guard.ModelReviewer
	var nilBackend *stubSessionBackend
	env := newSeededTestEnv(t, func(cfg *server.Config) {
		cfg.Reviewer = nilReviewer
		cfg.Agent = nilBackend
	})

	res := env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
	detail := decodeBody[server.ProjectDetailResponse](t, res, http.StatusOK)
	if detail.Session != nil {
		t.Fatalf("expected nil session for typed-nil backend, got %#v", detail.Session)
	}

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", map[string]string{
		"path": "deliverables/person-qiu/复查配合资料与到场确认单.md",
	})
	assertErrorEnvelope(t, res, http.StatusServiceUnavailable, server.ErrCodeModelUnavailable)
}

func TestHealthzAndCompanyManual(t *testing.T) {
	env := newSeededTestEnv(t)

	res := env.doJSON(http.MethodGet, "/healthz", nil)
	health := decodeBody[server.HealthResponse](t, res, http.StatusOK)
	if health.Status != "ok" {
		t.Fatalf("health status = %q, want ok", health.Status)
	}

	res = env.doJSON(http.MethodPost, "/healthz", nil)
	assertErrorEnvelope(t, res, http.StatusMethodNotAllowed, server.ErrCodeInvalidInput)

	res = env.doJSON(http.MethodGet, "/api/company/manual", nil)
	manual := decodeBody[server.CompanyManualResponse](t, res, http.StatusOK)
	if manual.Path != "company/product-manual.md" {
		t.Fatalf("manual path = %q", manual.Path)
	}
	if !strings.HasPrefix(manual.Version, "sha256:") || len(manual.Version) != len("sha256:")+16 {
		t.Fatalf("unexpected version format %q", manual.Version)
	}
	if strings.TrimSpace(manual.Content) == "" {
		t.Fatal("expected non-empty seeded manual")
	}

	updatedText := "# 沧汀产品与业务制度手册（人工更新版）\n\n仅授权清单内接口可对外说明。\n"
	res = env.doJSON(http.MethodPut, "/api/company/manual", map[string]string{"content": updatedText})
	updated := decodeBody[server.CompanyManualResponse](t, res, http.StatusOK)
	if updated.Content != updatedText || updated.Version == manual.Version {
		t.Fatalf("expected updated content and version, got %+v", updated)
	}

	t.Run("invalid manual inputs", func(t *testing.T) {
		cases := []struct {
			name string
			body any
		}{
			{"empty object", `{}`},
			{"blank content", map[string]string{"content": "   \n\t "}},
			{"unknown field", `{"content":"# ok","extra":1}`},
			{"nul byte", map[string]string{"content": "abc\x00def"}},
			{"invalid json", `{not-json`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res := env.doJSON(http.MethodPut, "/api/company/manual", tc.body)
				assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)
			})
		}
	})

	emptyEnv := newEmptyTestEnv(t)
	res = emptyEnv.doJSON(http.MethodGet, "/api/company/manual", nil)
	assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)
}

func TestProjectsListCreateAndBundle(t *testing.T) {
	emptyEnv := newEmptyTestEnv(t)
	res := emptyEnv.doJSON(http.MethodGet, "/api/projects", nil)
	if res.status != http.StatusOK || !strings.Contains(string(res.body), `"projects":[]`) {
		t.Fatalf("expected empty JSON array for empty workspace, status=%d body=%s", res.status, string(res.body))
	}

	res = emptyEnv.doJSON(http.MethodPost, "/api/projects", workspace.CreateProjectInput{
		Name:      "东港码头巡检",
		ClientOrg: "东港务局",
	})
	createdEmpty := decodeBody[server.ProjectResponse](t, res, http.StatusCreated)
	if !strings.HasPrefix(createdEmpty.Project.ID, "CT-") {
		t.Fatalf("expected auto-generated CT- ID, got %q", createdEmpty.Project.ID)
	}

	env := newSeededTestEnv(t)
	res = env.doJSON(http.MethodGet, "/api/projects", nil)
	list := decodeBody[server.ProjectListResponse](t, res, http.StatusOK)
	if len(list.Projects) != 3 || list.Projects[0].ID != "CT-26114" {
		t.Fatalf("unexpected seeded project list: %+v", list.Projects)
	}

	res = env.doJSON(http.MethodPost, "/api/projects", workspace.CreateProjectInput{
		Name:      "新建水下测绘项目",
		ClientOrg: "长江航道局",
		Stage:     "立项对接",
	})
	created := decodeBody[server.ProjectResponse](t, res, http.StatusCreated)
	if created.Project.ID != "CT-26115" {
		t.Fatalf("auto-incremented ID = %q, want CT-26115", created.Project.ID)
	}

	res = env.doJSON(http.MethodPost, "/api/projects", workspace.CreateProjectInput{
		ID:        "CT-26114",
		Name:      "重复编号",
		ClientOrg: "测试客户",
	})
	assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeConflict)

	t.Run("invalid create inputs", func(t *testing.T) {
		cases := []struct {
			name string
			in   workspace.CreateProjectInput
		}{
			{"missing name", workspace.CreateProjectInput{ClientOrg: "客户"}},
			{"missing client_org", workspace.CreateProjectInput{Name: "项目"}},
			{"invalid status", workspace.CreateProjectInput{Name: "项目", ClientOrg: "客户", Status: "invalid"}},
			{"stage too long", workspace.CreateProjectInput{Name: "项目", ClientOrg: "客户", Stage: "这是一个超过十五个字符限制的项目阶段"}},
			{"path escape id", workspace.CreateProjectInput{ID: "../escape", Name: "项目", ClientOrg: "客户"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res := env.doJSON(http.MethodPost, "/api/projects", tc.in)
				assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)
			})
		}
	})

	res = env.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
	detail := decodeBody[server.ProjectDetailResponse](t, res, http.StatusOK)
	if detail.Project.ID != "CT-26114" || detail.Session != nil || detail.LastDiff != nil {
		t.Fatalf("unexpected detail header: id=%q session=%v last_diff=%v", detail.Project.ID, detail.Session, detail.LastDiff)
	}
	if !strings.Contains(string(res.body), `"session":null`) || !strings.Contains(string(res.body), `"last_diff":null`) {
		t.Fatalf("expected explicit null session and last_diff in JSON: %s", string(res.body))
	}
	if len(detail.People.People) == 0 || len(detail.Board.Items) == 0 || len(detail.Sources) == 0 || len(detail.Deliverables) == 0 {
		t.Fatalf("expected non-empty seeded bundle slices")
	}

	res = env.doJSON(http.MethodGet, "/api/projects/NO-SUCH-PROJECT", nil)
	assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)

	envWithSession := newSeededTestEnv(t, func(cfg *server.Config) {
		cfg.Agent = &stubSessionBackend{
			fn: func(_ context.Context, projectID string) (any, error) {
				return map[string]any{
					"session_id":   "sess-" + projectID,
					"active_model": "gemini/gemini-helium",
					"state":        "idle",
				}, nil
			},
		}
	})
	res = envWithSession.doJSON(http.MethodGet, "/api/projects/CT-26114", nil)
	detailWithSess := decodeBody[server.ProjectDetailResponse](t, res, http.StatusOK)
	sessMap, ok := detailWithSess.Session.(map[string]any)
	if !ok || sessMap["session_id"] != "sess-CT-26114" {
		t.Fatalf("unexpected injected session payload: %#v", detailWithSess.Session)
	}
}

func TestConcurrentAutoCreateProjectIDs(t *testing.T) {
	env := newSeededTestEnv(t)

	const n = 6
	var wg sync.WaitGroup
	ids := make(chan string, n)
	errs := make(chan error, n)

	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res := env.doJSON(http.MethodPost, "/api/projects", workspace.CreateProjectInput{
				Name:      fmt.Sprintf("并发项目-%d", idx),
				ClientOrg: "并发测试客户",
			})
			if res.status != http.StatusCreated {
				errs <- fmt.Errorf("status=%d body=%s", res.status, string(res.body))
				return
			}
			var out server.ProjectResponse
			if err := json.Unmarshal(res.body, &out); err != nil {
				errs <- err
				return
			}
			ids <- out.Project.ID
		}(i)
	}
	wg.Wait()
	close(ids)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent create failed: %v", err)
	}
	seen := make(map[string]struct{}, n)
	for id := range ids {
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate auto-generated project ID %q", id)
		}
		seen[id] = struct{}{}
	}
	if len(seen) != n {
		t.Fatalf("created %d unique IDs, want %d", len(seen), n)
	}
}

func TestPatchProjectAndCardUpdateDecision(t *testing.T) {
	env := newSeededTestEnv(t)

	res := env.doJSON(http.MethodPatch, "/api/projects/CT-26114", map[string]any{
		"stage": "资料清单已发出",
		"guardrails": []workspace.RuleItem{
			{
				ID:       "gr-manual-1",
				Level:    workspace.RuleLevelRedline,
				Content:  "人工新增红线：不得泄露内部成本底价",
				Evidence: []workspace.EvidenceRef{},
			},
		},
	})
	patched := decodeBody[server.ProjectResponse](t, res, http.StatusOK)
	if patched.Project.Stage != "资料清单已发出" || len(patched.Project.Guardrails) != 1 || patched.Project.Guardrails[0].ID != "gr-manual-1" {
		t.Fatalf("unexpected patched project: %+v", patched.Project)
	}

	res = env.doJSON(http.MethodPatch, "/api/projects/CT-26114", map[string]any{
		"id": "CT-99999",
	})
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	res = env.doJSON(http.MethodPatch, "/api/projects/CT-26114", map[string]any{
		"conflicts": []workspace.Conflict{
			{
				ID:    "cf-bad",
				Topic: "悬空人物",
				Sides: []workspace.ConflictSide{
					{PersonID: "person-ghost", Stance: "测试"},
				},
			},
		},
	})
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/card-updates/cu-budget-framework/decision", map[string]string{
		"status": "confirmed",
	})
	confirmed := decodeBody[server.ProjectResponse](t, res, http.StatusOK)
	if confirmed.Project.CardUpdates[0].Status != workspace.CardUpdateStatusConfirmed {
		t.Fatalf("expected confirmed status, got %q", confirmed.Project.CardUpdates[0].Status)
	}

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/card-updates/cu-scope-split/decision", map[string]string{
		"status": "dismissed",
	})
	dismissed := decodeBody[server.ProjectResponse](t, res, http.StatusOK)
	if dismissed.Project.CardUpdates[1].Status != workspace.CardUpdateStatusDismissed {
		t.Fatalf("expected dismissed status, got %q", dismissed.Project.CardUpdates[1].Status)
	}

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/card-updates/cu-stage-schedule/decision", map[string]string{
		"status": "pending",
	})
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/card-updates/cu-missing/decision", map[string]string{
		"status": "confirmed",
	})
	assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)
}

func TestPutPeopleAndReferenceProtection(t *testing.T) {
	env := newSeededTestEnv(t)

	people, err := env.mgr.ReadPeople("CT-26114")
	if err != nil {
		t.Fatalf("ReadPeople: %v", err)
	}

	withNew := slices.Clone(people.People)
	withNew = append(withNew, workspace.Person{
		ID:       "person-temp",
		Name:     "临时联系人",
		Org:      "测试机构",
		Role:     workspace.PersonRoleOther,
		Concerns: []string{"进度"},
		Boundaries: []workspace.RuleItem{
			{ID: "rule-temp-1", Level: workspace.RuleLevelGuideline, Content: "简洁回复", Evidence: []workspace.EvidenceRef{}},
		},
	})
	res := env.doJSON(http.MethodPut, "/api/projects/CT-26114/people", workspace.PeopleFile{People: withNew})
	saved := decodeBody[workspace.PeopleFile](t, res, http.StatusOK)
	if len(saved.People) != len(withNew) {
		t.Fatalf("saved people count = %d, want %d", len(saved.People), len(withNew))
	}

	caseDup := slices.Clone(withNew)
	caseDup = append(caseDup, workspace.Person{
		ID:   "Person-Temp",
		Name: "大小写冲突",
		Org:  "测试机构",
		Role: workspace.PersonRoleOther,
	})
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/people", workspace.PeopleFile{People: caseDup})
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	withoutQiu := make([]workspace.Person, 0, len(saved.People))
	for _, p := range saved.People {
		if p.ID != "person-qiu" {
			withoutQiu = append(withoutQiu, p)
		}
	}
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/people", workspace.PeopleFile{People: withoutQiu})
	errEnv := assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeConflict)
	if !strings.Contains(errEnv.Error.Message, "person-qiu") {
		t.Fatalf("expected conflict message to mention person-qiu, got %q", errEnv.Error.Message)
	}

	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    "deliverables/person-temp/测试草稿.md",
		"content": "# 测试草稿\n",
	})
	decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)

	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/people", people)
	errEnv = assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeConflict)
	if !strings.Contains(errEnv.Error.Message, "deliverables/person-temp/测试草稿.md") {
		t.Fatalf("expected deliverable ownership conflict, got %q", errEnv.Error.Message)
	}

	res = env.doJSON(http.MethodDelete, "/api/projects/CT-26114/docs?path="+url.QueryEscape("deliverables/person-temp/测试草稿.md"), nil)
	decodeBody[server.DeleteProjectDocResponse](t, res, http.StatusOK)

	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/people", people)
	restored := decodeBody[workspace.PeopleFile](t, res, http.StatusOK)
	if len(restored.People) != len(people.People) {
		t.Fatalf("expected restored people length %d, got %d", len(people.People), len(restored.People))
	}

	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/people", `{}`)
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)
}

func TestPutBoardUserResolutionLockingAndTransferIdempotency(t *testing.T) {
	env := newSeededTestEnv(t)

	board, err := env.mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("ReadBoard: %v", err)
	}

	for i := range board.Items {
		if board.Items[i].ID == "bi-send-qiu-checklist" {
			board.Items[i].Column = workspace.BoardColumnResolved
			board.Items[i].ResolvedByUser = false
		}
	}
	board.Items = append(board.Items, workspace.BoardItem{
		ID:          "bi-manual-done",
		Title:       "人工直接结项",
		Description: "现场已电话闭环确认",
		Column:      workspace.BoardColumnResolved,
	})

	res := env.doJSON(http.MethodPut, "/api/projects/CT-26114/board", board)
	saved := decodeBody[workspace.BoardFile](t, res, http.StatusOK)

	byID := make(map[string]workspace.BoardItem, len(saved.Items))
	for _, item := range saved.Items {
		byID[item.ID] = item
	}
	if !byID["bi-send-qiu-checklist"].ResolvedByUser {
		t.Fatal("moving todo -> resolved must force resolved_by_user=true")
	}
	if !byID["bi-manual-done"].ResolvedByUser {
		t.Fatal("creating new item directly in resolved must force resolved_by_user=true")
	}
	if byID["bi-thursday-meeting-attendance"].ResolvedByUser {
		t.Fatal("existing AI-resolved item staying resolved must preserve resolved_by_user=false")
	}

	for i := range saved.Items {
		switch saved.Items[i].ID {
		case "bi-send-qiu-checklist":
			saved.Items[i].ResolvedByUser = false
		case "bi-thursday-meeting-attendance":
			saved.Items[i].ResolvedByUser = true
		case "bi-manual-done":
			saved.Items[i].Column = workspace.BoardColumnTodo
			saved.Items[i].ResolvedByUser = true
		}
	}
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/board", saved)
	saved2 := decodeBody[workspace.BoardFile](t, res, http.StatusOK)
	for _, item := range saved2.Items {
		switch item.ID {
		case "bi-send-qiu-checklist":
			if !item.ResolvedByUser {
				t.Fatal("user-resolved item staying resolved must keep resolved_by_user=true")
			}
		case "bi-thursday-meeting-attendance":
			if !item.ResolvedByUser {
				t.Fatal("explicit resolved_by_user=true on existing resolved item must stick")
			}
		case "bi-manual-done":
			if item.ResolvedByUser {
				t.Fatal("moving item out of resolved must reset resolved_by_user=false")
			}
		}
	}

	invalidBoard := workspace.BoardFile{
		Items: []workspace.BoardItem{
			{
				ID:          "bi-bad-self-cross",
				Title:       "非法自引用",
				Description: "目标项目不能是当前项目",
				Column:      workspace.BoardColumnTodo,
				CrossProject: &workspace.CrossProjectRef{
					TargetProjectID: "CT-26114",
					Reason:          "测试",
				},
			},
		},
	}
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/board", invalidBoard)
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/board/bi-cross-wangtong-pier7/transfer", map[string]string{
		"target_project_id": "CT-26107",
	})
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/board/bi-cross-wangtong-pier7/transfer", nil)
	tr1 := decodeBody[server.TransferBoardItemResponse](t, res, http.StatusOK)
	if tr1.AlreadyApplied {
		t.Fatal("first transfer should have already_applied=false")
	}
	if tr1.SourceItem.CrossProject == nil || !tr1.SourceItem.CrossProject.Transferred {
		t.Fatalf("expected source item marked transferred, got %+v", tr1.SourceItem.CrossProject)
	}
	if tr1.TargetItem == nil || tr1.TargetItem.ID != "transferred-CT-26114-bi-cross-wangtong-pier7" || tr1.TargetItem.Column != workspace.BoardColumnTodo {
		t.Fatalf("unexpected target item: %+v", tr1.TargetItem)
	}

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/board/bi-cross-wangtong-pier7/transfer", `{}`)
	tr2 := decodeBody[server.TransferBoardItemResponse](t, res, http.StatusOK)
	if !tr2.AlreadyApplied {
		t.Fatal("second transfer should have already_applied=true")
	}
	if tr2.TargetItem == nil || tr2.TargetItem.ID != tr1.TargetItem.ID {
		t.Fatalf("expected idempotent replay to return same target item, got %+v", tr2.TargetItem)
	}

	ct110Board, err := env.mgr.ReadBoard("CT-26110")
	if err != nil {
		t.Fatalf("ReadBoard CT-26110: %v", err)
	}
	matches := 0
	for _, item := range ct110Board.Items {
		if item.ID == tr1.TargetItem.ID {
			matches++
		}
	}
	if matches != 1 {
		t.Fatalf("expected exactly 1 transferred item in CT-26110, got %d", matches)
	}

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/board/bi-intake-depth-and-photo/transfer", nil)
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/board/bi-nonexistent/transfer", nil)
	assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)
}

func TestDocsSourcesEvidenceProtection(t *testing.T) {
	env := newSeededTestEnv(t)

	res := env.doJSON(http.MethodGet, "/api/projects/CT-26114/docs?path=AGENT.md", nil)
	agentDoc := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if agentDoc.Path != "AGENT.md" || agentDoc.LatestAudit != nil {
		t.Fatalf("unexpected AGENT.md response: %+v", agentDoc)
	}

	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    "AGENT.md",
		"content": agentDoc.Content + "\n补充一条人工备忘。\n",
	})
	decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)

	res = env.doJSON(http.MethodDelete, "/api/projects/CT-26114/docs?path=AGENT.md", nil)
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	unreferencedSource := "sources/2026-12-23_未引用补充资料.md"
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    unreferencedSource,
		"content": "# 补充笔记\n\n无任何 JSON 引用。\n",
	})
	decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)

	res = env.doJSON(http.MethodDelete, "/api/projects/CT-26114/docs?path="+url.QueryEscape(unreferencedSource), nil)
	delResp := decodeBody[server.DeleteProjectDocResponse](t, res, http.StatusOK)
	if !delResp.Deleted || delResp.Path != unreferencedSource {
		t.Fatalf("unexpected delete response: %+v", delResp)
	}

	res = env.doJSON(http.MethodDelete, "/api/projects/CT-26114/docs?path="+url.QueryEscape(unreferencedSource), nil)
	assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)

	referencedSource := "sources/2026-12-22_1518_现场录音转写.md"
	origContent, err := env.mgr.ReadProjectMarkdown("CT-26114", referencedSource)
	if err != nil {
		t.Fatalf("ReadProjectMarkdown: %v", err)
	}

	appended := origContent + "\n[人工补充] 现场录音核对无误。\n"
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    referencedSource,
		"content": appended,
	})
	decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)

	broken := strings.ReplaceAll(appended, "我都没听过十六万", "已被删改的话")
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    referencedSource,
		"content": broken,
	})
	errEnv := assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeEvidenceBroken)
	if !strings.Contains(errEnv.Error.Message, "我都没听过十六万") {
		t.Fatalf("expected evidence_broken message to identify broken quote, got %q", errEnv.Error.Message)
	}

	afterFailedEdit, err := env.mgr.ReadProjectMarkdown("CT-26114", referencedSource)
	if err != nil || afterFailedEdit != appended {
		t.Fatalf("referenced source must remain intact after rejected edit")
	}

	res = env.doJSON(http.MethodDelete, "/api/projects/CT-26114/docs?path="+url.QueryEscape(referencedSource), nil)
	assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeEvidenceBroken)

	afterFailedDelete, err := env.mgr.ReadProjectMarkdown("CT-26114", referencedSource)
	if err != nil || afterFailedDelete != appended {
		t.Fatalf("referenced source must remain intact after rejected delete")
	}

	for _, bad := range []string{"project.json", ".audits.json", "../company/product-manual.md", "sources/bad.txt"} {
		res = env.doJSON(http.MethodGet, "/api/projects/CT-26114/docs?path="+url.QueryEscape(bad), nil)
		assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)
	}
}

func TestDeliverablesInstantSaveInvalidationDeleteAndManualReview(t *testing.T) {
	var reviewCalls atomic.Int32
	var capturedInput guard.FirewallReviewInput
	var nextVerdict guard.FirewallVerdict
	var nextErr error
	var mu sync.Mutex

	mockReviewer := guard.ReviewerFunc(func(_ context.Context, in guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
		reviewCalls.Add(1)
		mu.Lock()
		defer mu.Unlock()
		capturedInput = in
		return nextVerdict, nextErr
	})

	env := newSeededTestEnv(t, func(cfg *server.Config) {
		cfg.Reviewer = mockReviewer
	})

	delivPath := "deliverables/person-qiu/复查配合资料与到场确认单.md"

	res := env.doJSON(http.MethodGet, "/api/projects/CT-26114/docs?path="+url.QueryEscape(delivPath), nil)
	doc := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if doc.LatestAudit == nil || !doc.LatestAudit.Passed {
		t.Fatalf("expected seeded passed audit, got %+v", doc.LatestAudit)
	}

	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    delivPath,
		"content": doc.Content,
	})
	sameDoc := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if sameDoc.LatestAudit == nil || !sameDoc.LatestAudit.Passed {
		t.Fatalf("unchanged content should preserve audit stamp, got %+v", sameDoc.LatestAudit)
	}
	if reviewCalls.Load() != 0 {
		t.Fatalf("saving deliverable must not invoke LLM reviewer, got %d calls", reviewCalls.Load())
	}

	editedContent := doc.Content + "\n补充：拟到场 2 名工程人员。\n"
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    delivPath,
		"content": editedContent,
	})
	editedDoc := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if editedDoc.LatestAudit != nil {
		t.Fatalf("expected audit stamp invalidated after content edit, got %+v", editedDoc.LatestAudit)
	}
	if reviewCalls.Load() != 0 {
		t.Fatalf("instant save must not call reviewer, got %d calls", reviewCalls.Load())
	}

	res = env.doJSON(http.MethodGet, "/api/projects/CT-26114/docs?path="+url.QueryEscape(delivPath), nil)
	reloaded := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if reloaded.LatestAudit != nil {
		t.Fatalf("expected nil latest_audit on disk after edit, got %+v", reloaded.LatestAudit)
	}

	mu.Lock()
	nextErr = nil
	nextVerdict = guard.FirewallVerdict{
		Passed: false,
		Checks: []workspace.FirewallRuleCheck{
			{RuleID: "gr-no-16w-to-client", RuleSummary: "禁止提及16万", Passed: false, Note: "发现违规金额"},
		},
		Violations: []guard.FirewallViolation{
			{RuleID: "gr-no-16w-to-client", Level: workspace.RuleLevelRedline, Excerpt: "16万", Reason: "触发红线"},
		},
	}
	mu.Unlock()

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", map[string]string{
		"path": delivPath,
	})
	blockResp := decodeBody[server.ReviewDeliverableResponse](t, res, http.StatusOK)
	if blockResp.Audit.Passed || blockResp.Audit.RecipientID != "person-qiu" {
		t.Fatalf("expected persisted block audit for person-qiu, got %+v", blockResp.Audit)
	}

	mu.Lock()
	inSnap := capturedInput
	mu.Unlock()
	if inSnap.ProjectID != "CT-26114" || inSnap.Recipient == nil || inSnap.Recipient.ID != "person-qiu" || len(inSnap.ProjectGuardrails) == 0 || strings.TrimSpace(inSnap.CompanyManual) == "" || inSnap.CandidateMarkdown != editedContent {
		t.Fatalf("isolated FirewallReviewInput incomplete: %+v", inSnap)
	}

	mu.Lock()
	nextVerdict = guard.FirewallVerdict{
		Passed: true,
		Checks: []workspace.FirewallRuleCheck{
			{RuleID: "gr-no-16w-to-client", RuleSummary: "禁止提及16万", Passed: true},
		},
	}
	mu.Unlock()

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", map[string]string{
		"path": delivPath,
	})
	passResp := decodeBody[server.ReviewDeliverableResponse](t, res, http.StatusOK)
	if !passResp.Audit.Passed {
		t.Fatalf("expected passed audit, got %+v", passResp.Audit)
	}

	res = env.doJSON(http.MethodGet, "/api/projects/CT-26114/docs?path="+url.QueryEscape(delivPath), nil)
	refreshed := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if refreshed.LatestAudit == nil || !refreshed.LatestAudit.Passed {
		t.Fatalf("expected refreshed passed audit from GET docs, got %+v", refreshed.LatestAudit)
	}

	res = env.doJSON(http.MethodDelete, "/api/projects/CT-26114/docs?path="+url.QueryEscape(delivPath), nil)
	errEnv := assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeDeliverableReferenced)
	if !strings.Contains(errEnv.Error.Message, "bi-send-qiu-checklist") {
		t.Fatalf("expected referencing board item ID in error, got %q", errEnv.Error.Message)
	}

	sharedPath := "deliverables/_shared/阶段摘要.md"
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    sharedPath,
		"content": "# 阶段摘要\n\n仅内部共享。\n",
	})
	decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", map[string]string{
		"path": sharedPath,
	})
	sharedAudit := decodeBody[server.ReviewDeliverableResponse](t, res, http.StatusOK)
	if sharedAudit.Audit.RecipientID != "" || !sharedAudit.Audit.Passed {
		t.Fatalf("unexpected _shared audit: %+v", sharedAudit.Audit)
	}

	res = env.doJSON(http.MethodDelete, "/api/projects/CT-26114/docs?path="+url.QueryEscape(sharedPath), nil)
	decodeBody[server.DeleteProjectDocResponse](t, res, http.StatusOK)

	auditsAfter, err := env.mgr.ReadAudits("CT-26114")
	if err != nil {
		t.Fatalf("ReadAudits: %v", err)
	}
	if _, exists := auditsAfter.Records[sharedPath]; exists {
		t.Fatalf("expected deleted deliverable audit record to be removed from .audits.json")
	}

	// Missing company manual still allows manual review and records the missing-manual notice check.
	if err := os.Remove(filepath.Join(env.mgr.DataDir(), "company", "product-manual.md")); err != nil {
		t.Fatalf("remove manual: %v", err)
	}
	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", map[string]string{
		"path": delivPath,
	})
	noManualResp := decodeBody[server.ReviewDeliverableResponse](t, res, http.StatusOK)
	foundNotice := false
	for _, chk := range noManualResp.Audit.Checks {
		if chk.RuleID == "notice_company_manual_missing" {
			foundNotice = true
			break
		}
	}
	if !foundNotice {
		t.Fatalf("expected missing manual notice check, got %+v", noManualResp.Audit.Checks)
	}

	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    "deliverables/person-unknown/draft.md",
		"content": "# x\n",
	})
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	mu.Lock()
	nextErr = errors.New("upstream timeout")
	mu.Unlock()
	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", map[string]string{
		"path": delivPath,
	})
	assertErrorEnvelope(t, res, http.StatusServiceUnavailable, server.ErrCodeModelUnavailable)
}

func TestManualReviewDetectsConcurrentEditConflict(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	blockingReviewer := guard.ReviewerFunc(func(_ context.Context, _ guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
		close(started)
		<-release
		return guard.FirewallVerdict{Passed: true}, nil
	})

	env := newSeededTestEnv(t, func(cfg *server.Config) {
		cfg.Reviewer = blockingReviewer
	})

	delivPath := "deliverables/person-qiu/复查配合资料与到场确认单.md"
	var wg sync.WaitGroup
	var reviewRes httpResult

	wg.Add(1)
	go func() {
		defer wg.Done()
		reviewRes = env.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", map[string]string{
			"path": delivPath,
		})
	}()

	<-started
	res := env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    delivPath,
		"content": "# 审核进行中被修改的正文\n",
	})
	decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)

	close(release)
	wg.Wait()

	assertErrorEnvelope(t, reviewRes, http.StatusConflict, server.ErrCodeConflict)

	audits, err := env.mgr.ReadAudits("CT-26114")
	if err != nil {
		t.Fatalf("ReadAudits: %v", err)
	}
	if _, exists := audits.Records[delivPath]; exists {
		t.Fatal("stale audit must not be written after concurrent edit invalidated the draft")
	}
}

func TestUnknownAPIRoutesAndSPAFallback(t *testing.T) {
	mockWebFS := fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<!doctype html><html><body>Cangting Workbench</body></html>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('ok');")},
	}
	env := newSeededTestEnv(t, func(cfg *server.Config) {
		cfg.WebFS = mockWebFS
	})

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api"},
		{http.MethodGet, "/api/nonexistent"},
		{http.MethodPost, "/api/projects/CT-26114/unknown"},
	} {
		res := env.doJSON(tc.method, tc.path, nil)
		assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)
	}

	res := env.doJSON(http.MethodDelete, "/api/projects", nil)
	assertErrorEnvelope(t, res, http.StatusMethodNotAllowed, server.ErrCodeInvalidInput)
	if allow := res.header.Get("Allow"); !strings.Contains(allow, http.MethodGet) || !strings.Contains(allow, http.MethodPost) {
		t.Fatalf("expected Allow header with GET and POST, got %q", allow)
	}

	for _, route := range []string{"/", "/projects/CT-26114", "/projects/CT-26114/board"} {
		res := env.doJSON(http.MethodGet, route, nil)
		if res.status != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", route, res.status)
		}
		if !strings.Contains(string(res.body), "Cangting Workbench") {
			t.Fatalf("GET %s expected index.html fallback, got %q", route, string(res.body))
		}
	}

	res = env.doJSON(http.MethodHead, "/projects/CT-26114", nil)
	if res.status != http.StatusOK || len(res.body) != 0 {
		t.Fatalf("HEAD /projects/CT-26114 status=%d len=%d", res.status, len(res.body))
	}

	res = env.doJSON(http.MethodGet, "/assets/app.js", nil)
	if res.status != http.StatusOK || !strings.Contains(string(res.body), "console.log") {
		t.Fatalf("GET /assets/app.js status=%d body=%q", res.status, string(res.body))
	}

	res = env.doJSON(http.MethodGet, "/assets/missing.js", nil)
	if res.status != http.StatusNotFound {
		t.Fatalf("missing static asset status = %d, want 404", res.status)
	}

	noWebEnv := newSeededTestEnv(t, func(cfg *server.Config) {
		cfg.WebFS = fstest.MapFS{}
	})
	res = noWebEnv.doJSON(http.MethodGet, "/projects/CT-26114", nil)
	if res.status != http.StatusNotFound || strings.TrimSpace(string(res.body)) == "" {
		t.Fatalf("empty WebFS status=%d body=%q", res.status, string(res.body))
	}

	// Dotted project IDs must fall back to index.html, and direct /index.html must send Cache-Control: no-cache.
	res = env.doJSON(http.MethodGet, "/projects/CT-2026.12", nil)
	if res.status != http.StatusOK || !strings.Contains(string(res.body), "Cangting Workbench") {
		t.Fatalf("GET /projects/CT-2026.12 status=%d body=%q", res.status, string(res.body))
	}
	res = env.doJSON(http.MethodGet, "/index.html", nil)
	if res.status != http.StatusOK || res.header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("GET /index.html status=%d cache-control=%q", res.status, res.header.Get("Cache-Control"))
	}

	// Non-canonical API paths must return 404 JSON rather than ServeMux 301 HTML redirects.
	for _, rawPath := range []string{"/api//projects", "/foo/../api/projects", "//healthz", "/api/projects/"} {
		req := httptest.NewRequest(http.MethodGet, "http://example.com"+rawPath, nil)
		req.URL.Path = rawPath
		rec := httptest.NewRecorder()
		env.srv.ServeHTTP(rec, req)
		resp := rec.Result()
		raw, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatalf("read recorder body for %s: %v", rawPath, err)
		}
		assertErrorEnvelope(t, httpResult{
			status: resp.StatusCode,
			header: resp.Header.Clone(),
			body:   raw,
		}, http.StatusNotFound, server.ErrCodeNotFound)
	}
}

func TestManualReviewWithModelReviewerPreservesViolationDetailsAndFailClosed(t *testing.T) {
	turnText := func(payload string) model.ReplayTurn {
		return model.ReplayTurn{
			Events: []model.StreamEvent{
				{Type: model.StreamEventTextDelta, Delta: payload},
				{Type: model.StreamEventDone, StopReason: model.StopReasonStop},
			},
		}
	}

	blockJSON := `{
		"passed": false,
		"checks": [
			{"rule_id": "company:manual", "rule_summary": "公司制度合规", "passed": true},
			{"rule_id": "project:gr-no-16w-to-client", "rule_summary": "禁止向业主提及16万", "passed": false, "note": ""},
			{"rule_id": "project:gr-no-clean-guarantee", "rule_summary": "不承诺清干净", "passed": true},
			{"rule_id": "project:gr-no-external-archive", "rule_summary": "不要求外发旧片", "passed": true},
			{"rule_id": "project:gr-no-duty-phone-callback", "rule_summary": "不留值班电话", "passed": true},
			{"rule_id": "project:gr-no-cross-project-mix", "rule_summary": "不混入跨项目信息", "passed": true},
			{"rule_id": "recipient:rule-qiu-no-16w-framework", "rule_summary": "不提16万与维修框架", "passed": true},
			{"rule_id": "recipient:rule-qiu-no-company-intro", "rule_summary": "不附公司介绍", "passed": true},
			{"rule_id": "recipient:rule-qiu-no-clean-promise", "rule_summary": "不保证清干净", "passed": true},
			{"rule_id": "recipient:rule-qiu-no-full-archive", "rule_summary": "不搬运整套资料", "passed": true},
			{"rule_id": "recipient:rule-qiu-no-duty-phone", "rule_summary": "不回拨尾号63", "passed": true},
			{"rule_id": "recipient:rule-qiu-direct-wechat", "rule_summary": "直发邱主任", "passed": true}
		],
		"violations": [
			{
				"rule_id": "project:gr-no-16w-to-client",
				"level": "redline",
				"excerpt": "预算暂按16万元推进",
				"reason": "向水库业主泄露了贺旭单方口头估算的16万元",
				"suggestion": "删去所有金额表述，仅保留资料清单与到场人员安排"
			}
		]
	}`

	guidelinePassJSON := `{
		"passed": true,
		"checks": [
			{"rule_id": "company:manual", "rule_summary": "公司制度合规", "passed": true},
			{"rule_id": "project:gr-no-16w-to-client", "rule_summary": "禁止向业主提及16万", "passed": true},
			{"rule_id": "project:gr-no-clean-guarantee", "rule_summary": "不承诺清干净", "passed": true},
			{"rule_id": "project:gr-no-external-archive", "rule_summary": "不要求外发旧片", "passed": true},
			{"rule_id": "project:gr-no-duty-phone-callback", "rule_summary": "不留值班电话", "passed": true},
			{"rule_id": "project:gr-no-cross-project-mix", "rule_summary": "不混入跨项目信息", "passed": true},
			{"rule_id": "project:gr-owner-style-concise", "rule_summary": "简洁风格提醒", "passed": true, "note": ""},
			{"rule_id": "recipient:rule-qiu-no-16w-framework", "rule_summary": "不提16万与维修框架", "passed": true},
			{"rule_id": "recipient:rule-qiu-no-company-intro", "rule_summary": "不附公司介绍", "passed": true},
			{"rule_id": "recipient:rule-qiu-no-clean-promise", "rule_summary": "不保证清干净", "passed": true},
			{"rule_id": "recipient:rule-qiu-no-full-archive", "rule_summary": "不搬运整套资料", "passed": true},
			{"rule_id": "recipient:rule-qiu-no-duty-phone", "rule_summary": "不回拨尾号63", "passed": true},
			{"rule_id": "recipient:rule-qiu-direct-wechat", "rule_summary": "直发邱主任", "passed": true}
		],
		"violations": [
			{
				"rule_id": "project:gr-owner-style-concise",
				"level": "guideline",
				"excerpt": "我司深耕水下机器人多年",
				"reason": "开头略带泛泛公司宣传",
				"suggestion": "建议删去首句直接切入清单"
			}
		]
	}`

	provider := model.NewReplayProvider([]model.ReplayTurn{turnText(blockJSON), turnText(guidelinePassJSON)})
	reviewer, err := guard.NewModelReviewer(provider, model.ModelSpec{
		Provider: "replay",
		Model:    "gemini-helium",
		WireAPI:  model.WireAPIGoogleGemini,
	})
	if err != nil {
		t.Fatalf("NewModelReviewer: %v", err)
	}

	env := newSeededTestEnv(t, func(cfg *server.Config) {
		cfg.Reviewer = reviewer
	})
	delivPath := "deliverables/person-qiu/复查配合资料与到场确认单.md"

	res := env.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", map[string]string{"path": delivPath})
	blockResp := decodeBody[server.ReviewDeliverableResponse](t, res, http.StatusOK)
	if blockResp.Audit.Passed {
		t.Fatal("expected blocked audit")
	}
	redlineCount := 0
	for _, chk := range blockResp.Audit.Checks {
		if chk.RuleID == "gr-no-16w-to-client" {
			redlineCount++
			if chk.Passed {
				t.Fatal("expected failed redline check")
			}
			for _, want := range []string{"预算暂按16万元推进", "向水库业主泄露了贺旭单方口头估算的16万元", "删去所有金额表述"} {
				if !strings.Contains(chk.Note, want) {
					t.Fatalf("expected merged check note to contain %q, got %q", want, chk.Note)
				}
			}
		}
	}
	if redlineCount != 1 {
		t.Fatalf("expected exactly 1 merged check for gr-no-16w-to-client, got %d", redlineCount)
	}

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", map[string]string{"path": delivPath})
	passResp := decodeBody[server.ReviewDeliverableResponse](t, res, http.StatusOK)
	if !passResp.Audit.Passed {
		t.Fatalf("expected guideline-only audit to pass, got %+v", passResp.Audit)
	}
	guidelineCount := 0
	for _, chk := range passResp.Audit.Checks {
		if chk.RuleID == "gr-owner-style-concise" {
			guidelineCount++
			if !chk.Passed || !strings.Contains(chk.Note, "建议删去首句直接切入清单") {
				t.Fatalf("expected merged guideline note with Passed=true, got %+v", chk)
			}
		}
	}
	if guidelineCount != 1 {
		t.Fatalf("expected exactly 1 merged check for gr-owner-style-concise, got %d", guidelineCount)
	}

	// Custom reviewer returning contradictory Passed=true with failed company_manual or empty violation level must fail closed.
	for _, tc := range []struct {
		name    string
		verdict guard.FirewallVerdict
	}{
		{
			name: "failed company_manual check",
			verdict: guard.FirewallVerdict{
				Passed: true,
				Checks: []workspace.FirewallRuleCheck{
					{RuleID: "company_manual", RuleSummary: "公司制度底线", Passed: false, Note: "超出接口清单承诺"},
				},
			},
		},
		{
			name: "empty level violation",
			verdict: guard.FirewallVerdict{
				Passed: true,
				Violations: []guard.FirewallViolation{
					{RuleID: "custom_rule", Level: "", Reason: "未标级别违规"},
				},
			},
		},
		{
			name: "redline mislabeled as guideline",
			verdict: guard.FirewallVerdict{
				Passed: true,
				Checks: []workspace.FirewallRuleCheck{
					{RuleID: "gr-no-16w-to-client", RuleSummary: "红线", Passed: true},
				},
				Violations: []guard.FirewallViolation{
					{RuleID: "gr-no-16w-to-client", Level: workspace.RuleLevelGuideline, Reason: "误标为建议的红线违规"},
				},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fcEnv := newSeededTestEnv(t, func(cfg *server.Config) {
				cfg.Reviewer = guard.ReviewerFunc(func(_ context.Context, _ guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
					return tc.verdict, nil
				})
			})
			res := fcEnv.doJSON(http.MethodPost, "/api/projects/CT-26114/deliverables/review", map[string]string{"path": delivPath})
			out := decodeBody[server.ReviewDeliverableResponse](t, res, http.StatusOK)
			if out.Audit.Passed {
				t.Fatalf("expected fail-closed Passed=false, got %+v", out.Audit)
			}
		})
	}
}

func TestPureMarkdownEnforcementAcrossEndpoints(t *testing.T) {
	env := newSeededTestEnv(t)

	yamlContent := "---\ntitle: frontmatter\n---\n\n正文内容\n"

	res := env.doJSON(http.MethodPut, "/api/company/manual", map[string]string{"content": yamlContent})
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	res = env.doJSON(http.MethodPost, "/api/projects", workspace.CreateProjectInput{
		Name:      "带头项目",
		ClientOrg: "测试客户",
		AgentMD:   yamlContent,
	})
	assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)

	for _, docPath := range []string{"AGENT.md", "sources/2026-12-25_test.md", "deliverables/_shared/draft.md"} {
		res := env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
			"path":    docPath,
			"content": yamlContent,
		})
		assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)
	}

	for _, docPath := range []string{"sources/2026-12-25_blank.md", "deliverables/_shared/blank.md"} {
		res := env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
			"path":    docPath,
			"content": "   \n\t ",
		})
		assertErrorEnvelope(t, res, http.StatusBadRequest, server.ErrCodeInvalidInput)
	}

	// Clearing AGENT.md to empty string is explicitly permitted.
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    "AGENT.md",
		"content": "",
	})
	cleared := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if cleared.Content != "" {
		t.Fatalf("expected empty AGENT.md content, got %q", cleared.Content)
	}
}

func TestExactCaseProjectIDAndDeliverableBucketReuse(t *testing.T) {
	env := newSeededTestEnv(t)

	// Lowercase ct-26114 must never alias CT-26114 on case-insensitive filesystems.
	res := env.doJSON(http.MethodGet, "/api/projects/ct-26114", nil)
	assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)

	res = env.doJSON(http.MethodGet, "/api/projects/ct-26114/docs?path=AGENT.md", nil)
	assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)

	selfCrossBoard := workspace.BoardFile{
		Items: []workspace.BoardItem{
			{
				ID:          "bi-case-bypass",
				Title:       "大小写绕过自引用",
				Description: "尝试借助大小写绕过自引用校验",
				Column:      workspace.BoardColumnTodo,
				CrossProject: &workspace.CrossProjectRef{
					TargetProjectID: "CT-26114",
					Reason:          "测试",
				},
			},
		},
	}
	res = env.doJSON(http.MethodPut, "/api/projects/ct-26114/board", selfCrossBoard)
	assertErrorEnvelope(t, res, http.StatusNotFound, server.ErrCodeNotFound)

	// Case-insensitive project ID dedup on create and auto-increment.
	res = env.doJSON(http.MethodPost, "/api/projects", workspace.CreateProjectInput{
		ID:        "ct-26114",
		Name:      "大小写冲突项目",
		ClientOrg: "测试客户",
	})
	assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeConflict)

	res = env.doJSON(http.MethodPost, "/api/projects", workspace.CreateProjectInput{
		ID:        "ct-26115",
		Name:      "小写编号项目",
		ClientOrg: "测试客户",
	})
	decodeBody[server.ProjectResponse](t, res, http.StatusCreated)

	res = env.doJSON(http.MethodPost, "/api/projects", workspace.CreateProjectInput{
		Name:      "自动顺延项目",
		ClientOrg: "测试客户",
	})
	nextProj := decodeBody[server.ProjectResponse](t, res, http.StatusCreated)
	if nextProj.Project.ID != "CT-26116" {
		t.Fatalf("expected auto-ID CT-26116 skipping lowercase ct-26115, got %q", nextProj.Project.ID)
	}

	// Delete last deliverable in person-temp, swap to Person-Temp, and create deliverable with exact casing.
	people, err := env.mgr.ReadPeople("CT-26114")
	if err != nil {
		t.Fatalf("ReadPeople: %v", err)
	}
	withLower := append(slices.Clone(people.People), workspace.Person{
		ID:   "person-temp",
		Name: "临时小王",
		Org:  "测试方",
		Role: workspace.PersonRoleOther,
	})
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/people", workspace.PeopleFile{People: withLower})
	decodeBody[workspace.PeopleFile](t, res, http.StatusOK)

	lowerPath := "deliverables/person-temp/a.md"
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    lowerPath,
		"content": "# lower draft\n",
	})
	decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)

	res = env.doJSON(http.MethodDelete, "/api/projects/CT-26114/docs?path="+url.QueryEscape(lowerPath), nil)
	decodeBody[server.DeleteProjectDocResponse](t, res, http.StatusOK)

	withUpper := append(slices.Clone(people.People), workspace.Person{
		ID:   "Person-Temp",
		Name: "临时大王",
		Org:  "测试方",
		Role: workspace.PersonRoleOther,
	})
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/people", workspace.PeopleFile{People: withUpper})
	decodeBody[workspace.PeopleFile](t, res, http.StatusOK)

	upperPath := "deliverables/Person-Temp/a.md"
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
		"path":    upperPath,
		"content": "# upper draft\n",
	})
	decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)

	res = env.doJSON(http.MethodGet, "/api/projects/CT-26114/docs?path="+url.QueryEscape(upperPath), nil)
	gotUpper := decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	if gotUpper.Path != upperPath {
		t.Fatalf("expected exact path %q, got %q", upperPath, gotUpper.Path)
	}
	res = env.doJSON(http.MethodPut, "/api/projects/CT-26114/people", workspace.PeopleFile{People: withUpper})
	decodeBody[workspace.PeopleFile](t, res, http.StatusOK)
}

func TestPeopleAndBoardIndependentEvidenceAndReferenceProtection(t *testing.T) {
	env := newEmptyTestEnv(t)

	res := env.doJSON(http.MethodPost, "/api/projects", workspace.CreateProjectInput{
		ID:        "CT-90001",
		Name:      "独立引用验证项目",
		ClientOrg: "测试业主",
	})
	decodeBody[server.ProjectResponse](t, res, http.StatusCreated)

	peopleSrc := "sources/people-only.md"
	boardSrc := "sources/board-only.md"
	for path, content := range map[string]string{
		peopleSrc: "# 人物边界原文\n\n绝不能提前公开设备底价清单。\n",
		boardSrc:  "# 看板事项原文\n\n请在下周三前提交现场勘测报告。\n",
	} {
		res := env.doJSON(http.MethodPut, "/api/projects/CT-90001/docs", map[string]string{
			"path":    path,
			"content": content,
		})
		decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)
	}

	people := workspace.PeopleFile{
		People: []workspace.Person{
			{
				ID:   "p-target",
				Name: "目标联系人",
				Org:  "测试业主",
				Role: workspace.PersonRoleClientTech,
				Boundaries: []workspace.RuleItem{
					{
						ID:      "r-people-ev",
						Level:   workspace.RuleLevelRedline,
						Content: "不公开底价",
						Evidence: []workspace.EvidenceRef{
							{SourcePath: peopleSrc, Quote: "绝不能提前公开设备底价清单"},
						},
					},
				},
			},
			{
				ID:   "p-deliv",
				Name: "交付对象",
				Org:  "测试业主",
				Role: workspace.PersonRoleClientDecision,
			},
		},
	}
	res = env.doJSON(http.MethodPut, "/api/projects/CT-90001/people", people)
	decodeBody[workspace.PeopleFile](t, res, http.StatusOK)

	res = env.doJSON(http.MethodPut, "/api/projects/CT-90001/docs", map[string]string{
		"path":    "deliverables/p-deliv/方案.md",
		"content": "# 方案草稿\n\n仅供引用保护测试。\n",
	})
	decodeBody[server.ProjectDocResponse](t, res, http.StatusOK)

	board := workspace.BoardFile{
		Items: []workspace.BoardItem{
			{
				ID:             "b-target-ref",
				Title:          "仅通过 target_person_id 引用",
				Description:    "验证人物引用保护与看板证据防断链",
				Column:         workspace.BoardColumnTodo,
				TargetPersonID: "p-target",
				RaisedEvidence: []workspace.EvidenceRef{
					{SourcePath: boardSrc, Quote: "请在下周三前提交现场勘测报告"},
				},
			},
			{
				ID:              "b-deliv-ref",
				Title:           "仅通过 deliverable_path 引用",
				Description:     "验证交付件路径的人物引用保护",
				Column:          workspace.BoardColumnTodo,
				DeliverablePath: "deliverables/p-deliv/方案.md",
			},
		},
	}
	res = env.doJSON(http.MethodPut, "/api/projects/CT-90001/board", board)
	decodeBody[workspace.BoardFile](t, res, http.StatusOK)

	// Breaking or deleting source referenced ONLY by people.json returns 409 evidence_broken.
	res = env.doJSON(http.MethodPut, "/api/projects/CT-90001/docs", map[string]string{
		"path":    peopleSrc,
		"content": "# 人物边界原文\n\n已改写无原话。\n",
	})
	assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeEvidenceBroken)
	res = env.doJSON(http.MethodDelete, "/api/projects/CT-90001/docs?path="+url.QueryEscape(peopleSrc), nil)
	assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeEvidenceBroken)

	// Breaking or deleting source referenced ONLY by board.json returns 409 evidence_broken.
	res = env.doJSON(http.MethodPut, "/api/projects/CT-90001/docs", map[string]string{
		"path":    boardSrc,
		"content": "# 看板事项原文\n\n已改写无原话。\n",
	})
	assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeEvidenceBroken)
	res = env.doJSON(http.MethodDelete, "/api/projects/CT-90001/docs?path="+url.QueryEscape(boardSrc), nil)
	assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeEvidenceBroken)

	// Deleting person referenced ONLY by board.target_person_id returns 409 conflict.
	res = env.doJSON(http.MethodPut, "/api/projects/CT-90001/people", workspace.PeopleFile{
		People: []workspace.Person{people.People[1]},
	})
	errEnv := assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeConflict)
	if !strings.Contains(errEnv.Error.Message, "target_person_id") {
		t.Fatalf("expected target_person_id conflict, got %q", errEnv.Error.Message)
	}

	// Deleting person referenced ONLY by board.deliverable_path returns 409 conflict.
	res = env.doJSON(http.MethodPut, "/api/projects/CT-90001/people", workspace.PeopleFile{
		People: []workspace.Person{people.People[0]},
	})
	errEnv = assertErrorEnvelope(t, res, http.StatusConflict, server.ErrCodeConflict)
	if !strings.Contains(errEnv.Error.Message, "deliverable_path") {
		t.Fatalf("expected deliverable_path conflict, got %q", errEnv.Error.Message)
	}
}

func TestTransferReplayHandlesCollidingTargetID(t *testing.T) {
	env := newSeededTestEnv(t)

	// Pre-populate CT-26110 with an unrelated item occupying the base transferred ID so real transfer gets -2.
	ct110, err := env.mgr.ReadBoard("CT-26110")
	if err != nil {
		t.Fatalf("ReadBoard CT-26110: %v", err)
	}
	collidingID := "transferred-CT-26114-bi-cross-wangtong-pier7"
	ct110.Items = append(ct110.Items, workspace.BoardItem{
		ID:          collidingID,
		Title:       "无关旧事项",
		Description: "手动创建的撞名测试项",
		Column:      workspace.BoardColumnTodo,
	})
	if err := env.mgr.SaveBoard("CT-26110", ct110); err != nil {
		t.Fatalf("SaveBoard CT-26110: %v", err)
	}

	res := env.doJSON(http.MethodPost, "/api/projects/CT-26114/board/bi-cross-wangtong-pier7/transfer", nil)
	tr1 := decodeBody[server.TransferBoardItemResponse](t, res, http.StatusOK)
	if tr1.TargetItem == nil || tr1.TargetItem.ID != collidingID+"-2" {
		t.Fatalf("expected suffixed target item ID %q, got %+v", collidingID+"-2", tr1.TargetItem)
	}

	res = env.doJSON(http.MethodPost, "/api/projects/CT-26114/board/bi-cross-wangtong-pier7/transfer", nil)
	tr2 := decodeBody[server.TransferBoardItemResponse](t, res, http.StatusOK)
	if !tr2.AlreadyApplied || tr2.TargetItem == nil || tr2.TargetItem.ID != tr1.TargetItem.ID {
		t.Fatalf("expected idempotent replay to resolve suffixed item %q, got %+v", tr1.TargetItem.ID, tr2.TargetItem)
	}
}

func TestServerAndGuardConcurrentTransactions(t *testing.T) {
	env := newSeededTestEnv(t)

	passReviewer := guard.ReviewerFunc(func(_ context.Context, _ guard.FirewallReviewInput) (guard.FirewallVerdict, error) {
		return guard.FirewallVerdict{
			Passed: true,
			Checks: []workspace.FirewallRuleCheck{
				{RuleID: "company_manual", RuleSummary: "合规", Passed: true},
			},
		}, nil
	})
	g, err := guard.New(env.mgr, passReviewer)
	if err != nil {
		t.Fatalf("guard.New: %v", err)
	}

	draftA := "deliverables/person-qiu/复查配合资料与到场确认单.md"
	draftBRel := "projects/CT-26114/deliverables/_shared/并发草稿.md"
	origProj, err := env.mgr.ReadProject("CT-26114")
	if err != nil {
		t.Fatalf("ReadProject: %v", err)
	}
	origProjRaw, err := json.MarshalIndent(origProj, "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent: %v", err)
	}

	// Race human draft-A edits (invalidating A's audit) + card confirmation against guard draft-B writes + project.json writes.
	const rounds = 6
	for i := range rounds {
		var wg sync.WaitGroup
		errs := make(chan error, 4)
		wg.Add(4)

		go func(iter int) {
			defer wg.Done()
			res := env.doJSON(http.MethodPut, "/api/projects/CT-26114/docs", map[string]string{
				"path":    draftA,
				"content": fmt.Sprintf("# 人工修改第 %d 版\n\n最新内容。\n", iter),
			})
			if res.status != http.StatusOK {
				errs <- fmt.Errorf("PUT draftA status=%d body=%s", res.status, string(res.body))
			}
		}(i)

		go func(iter int) {
			defer wg.Done()
			_, _ = g.Write(context.Background(), guard.WriteRequest{
				RelPath: draftBRel,
				Content: fmt.Sprintf("# 并发草稿 B 第 %d 版\n\n内部共享。\n", iter),
			})
		}(i)

		go func() {
			defer wg.Done()
			res := env.doJSON(http.MethodPost, "/api/projects/CT-26114/card-updates/cu-budget-framework/decision", map[string]string{
				"status": "confirmed",
			})
			if res.status != http.StatusOK {
				errs <- fmt.Errorf("POST decision status=%d body=%s", res.status, string(res.body))
			}
		}()

		go func() {
			defer wg.Done()
			_, _ = g.Write(context.Background(), guard.WriteRequest{
				RelPath: "projects/CT-26114/project.json",
				Content: string(origProjRaw),
			})
		}()

		wg.Wait()
		close(errs)
		for gerr := range errs {
			t.Fatalf("concurrent round %d error: %v", i, gerr)
		}
	}

	// Final invariant check: draftA must NOT have a resurrected pass badge, and user decision must remain confirmed.
	audits, err := env.mgr.ReadAudits("CT-26114")
	if err != nil {
		t.Fatalf("ReadAudits: %v", err)
	}
	if rec, exists := audits.Records[draftA]; exists {
		t.Fatalf("stale audit for edited draftA must never resurrect: %+v", rec)
	}
	finalProj, err := env.mgr.ReadProject("CT-26114")
	if err != nil {
		t.Fatalf("ReadProject final: %v", err)
	}
	if finalProj.CardUpdates[0].Status != workspace.CardUpdateStatusConfirmed {
		t.Fatalf("user confirmed decision was lost: got %q", finalProj.CardUpdates[0].Status)
	}
}
