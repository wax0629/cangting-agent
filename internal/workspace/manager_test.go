package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNewAndCompanyManual(t *testing.T) {
	t.Run("rejects empty data dir", func(t *testing.T) {
		if _, err := New("   "); !errors.Is(err, ErrPathEscape) {
			t.Fatalf("expected ErrPathEscape, got %v", err)
		}
	})

	t.Run("rejects file path as data dir", func(t *testing.T) {
		filePath := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := New(filePath); err == nil {
			t.Fatal("expected error when dataDir is an existing regular file")
		}
	})

	t.Run("creates nested dataDir and round-trips company manual", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "nested", "workspace")
		mgr, err := New(root)
		if err != nil {
			t.Fatalf("New failed: %v", err)
		}

		if _, err := mgr.ReadCompanyManual(); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expected ErrNotFound for missing manual, got %v", err)
		}

		want := "# 沧汀水下科技产品手册\n\n汐眼 S2 标准包。\n"
		if err := mgr.WriteCompanyManual(want); err != nil {
			t.Fatalf("WriteCompanyManual failed: %v", err)
		}
		got, err := mgr.ReadCompanyManual()
		if err != nil {
			t.Fatalf("ReadCompanyManual failed: %v", err)
		}
		if got != want {
			t.Fatalf("manual mismatch: got %q, want %q", got, want)
		}

		updated := "# 沧汀水下科技产品手册（修订版）\n"
		if err := mgr.WriteCompanyManual(updated); err != nil {
			t.Fatalf("overwrite company manual failed: %v", err)
		}
		got, err = mgr.ReadCompanyManual()
		if err != nil {
			t.Fatalf("re-read company manual failed: %v", err)
		}
		if got != updated {
			t.Fatalf("updated manual mismatch: got %q, want %q", got, updated)
		}
	})
}

func TestPathEscapePrevention(t *testing.T) {
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.md")
	if err := os.WriteFile(outsideFile, []byte("top secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideMissing := filepath.Join(outsideDir, "does-not-exist.md")

	mgr, err := New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库大坝巡检",
		ClientOrg: "砚湖水利局",
	}); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	projRoot := filepath.Join(mgr.DataDir(), "projects", "CT-26114")
	symlinkCases := []struct {
		link   string
		target string
	}{
		{link: filepath.Join(projRoot, "sources", "escape-file.md"), target: outsideFile},
		{link: filepath.Join(projRoot, "sources", "escape-dangling.md"), target: outsideMissing},
		{link: filepath.Join(projRoot, "sources", "escape-intra.md"), target: filepath.Join(projRoot, "project.json")},
		{link: filepath.Join(projRoot, "deliverables", "escape-dir"), target: outsideDir},
		{link: filepath.Join(mgr.DataDir(), "projects", "CT-ESCAPED"), target: outsideDir},
	}
	for _, sc := range symlinkCases {
		if err := os.Symlink(sc.target, sc.link); err != nil {
			t.Fatalf("symlink %s -> %s: %v", sc.link, sc.target, err)
		}
	}

	resolveCases := []struct {
		name    string
		relPath string
	}{
		{name: "empty path", relPath: ""},
		{name: "dot only", relPath: "."},
		{name: "parent traversal", relPath: ".."},
		{name: "parent prefix", relPath: "../outside.md"},
		{name: "nested traversal", relPath: "projects/CT-26114/../../outside.md"},
		{name: "intra traversal segment", relPath: "projects/CT-26114/sources/../project.json"},
		{name: "absolute unix path", relPath: "/etc/passwd"},
		{name: "absolute temp path", relPath: outsideFile},
		{name: "backslash traversal", relPath: `projects\..\..\secret.md`},
		{name: "nul byte", relPath: "company/product-manual.md\x00"},
		{name: "symlink to outside file", relPath: "projects/CT-26114/sources/escape-file.md"},
		{name: "dangling symlink to outside", relPath: "projects/CT-26114/sources/escape-dangling.md"},
		{name: "symlinked dir outside", relPath: "projects/CT-26114/deliverables/escape-dir/note.md"},
		{name: "symlinked project outside", relPath: "projects/CT-ESCAPED/project.json"},
	}

	for _, tc := range resolveCases {
		t.Run("ResolvePath/"+tc.name, func(t *testing.T) {
			if _, err := mgr.ResolvePath(tc.relPath); !errors.Is(err, ErrPathEscape) {
				t.Fatalf("ResolvePath(%q) expected ErrPathEscape, got %v", tc.relPath, err)
			}
		})
	}

	markdownCases := []struct {
		name      string
		projectID string
		relPath   string
		wantErr   error
	}{
		{name: "bad project id traversal", projectID: "../evil", relPath: "AGENT.md", wantErr: ErrPathEscape},
		{name: "bad project id slash", projectID: "a/b", relPath: "AGENT.md", wantErr: ErrPathEscape},
		{name: "bad project id empty", projectID: "", relPath: "AGENT.md", wantErr: ErrPathEscape},
		{name: "symlinked project", projectID: "CT-ESCAPED", relPath: "AGENT.md", wantErr: ErrPathEscape},
		{name: "relPath traversal", projectID: "CT-26114", relPath: "sources/../../secret.md", wantErr: ErrPathEscape},
		{name: "relPath absolute", projectID: "CT-26114", relPath: outsideFile, wantErr: ErrPathEscape},
		{name: "symlink file escape", projectID: "CT-26114", relPath: "sources/escape-file.md", wantErr: ErrPathEscape},
		{name: "dangling symlink escape", projectID: "CT-26114", relPath: "sources/escape-dangling.md", wantErr: ErrPathEscape},
		{name: "intra-project symlink escape", projectID: "CT-26114", relPath: "sources/escape-intra.md", wantErr: ErrPathEscape},
		{name: "symlink bucket escape", projectID: "CT-26114", relPath: "deliverables/escape-dir/out.md", wantErr: ErrPathEscape},
		{name: "disallowed json file", projectID: "CT-26114", relPath: "project.json", wantErr: ErrInvalidPath},
		{name: "disallowed source ext", projectID: "CT-26114", relPath: "sources/note.txt", wantErr: ErrInvalidPath},
		{name: "disallowed nested source", projectID: "CT-26114", relPath: "sources/sub/note.md", wantErr: ErrInvalidPath},
		{name: "disallowed flat deliverable", projectID: "CT-26114", relPath: "deliverables/flat.md", wantErr: ErrInvalidPath},
		{name: "disallowed deep deliverable", projectID: "CT-26114", relPath: "deliverables/a/b/deep.md", wantErr: ErrInvalidPath},
	}

	for _, tc := range markdownCases {
		t.Run("MarkdownOps/"+tc.name, func(t *testing.T) {
			if _, err := mgr.ReadProjectMarkdown(tc.projectID, tc.relPath); !errors.Is(err, tc.wantErr) {
				t.Fatalf("ReadProjectMarkdown(%q, %q) expected %v, got %v", tc.projectID, tc.relPath, tc.wantErr, err)
			}
			if err := mgr.WriteProjectMarkdown(tc.projectID, tc.relPath, "payload"); !errors.Is(err, tc.wantErr) {
				t.Fatalf("WriteProjectMarkdown(%q, %q) expected %v, got %v", tc.projectID, tc.relPath, tc.wantErr, err)
			}
			if err := mgr.DeleteProjectMarkdown(tc.projectID, tc.relPath); !errors.Is(err, tc.wantErr) {
				t.Fatalf("DeleteProjectMarkdown(%q, %q) expected %v, got %v", tc.projectID, tc.relPath, tc.wantErr, err)
			}
		})
	}

	t.Run("ListSources detects escaping symlink", func(t *testing.T) {
		if _, err := mgr.ListSources("CT-26114"); !errors.Is(err, ErrPathEscape) {
			t.Fatalf("expected ErrPathEscape from ListSources, got %v", err)
		}
	})

	t.Run("ListDeliverables detects escaping symlink bucket", func(t *testing.T) {
		if _, err := mgr.ListDeliverables("CT-26114"); !errors.Is(err, ErrPathEscape) {
			t.Fatalf("expected ErrPathEscape from ListDeliverables, got %v", err)
		}
	})

	t.Run("ListProjects detects escaping project symlink", func(t *testing.T) {
		if _, err := mgr.ListProjects(); !errors.Is(err, ErrPathEscape) {
			t.Fatalf("expected ErrPathEscape from ListProjects, got %v", err)
		}
	})

	if _, err := os.Stat(outsideMissing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dangling symlink target outside workspace must not be created, stat err=%v", err)
	}
}

func TestProjectLifecycleListAndBundle(t *testing.T) {
	mgr, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	emptyList, err := mgr.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects on empty workspace failed: %v", err)
	}
	if emptyList == nil || len(emptyList) != 0 {
		t.Fatalf("expected non-nil empty list, got %#v", emptyList)
	}

	inputs := []CreateProjectInput{
		{ID: "CT-26107", Name: "湾屿理工科研采购", ClientOrg: "湾屿理工大学", Stage: "接口核对", Summary: "评估科研开发接口与样机借测"},
		{ID: "CT-26114", Name: "砚湖水库项目", ClientOrg: "砚湖水利局", PartnerOrg: "云帆水务", Stage: "现场复查", Summary: "推进复查配合与单一来源合规核对"},
		{ID: "CT-26110", Name: "北洄河桥梁检测", ClientOrg: "北洄交通集团", Status: ProjectStatusOnHold},
	}
	for _, in := range inputs {
		if _, err := mgr.CreateProject(in); err != nil {
			t.Fatalf("CreateProject(%s) failed: %v", in.ID, err)
		}
	}

	if _, err := mgr.CreateProject(inputs[0]); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("duplicate CreateProject expected ErrAlreadyExists, got %v", err)
	}

	invalidCreates := []struct {
		name    string
		in      CreateProjectInput
		wantErr error
	}{
		{name: "missing name", in: CreateProjectInput{ID: "CT-1", ClientOrg: "org"}, wantErr: ErrInvalidInput},
		{name: "missing client", in: CreateProjectInput{ID: "CT-2", Name: "name"}, wantErr: ErrInvalidInput},
		{name: "invalid status", in: CreateProjectInput{ID: "CT-3", Name: "n", ClientOrg: "o", Status: "invalid"}, wantErr: ErrInvalidInput},
		{name: "dot-prefixed id", in: CreateProjectInput{ID: ".demo", Name: "n", ClientOrg: "o"}, wantErr: ErrInvalidInput},
		{name: "padded id", in: CreateProjectInput{ID: " CT-5", Name: "n", ClientOrg: "o"}, wantErr: ErrInvalidInput},
		{name: "traversal id", in: CreateProjectInput{ID: "../CT-4", Name: "n", ClientOrg: "o"}, wantErr: ErrPathEscape},
	}
	for _, tc := range invalidCreates {
		t.Run("CreateProject/"+tc.name, func(t *testing.T) {
			if _, err := mgr.CreateProject(tc.in); !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected %v, got %v", tc.wantErr, err)
			}
		})
	}

	list, err := mgr.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	gotIDs := []string{list[0].ID, list[1].ID, list[2].ID}
	wantIDs := []string{"CT-26114", "CT-26110", "CT-26107"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("project order mismatch: got %v, want %v", gotIDs, wantIDs)
	}
	if list[0].PartnerOrg != "云帆水务" || list[1].Status != ProjectStatusOnHold {
		t.Fatalf("unexpected summary fields: %+v", list)
	}

	bundle, err := mgr.GetProjectBundle("CT-26114")
	if err != nil {
		t.Fatalf("GetProjectBundle failed: %v", err)
	}
	if bundle.Project.ID != "CT-26114" || bundle.AgentMD == "" {
		t.Fatalf("unexpected bundle project/agent_md: %+v", bundle)
	}
	if bundle.Audits.Records == nil || len(bundle.Audits.Records) != 0 {
		t.Fatalf("expected empty non-nil audits records, got %#v", bundle.Audits.Records)
	}
	if bundle.LastDiff != nil {
		t.Fatalf("expected nil LastDiff when .last_diff.json missing, got %+v", bundle.LastDiff)
	}
	if bundle.Sources == nil || bundle.Deliverables == nil {
		t.Fatalf("expected non-nil L0 slices in bundle")
	}

	if err := mgr.SaveAudits("CT-26114", AuditsFile{
		Records: map[string]FirewallAuditRecord{
			"deliverables/person-qiu/清单.md": {
				CheckedAt:   "2026-12-25T10:00:00Z",
				RecipientID: "person-qiu",
				Passed:      true,
				Checks:      nil,
			},
		},
	}); err != nil {
		t.Fatalf("SaveAudits failed: %v", err)
	}
	if err := mgr.SaveLastDiff("CT-26114", ProjectDiff{
		ComputedAt:     "2026-12-25T10:05:00Z",
		SourcesChanged: []string{"sources/2026-12-25_纪要.md"},
		AgentMDChanged: true,
	}); err != nil {
		t.Fatalf("SaveLastDiff failed: %v", err)
	}

	bundle, err = mgr.GetProjectBundle("CT-26114")
	if err != nil {
		t.Fatalf("GetProjectBundle with derived files failed: %v", err)
	}
	if bundle.LastDiff == nil || !bundle.LastDiff.AgentMDChanged || len(bundle.LastDiff.SourcesChanged) != 1 {
		t.Fatalf("unexpected LastDiff: %+v", bundle.LastDiff)
	}
	rec, ok := bundle.Audits.Records["deliverables/person-qiu/清单.md"]
	if !ok || !rec.Passed || rec.Checks == nil {
		t.Fatalf("unexpected audit record: %+v", rec)
	}

	if _, err := mgr.GetProjectBundle("CT-99999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing project bundle expected ErrNotFound, got %v", err)
	}
}

func TestJSONNormalizationAndStrictDecode(t *testing.T) {
	mgr, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库",
		ClientOrg: "砚湖水利局",
	}); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	t.Run("nil slices and maps serialize without null", func(t *testing.T) {
		if err := mgr.SaveProject("CT-26114", Project{
			ID:        "CT-26114",
			Name:      "砚湖水库",
			ClientOrg: "砚湖水利局",
			Status:    ProjectStatusActive,
			Stage:     "复查中",
			Summary:   "测试空集合归一化",
			CardUpdates: []CardUpdate{
				{ID: "cu-1", Field: "budget", OldValue: "100", NewValue: "120", Reason: "更新", Status: CardUpdateStatusPending, Evidence: nil},
			},
			Conflicts: []Conflict{
				{ID: "cf-1", Topic: "范围", Sides: []ConflictSide{{PersonID: "p1", Stance: "保留", Evidence: nil}}},
			},
		}); err != nil {
			t.Fatalf("SaveProject failed: %v", err)
		}

		if err := mgr.SavePeople("CT-26114", PeopleFile{
			People: []Person{
				{ID: "p1", Name: "邱工", Org: "设计院", Role: PersonRoleClientTech, Concerns: nil, Boundaries: nil},
			},
		}); err != nil {
			t.Fatalf("SavePeople failed: %v", err)
		}

		if err := mgr.SaveBoard("CT-26114", BoardFile{Items: nil}); err != nil {
			t.Fatalf("SaveBoard failed: %v", err)
		}

		if err := mgr.SaveAudits("CT-26114", AuditsFile{
			Records: map[string]FirewallAuditRecord{
				"deliverables/_shared/memo.md": {CheckedAt: "2026-12-25T10:00:00Z", Passed: true, Checks: nil},
			},
		}); err != nil {
			t.Fatalf("SaveAudits failed: %v", err)
		}

		if err := mgr.SaveLastDiff("CT-26114", ProjectDiff{ComputedAt: "2026-12-25T10:00:00Z"}); err != nil {
			t.Fatalf("SaveLastDiff failed: %v", err)
		}

		jsonFiles := []string{
			"project.json",
			"people.json",
			"board.json",
			".audits.json",
			".last_diff.json",
		}
		for _, name := range jsonFiles {
			raw, err := os.ReadFile(filepath.Join(mgr.DataDir(), "projects", "CT-26114", name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			if strings.Contains(string(raw), ": null") {
				t.Fatalf("%s contains null value:\n%s", name, string(raw))
			}
			if !json.Valid(raw) {
				t.Fatalf("%s is not valid JSON", name)
			}
		}

		if err := mgr.SaveAudits("CT-26114", AuditsFile{Records: nil}); err != nil {
			t.Fatalf("SaveAudits nil map failed: %v", err)
		}
		rawAudits, err := os.ReadFile(filepath.Join(mgr.DataDir(), "projects", "CT-26114", ".audits.json"))
		if err != nil {
			t.Fatalf("read .audits.json: %v", err)
		}
		if strings.Contains(string(rawAudits), ": null") || !strings.Contains(string(rawAudits), `"records": {}`) {
			t.Fatalf("expected empty records map in .audits.json, got:\n%s", string(rawAudits))
		}
	})

	t.Run("DisallowUnknownFields rejects unknown fields and trailing data", func(t *testing.T) {
		projDir := filepath.Join(mgr.DataDir(), "projects", "CT-26114")
		cases := []struct {
			name    string
			file    string
			payload string
			readFn  func() error
		}{
			{
				name:    "project unknown field",
				file:    "project.json",
				payload: `{"id":"CT-26114","name":"A","client_org":"B","status":"active","stage":"S","summary":"M","workstreams":[],"card_updates":[],"conflicts":[],"guardrails":[],"unexpected":true}`,
				readFn:  func() error { _, err := mgr.ReadProject("CT-26114"); return err },
			},
			{
				name:    "people unknown field",
				file:    "people.json",
				payload: `{"people":[],"extra":1}`,
				readFn:  func() error { _, err := mgr.ReadPeople("CT-26114"); return err },
			},
			{
				name:    "board unknown field",
				file:    "board.json",
				payload: `{"items":[{"id":"b1","title":"t","description":"d","column":"todo","ghost":true}]}`,
				readFn:  func() error { _, err := mgr.ReadBoard("CT-26114"); return err },
			},
			{
				name:    "audits unknown field",
				file:    ".audits.json",
				payload: `{"records":{},"unknown":"x"}`,
				readFn:  func() error { _, err := mgr.ReadAudits("CT-26114"); return err },
			},
			{
				name:    "last diff unknown field",
				file:    ".last_diff.json",
				payload: `{"computed_at":"2026-12-25T00:00:00Z","sources_changed":[],"card_updates_added":[],"people_changed":[],"board_transitions":[],"deliverables_updated":[],"agent_md_changed":false,"bogus":1}`,
				readFn:  func() error { _, err := mgr.ReadLastDiff("CT-26114"); return err },
			},
			{
				name:    "trailing json object",
				file:    "board.json",
				payload: `{"items":[]} {"items":[]}`,
				readFn:  func() error { _, err := mgr.ReadBoard("CT-26114"); return err },
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if err := os.WriteFile(filepath.Join(projDir, tc.file), []byte(tc.payload), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := tc.readFn(); err == nil {
					t.Fatalf("expected strict decode error for %s", tc.name)
				}
			})
		}
	})
}

func TestMarkdownCRUDAndL0Index(t *testing.T) {
	mgr, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库",
		ClientOrg: "砚湖水利局",
	}); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	if err := mgr.WriteAgentMD("CT-26114", "# 更新后的项目盘面\n重点推进复查配合。\n"); err != nil {
		t.Fatalf("WriteAgentMD failed: %v", err)
	}
	agentContent, err := mgr.ReadAgentMD("CT-26114")
	if err != nil || !strings.Contains(agentContent, "重点推进复查配合") {
		t.Fatalf("ReadAgentMD unexpected result: content=%q err=%v", agentContent, err)
	}

	sourcesToWrite := map[string]struct {
		content   string
		wantLines int
	}{
		"sources/2026-12-22_现场录音.md": {content: "第一行\n第二行\n第三行\n", wantLines: 3},
		"sources/2026-12-20_历史卡片.md": {content: "无尾部换行单行内容", wantLines: 1},
		"sources/2026-12-25_空白占位.md": {content: "", wantLines: 0},
	}
	for rel, spec := range sourcesToWrite {
		if err := mgr.WriteProjectMarkdown("CT-26114", rel, spec.content); err != nil {
			t.Fatalf("WriteProjectMarkdown(%s) failed: %v", rel, err)
		}
	}

	delivsToWrite := map[string]struct {
		content   string
		wantLines int
	}{
		"deliverables/person-qiu/复查配合资料清单.md": {content: "1. 样片\n2. 坐标基准", wantLines: 2},
		"deliverables/_shared/项目备忘.md":        {content: "通用备忘\r\n第二行\r\n", wantLines: 2},
		"deliverables/person-chen/合规说明.md":    {content: "单一来源合规说明\n", wantLines: 1},
	}
	for rel, spec := range delivsToWrite {
		if err := mgr.WriteProjectMarkdown("CT-26114", rel, spec.content); err != nil {
			t.Fatalf("WriteProjectMarkdown(%s) failed: %v", rel, err)
		}
	}

	// Non-markdown and dot files should be ignored by L0 listings.
	projRoot := filepath.Join(mgr.DataDir(), "projects", "CT-26114")
	if err := os.WriteFile(filepath.Join(projRoot, "sources", "ignore.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projRoot, "sources", ".hidden.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projRoot, "deliverables", "flat.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	sources, err := mgr.ListSources("CT-26114")
	if err != nil {
		t.Fatalf("ListSources failed: %v", err)
	}
	wantSourceOrder := []string{
		"sources/2026-12-20_历史卡片.md",
		"sources/2026-12-22_现场录音.md",
		"sources/2026-12-25_空白占位.md",
	}
	if len(sources) != len(wantSourceOrder) {
		t.Fatalf("ListSources count mismatch: got %d (%+v)", len(sources), sources)
	}
	for i, wantRel := range wantSourceOrder {
		got := sources[i]
		spec := sourcesToWrite[wantRel]
		if got.RelPath != wantRel {
			t.Fatalf("source[%d] RelPath=%q, want %q", i, got.RelPath, wantRel)
		}
		if got.SizeBytes != int64(len(spec.content)) {
			t.Fatalf("source[%s] SizeBytes=%d, want %d", wantRel, got.SizeBytes, len(spec.content))
		}
		if got.Lines != spec.wantLines {
			t.Fatalf("source[%s] Lines=%d, want %d", wantRel, got.Lines, spec.wantLines)
		}
		if _, err := time.Parse(time.RFC3339, got.UpdatedAt); err != nil {
			t.Fatalf("source[%s] UpdatedAt=%q invalid RFC3339: %v", wantRel, got.UpdatedAt, err)
		}
	}

	delivs, err := mgr.ListDeliverables("CT-26114")
	if err != nil {
		t.Fatalf("ListDeliverables failed: %v", err)
	}
	wantDelivOrder := []string{
		"deliverables/_shared/项目备忘.md",
		"deliverables/person-chen/合规说明.md",
		"deliverables/person-qiu/复查配合资料清单.md",
	}
	if len(delivs) != len(wantDelivOrder) {
		t.Fatalf("ListDeliverables count mismatch: got %d (%+v)", len(delivs), delivs)
	}
	for i, wantRel := range wantDelivOrder {
		got := delivs[i]
		spec := delivsToWrite[wantRel]
		if got.RelPath != wantRel || got.SizeBytes != int64(len(spec.content)) || got.Lines != spec.wantLines {
			t.Fatalf("deliverable[%d] mismatch: got %+v, want rel=%s size=%d lines=%d", i, got, wantRel, len(spec.content), spec.wantLines)
		}
		if _, err := time.Parse(time.RFC3339, got.UpdatedAt); err != nil {
			t.Fatalf("deliverable[%s] invalid RFC3339 UpdatedAt=%q: %v", wantRel, got.UpdatedAt, err)
		}
	}

	gotBody, err := mgr.ReadProjectMarkdown("CT-26114", "deliverables/person-qiu/复查配合资料清单.md")
	if err != nil || gotBody != "1. 样片\n2. 坐标基准" {
		t.Fatalf("ReadProjectMarkdown mismatch: body=%q err=%v", gotBody, err)
	}

	if err := mgr.DeleteProjectMarkdown("CT-26114", "deliverables/person-qiu/复查配合资料清单.md"); err != nil {
		t.Fatalf("DeleteProjectMarkdown failed: %v", err)
	}
	if _, err := mgr.ReadProjectMarkdown("CT-26114", "deliverables/person-qiu/复查配合资料清单.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	if err := mgr.DeleteProjectMarkdown("CT-26114", "deliverables/person-qiu/复查配合资料清单.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete expected ErrNotFound, got %v", err)
	}

	afterDelivs, err := mgr.ListDeliverables("CT-26114")
	if err != nil || len(afterDelivs) != 2 {
		t.Fatalf("expected 2 deliverables after delete, got %d err=%v", len(afterDelivs), err)
	}
}

func TestAtomicWriteConcurrencyAndCleanup(t *testing.T) {
	mgr, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库",
		ClientOrg: "砚湖水利局",
	}); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	const workers = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers*2)

	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			bf := BoardFile{
				Items: []BoardItem{
					{
						ID:          fmt.Sprintf("item-%d", idx),
						Title:       "并发写入验证",
						Description: "确认原子替换不会产生半写 JSON",
						Column:      BoardColumnTodo,
					},
				},
			}
			if err := mgr.SaveBoard("CT-26114", bf); err != nil {
				errCh <- err
				return
			}
			if _, err := mgr.ReadBoard("CT-26114"); err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent atomic save/read failed: %v", err)
	}

	entries, err := os.ReadDir(filepath.Join(mgr.DataDir(), "projects", "CT-26114"))
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			t.Fatalf("leftover temp file found: %s", entry.Name())
		}
	}
}

func TestMissingProjectAndSymlinkLoop(t *testing.T) {
	mgr, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	missingOps := []struct {
		name string
		fn   func() error
	}{
		{name: "ReadProject", fn: func() error { _, err := mgr.ReadProject("CT-MISSING"); return err }},
		{name: "SaveProject", fn: func() error { return mgr.SaveProject("CT-MISSING", Project{ID: "CT-MISSING"}) }},
		{name: "ReadPeople", fn: func() error { _, err := mgr.ReadPeople("CT-MISSING"); return err }},
		{name: "SavePeople", fn: func() error { return mgr.SavePeople("CT-MISSING", PeopleFile{}) }},
		{name: "ReadBoard", fn: func() error { _, err := mgr.ReadBoard("CT-MISSING"); return err }},
		{name: "SaveBoard", fn: func() error { return mgr.SaveBoard("CT-MISSING", BoardFile{}) }},
		{name: "ReadAudits", fn: func() error { _, err := mgr.ReadAudits("CT-MISSING"); return err }},
		{name: "SaveAudits", fn: func() error { return mgr.SaveAudits("CT-MISSING", AuditsFile{}) }},
		{name: "ReadLastDiff", fn: func() error { _, err := mgr.ReadLastDiff("CT-MISSING"); return err }},
		{name: "SaveLastDiff", fn: func() error { return mgr.SaveLastDiff("CT-MISSING", ProjectDiff{}) }},
		{name: "ReadAgentMD", fn: func() error { _, err := mgr.ReadAgentMD("CT-MISSING"); return err }},
		{name: "WriteAgentMD", fn: func() error { return mgr.WriteAgentMD("CT-MISSING", "x") }},
		{name: "ListSources", fn: func() error { _, err := mgr.ListSources("CT-MISSING"); return err }},
		{name: "ListDeliverables", fn: func() error { _, err := mgr.ListDeliverables("CT-MISSING"); return err }},
	}
	for _, tc := range missingOps {
		t.Run("MissingProject/"+tc.name, func(t *testing.T) {
			if err := tc.fn(); !errors.Is(err, ErrNotFound) {
				t.Fatalf("%s on missing project expected ErrNotFound, got %v", tc.name, err)
			}
		})
	}

	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库",
		ClientOrg: "砚湖水利局",
	}); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	t.Run("symlink loop rejected as ErrPathEscape", func(t *testing.T) {
		sourcesDir := filepath.Join(mgr.DataDir(), "projects", "CT-26114", "sources")
		linkA := filepath.Join(sourcesDir, "loop-a.md")
		linkB := filepath.Join(sourcesDir, "loop-b.md")
		if err := os.Symlink(linkB, linkA); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(linkA, linkB); err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.ReadProjectMarkdown("CT-26114", "sources/loop-a.md"); !errors.Is(err, ErrPathEscape) {
			t.Fatalf("expected ErrPathEscape on symlink loop, got %v", err)
		}
	})

	t.Run("missing sources and deliverables dirs return empty slices", func(t *testing.T) {
		projRoot := filepath.Join(mgr.DataDir(), "projects", "CT-26114")
		if err := os.RemoveAll(filepath.Join(projRoot, "sources")); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(projRoot, "deliverables")); err != nil {
			t.Fatal(err)
		}
		sources, err := mgr.ListSources("CT-26114")
		if err != nil || sources == nil || len(sources) != 0 {
			t.Fatalf("expected empty non-nil sources, got %#v err=%v", sources, err)
		}
		delivs, err := mgr.ListDeliverables("CT-26114")
		if err != nil || delivs == nil || len(delivs) != 0 {
			t.Fatalf("expected empty non-nil deliverables, got %#v err=%v", delivs, err)
		}
	})
}

func TestDeleteProjectMarkdownPreservesSymlinkTarget(t *testing.T) {
	mgr, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库",
		ClientOrg: "砚湖水利局",
	}); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	const srcContent = "原始拜访录音记录\n"
	if err := mgr.WriteProjectMarkdown("CT-26114", "sources/notes.md", srcContent); err != nil {
		t.Fatalf("write source failed: %v", err)
	}
	sourcesDir := filepath.Join(mgr.DataDir(), "projects", "CT-26114", "sources")
	aliasPath := filepath.Join(sourcesDir, "copy.md")
	if err := os.Symlink("notes.md", aliasPath); err != nil {
		t.Fatalf("symlink failed: %v", err)
	}

	if err := mgr.DeleteProjectMarkdown("CT-26114", "sources/copy.md"); err != nil {
		t.Fatalf("DeleteProjectMarkdown on symlink failed: %v", err)
	}
	if _, err := os.Lstat(aliasPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected symlink entry copy.md removed, stat err=%v", err)
	}
	gotSrc, err := mgr.ReadProjectMarkdown("CT-26114", "sources/notes.md")
	if err != nil || gotSrc != srcContent {
		t.Fatalf("original source must remain intact: content=%q err=%v", gotSrc, err)
	}
	listed, err := mgr.ListSources("CT-26114")
	if err != nil || len(listed) != 1 || listed[0].RelPath != "sources/notes.md" {
		t.Fatalf("expected only sources/notes.md in L0 index, got %+v err=%v", listed, err)
	}

	const delivContent = "给邱工的复查清单\n"
	if err := mgr.WriteProjectMarkdown("CT-26114", "deliverables/person-qiu/orig.md", delivContent); err != nil {
		t.Fatalf("write deliverable failed: %v", err)
	}
	bucketDir := filepath.Join(mgr.DataDir(), "projects", "CT-26114", "deliverables", "person-qiu")
	if err := os.Symlink("orig.md", filepath.Join(bucketDir, "alias.md")); err != nil {
		t.Fatalf("deliverable symlink failed: %v", err)
	}
	if err := mgr.DeleteProjectMarkdown("CT-26114", "deliverables/person-qiu/alias.md"); err != nil {
		t.Fatalf("delete deliverable symlink failed: %v", err)
	}
	gotDeliv, err := mgr.ReadProjectMarkdown("CT-26114", "deliverables/person-qiu/orig.md")
	if err != nil || gotDeliv != delivContent {
		t.Fatalf("original deliverable must remain intact: content=%q err=%v", gotDeliv, err)
	}
}

func TestCreateProjectAtomicVisibilityAndConcurrency(t *testing.T) {
	mgr, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	t.Run("concurrent creations never expose partial projects", func(t *testing.T) {
		const total = 15
		done := make(chan struct{})
		errCh := make(chan error, 64)

		var readerWG sync.WaitGroup
		for range 3 {
			readerWG.Add(1)
			go func() {
				defer readerWG.Done()
				for {
					select {
					case <-done:
						return
					default:
						projects, err := mgr.ListProjects()
						if err != nil {
							errCh <- fmt.Errorf("ListProjects: %w", err)
							return
						}
						for _, p := range projects {
							if _, err := mgr.GetProjectBundle(p.ID); err != nil {
								errCh <- fmt.Errorf("GetProjectBundle(%s): %w", p.ID, err)
								return
							}
						}
					}
				}
			}()
		}

		var writerWG sync.WaitGroup
		for i := range total {
			writerWG.Add(1)
			go func(idx int) {
				defer writerWG.Done()
				if _, err := mgr.CreateProject(CreateProjectInput{
					ID:        fmt.Sprintf("CT-%05d", 26200+idx),
					Name:      fmt.Sprintf("并发项目-%d", idx),
					ClientOrg: "测试客户",
				}); err != nil {
					errCh <- err
				}
			}(i)
		}
		writerWG.Wait()
		close(done)
		readerWG.Wait()
		close(errCh)

		for err := range errCh {
			t.Fatalf("unexpected concurrent visibility error: %v", err)
		}
	})

	t.Run("duplicate concurrent creates return ErrAlreadyExists cleanly", func(t *testing.T) {
		const racers = 8
		results := make(chan error, racers)
		var wg sync.WaitGroup
		for range racers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := mgr.CreateProject(CreateProjectInput{
					ID:        "CT-RACE",
					Name:      "竞争项目",
					ClientOrg: "客户",
				})
				results <- err
			}()
		}
		wg.Wait()
		close(results)

		var okCount, existsCount int
		for err := range results {
			switch {
			case err == nil:
				okCount++
			case errors.Is(err, ErrAlreadyExists):
				existsCount++
			default:
				t.Fatalf("unexpected error in concurrent duplicate create: %v", err)
			}
		}
		if okCount != 1 || existsCount != racers-1 {
			t.Fatalf("expected 1 success and %d ErrAlreadyExists, got ok=%d exists=%d", racers-1, okCount, existsCount)
		}

		entries, err := os.ReadDir(filepath.Join(mgr.DataDir(), "projects"))
		if err != nil {
			t.Fatalf("ReadDir projects failed: %v", err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".creating-") {
				t.Fatalf("leftover staging dir found: %s", entry.Name())
			}
		}
	})
}

func TestProjectIDConsistency(t *testing.T) {
	mgr, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	for _, id := range []string{"CT-A", "CT-B"} {
		if _, err := mgr.CreateProject(CreateProjectInput{
			ID:        id,
			Name:      "项目 " + id,
			ClientOrg: "客户 " + id,
		}); err != nil {
			t.Fatalf("CreateProject(%s) failed: %v", id, err)
		}
	}

	if err := mgr.SaveProject("CT-A", Project{
		ID:        "CT-B",
		Name:      "篡改后的 A",
		ClientOrg: "客户 A",
		Status:    ProjectStatusActive,
		Stage:     "跟进中",
		Summary:   "测试 ID 不一致拦截",
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("SaveProject with mismatched ID expected ErrInvalidInput, got %v", err)
	}

	projA, err := mgr.ReadProject("CT-A")
	if err != nil || projA.ID != "CT-A" {
		t.Fatalf("CT-A should remain intact after rejected save: %+v err=%v", projA, err)
	}

	corrupt := `{"id":"CT-B","name":"篡改","client_org":"客户","status":"active","stage":"跟进中","summary":"摘要","workstreams":[],"card_updates":[],"conflicts":[],"guardrails":[]}`
	if err := os.WriteFile(filepath.Join(mgr.DataDir(), "projects", "CT-A", "project.json"), []byte(corrupt), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ReadProject("CT-A"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("ReadProject with mismatched disk ID expected ErrInvalidInput, got %v", err)
	}
	if _, err := mgr.ListProjects(); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("ListProjects with mismatched disk ID expected ErrInvalidInput, got %v", err)
	}
}

func TestStrictJSONRejectsTopLevelNull(t *testing.T) {
	mgr, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库",
		ClientOrg: "砚湖水利局",
	}); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	projDir := filepath.Join(mgr.DataDir(), "projects", "CT-26114")
	cases := []struct {
		name    string
		file    string
		payload string
		readFn  func() error
	}{
		{name: "project null", file: "project.json", payload: "null\n", readFn: func() error { _, err := mgr.ReadProject("CT-26114"); return err }},
		{name: "people null", file: "people.json", payload: "  null ", readFn: func() error { _, err := mgr.ReadPeople("CT-26114"); return err }},
		{name: "board null", file: "board.json", payload: "null", readFn: func() error { _, err := mgr.ReadBoard("CT-26114"); return err }},
		{name: "audits null", file: ".audits.json", payload: "null", readFn: func() error { _, err := mgr.ReadAudits("CT-26114"); return err }},
		{name: "last_diff null", file: ".last_diff.json", payload: "null", readFn: func() error { _, err := mgr.ReadLastDiff("CT-26114"); return err }},
		{name: "board array", file: "board.json", payload: "[]", readFn: func() error { _, err := mgr.ReadBoard("CT-26114"); return err }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(projDir, tc.file), []byte(tc.payload), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := tc.readFn(); err == nil {
				t.Fatalf("expected error for %s payload %q", tc.name, tc.payload)
			}
		})
	}
}

func TestL0IndexConcurrentVersionConsistency(t *testing.T) {
	mgr, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库",
		ClientOrg: "砚湖水利局",
	}); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	const (
		verA = "x"
		verB = "a\nb\nc\n"
	)
	if err := mgr.WriteProjectMarkdown("CT-26114", "sources/live.md", verA); err != nil {
		t.Fatal(err)
	}
	if err := mgr.WriteProjectMarkdown("CT-26114", "deliverables/person-qiu/live.md", verA); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	errCh := make(chan error, 8)
	var writerWG sync.WaitGroup
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		for i := range 200 {
			body := verA
			if i%2 == 1 {
				body = verB
			}
			if err := mgr.WriteProjectMarkdown("CT-26114", "sources/live.md", body); err != nil {
				errCh <- err
				return
			}
			if err := mgr.WriteProjectMarkdown("CT-26114", "deliverables/person-qiu/live.md", body); err != nil {
				errCh <- err
				return
			}
		}
		close(done)
	}()

	isValidPair := func(fe FileEntry) bool {
		return (fe.SizeBytes == int64(len(verA)) && fe.Lines == 1) ||
			(fe.SizeBytes == int64(len(verB)) && fe.Lines == 3)
	}

	var readerWG sync.WaitGroup
	for range 2 {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for {
				select {
				case <-done:
					return
				default:
					sources, err := mgr.ListSources("CT-26114")
					if err != nil {
						errCh <- err
						return
					}
					for _, fe := range sources {
						if !isValidPair(fe) {
							errCh <- fmt.Errorf("mixed source FileEntry metadata: %+v", fe)
							return
						}
					}
					delivs, err := mgr.ListDeliverables("CT-26114")
					if err != nil {
						errCh <- err
						return
					}
					for _, fe := range delivs {
						if !isValidPair(fe) {
							errCh <- fmt.Errorf("mixed deliverable FileEntry metadata: %+v", fe)
							return
						}
					}
				}
			}
		}()
	}

	writerWG.Wait()
	readerWG.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestGetProjectBundleAfterDeletingAgentMD(t *testing.T) {
	mgr, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库",
		ClientOrg: "砚湖水利局",
	}); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	if err := mgr.DeleteProjectMarkdown("CT-26114", "AGENT.md"); err != nil {
		t.Fatalf("delete AGENT.md failed: %v", err)
	}
	if _, err := mgr.ReadAgentMD("CT-26114"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ReadAgentMD expected ErrNotFound after delete, got %v", err)
	}

	bundle, err := mgr.GetProjectBundle("CT-26114")
	if err != nil {
		t.Fatalf("GetProjectBundle should succeed after AGENT.md deleted, got %v", err)
	}
	if bundle.AgentMD != "" {
		t.Fatalf("expected empty AgentMD in bundle, got %q", bundle.AgentMD)
	}
}
