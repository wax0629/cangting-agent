package seed

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

func TestEnsureInitializedAndReset(t *testing.T) {
	t.Run("empty dataDir returns error", func(t *testing.T) {
		if _, err := EnsureInitialized("   "); err == nil {
			t.Fatal("EnsureInitialized should reject blank dataDir")
		}
		if err := Reset(""); err == nil {
			t.Fatal("Reset should reject blank dataDir")
		}
	})

	t.Run("first init, idempotent preservation, and factory reset", func(t *testing.T) {
		dataDir := t.TempDir()

		initialized, err := EnsureInitialized(dataDir)
		if err != nil {
			t.Fatalf("first EnsureInitialized failed: %v", err)
		}
		if !initialized {
			t.Fatal("first EnsureInitialized should report initialized=true")
		}

		manualPath := filepath.Join(dataDir, "company", "product-manual.md")
		wantManual, err := fs.ReadFile(assetsFS, "assets/company/product-manual.md")
		if err != nil {
			t.Fatalf("read embedded product-manual.md: %v", err)
		}
		gotManual, err := os.ReadFile(manualPath)
		if err != nil {
			t.Fatalf("read materialized product-manual.md: %v", err)
		}
		if !bytes.Equal(gotManual, wantManual) {
			t.Fatal("materialized product-manual.md does not match embedded asset")
		}

		projectsDir := filepath.Join(dataDir, "projects")
		info, err := os.Stat(projectsDir)
		if err != nil || !info.IsDir() {
			t.Fatalf("expected projects directory to exist, err=%v", err)
		}

		customManual := []byte("# 人工修订后的产品手册\n")
		if err := os.WriteFile(manualPath, customManual, 0o644); err != nil {
			t.Fatalf("modify product-manual.md: %v", err)
		}
		extraProjectFile := filepath.Join(dataDir, "projects", "CT-CUSTOM", "AGENT.md")
		if err := os.MkdirAll(filepath.Dir(extraProjectFile), 0o750); err != nil {
			t.Fatalf("mkdir custom project: %v", err)
		}
		if err := os.WriteFile(extraProjectFile, []byte("# 自定义项目\n"), 0o644); err != nil {
			t.Fatalf("write custom project file: %v", err)
		}
		unrelatedFile := filepath.Join(dataDir, "eri-sessions.db")
		if err := os.WriteFile(unrelatedFile, []byte("keep-me"), 0o644); err != nil {
			t.Fatalf("write unrelated top-level file: %v", err)
		}

		initialized, err = EnsureInitialized(dataDir)
		if err != nil {
			t.Fatalf("second EnsureInitialized failed: %v", err)
		}
		if initialized {
			t.Fatal("second EnsureInitialized should report initialized=false")
		}

		gotAfterSecond, err := os.ReadFile(manualPath)
		if err != nil {
			t.Fatalf("read product-manual.md after second init: %v", err)
		}
		if !bytes.Equal(gotAfterSecond, customManual) {
			t.Fatal("second EnsureInitialized overwrote user modification")
		}
		if _, err := os.Stat(extraProjectFile); err != nil {
			t.Fatalf("second EnsureInitialized removed user project file: %v", err)
		}

		if err := Reset(dataDir); err != nil {
			t.Fatalf("Reset failed: %v", err)
		}

		gotAfterReset, err := os.ReadFile(manualPath)
		if err != nil {
			t.Fatalf("read product-manual.md after Reset: %v", err)
		}
		if !bytes.Equal(gotAfterReset, wantManual) {
			t.Fatal("Reset did not restore factory product-manual.md")
		}
		if _, err := os.Stat(extraProjectFile); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Reset should remove extra user project file, got err=%v", err)
		}
		unrelatedData, err := os.ReadFile(unrelatedFile)
		if err != nil {
			t.Fatalf("Reset should preserve unrelated top-level file: %v", err)
		}
		if string(unrelatedData) != "keep-me" {
			t.Fatalf("unrelated top-level file altered: %q", string(unrelatedData))
		}
	})
}

func TestEmbeddedSeedAssets(t *testing.T) {
	dataDir := t.TempDir()
	if _, err := EnsureInitialized(dataDir); err != nil {
		t.Fatalf("EnsureInitialized failed: %v", err)
	}

	manualPath := filepath.Join(dataDir, "company", "product-manual.md")
	manualBytes, err := os.ReadFile(manualPath)
	if err != nil {
		t.Fatalf("read product-manual.md: %v", err)
	}
	manualText := string(manualBytes)
	for _, want := range []string{
		"沧汀水下科技",
		"汐眼 S2",
		"主机",
		"控制端",
		"照明",
		"可见光相机",
		"图像声呐",
		"定位附件",
		"定制工具",
		"接口清单",
		"借测",
		"工程团队",
		"研发团队",
	} {
		if !strings.Contains(manualText, want) {
			t.Errorf("company/product-manual.md missing required content %q", want)
		}
	}

	if err := validateSeedRoot(dataDir); err != nil {
		t.Fatalf("embedded seed assets failed contract self-check:\n%v", err)
	}
	if err := validateSeedRoot(assetsRoot); err != nil {
		t.Fatalf("on-disk assets directory failed contract self-check:\n%v", err)
	}
}

func TestValidateSeedRootSyntheticFixtures(t *testing.T) {
	t.Run("valid synthetic project with cross-line whitespace quotes", func(t *testing.T) {
		root := writeValidSyntheticSeed(t)
		if err := validateSeedRoot(root); err != nil {
			t.Fatalf("expected valid synthetic fixture to pass, got:\n%v", err)
		}
	})

	cases := []struct {
		name      string
		mutate    func(t *testing.T, root string)
		wantError string
	}{
		{
			name: "product manual with YAML frontmatter",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "company", "product-manual.md"), "---\ntitle: manual\n---\n# 手册\n")
			},
			wantError: "YAML frontmatter",
		},
		{
			name: "project.json unknown field",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "project.json"), `"id":`, `"unknown_field": true, "id":`)
			},
			wantError: "unknown field",
		},
		{
			name: "people.json unknown field",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "people.json"), `"people":`, `"extra": 1, "people":`)
			},
			wantError: "unknown field",
		},
		{
			name: "board.json unknown field",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "board.json"), `"items":`, `"extra": 1, "items":`)
			},
			wantError: "unknown field",
		},
		{
			name: ".audits.json unknown field",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", ".audits.json"), `"records":`, `"extra": 1, "records":`)
			},
			wantError: "unknown field",
		},
		{
			name: "AGENT.md with YAML frontmatter",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "projects", "CT-99999", "AGENT.md"), "---\nproject: CT-99999\n---\n# 盘面\n")
			},
			wantError: "YAML frontmatter",
		},
		{
			name: "source markdown with YAML frontmatter",
			mutate: func(t *testing.T, root string) {
				p := filepath.Join(root, "projects", "CT-99999", "sources", "2026-12-22_现场录音.md")
				writeTestFile(t, p, "---\nsource: audio\n---\n"+mustReadString(t, p))
			},
			wantError: "YAML frontmatter",
		},
		{
			name: "deliverable markdown empty",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "projects", "CT-99999", "deliverables", "person-li", "配合清单.md"), "   \n\t\n")
			},
			wantError: "empty",
		},
		{
			name: "evidence source file missing",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "project.json"), "sources/2026-12-22_现场录音.md", "sources/missing.md")
			},
			wantError: "missing source",
		},
		{
			name: "evidence source path traversal rejected",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "project.json"), "sources/2026-12-22_现场录音.md", "../AGENT.md")
			},
			wantError: "must stay under sources/",
		},
		{
			name: "evidence quote shorter than 4 non-space runes",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "project.json"), `下周三之前\n必须确认\t接口清单`, "下 周 三")
			},
			wantError: "fewer than 4",
		},
		{
			name: "evidence quote not found in source",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "project.json"), `下周三之前\n必须确认\t接口清单`, "完全捏造不存在的原话")
			},
			wantError: "not found",
		},
		{
			name: "board deliverable_path missing",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "board.json"), "deliverables/person-li/配合清单.md", "deliverables/person-li/不存在.md")
			},
			wantError: "missing deliverable",
		},
		{
			name: "audit record key missing deliverable",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", ".audits.json"), "deliverables/person-li/配合清单.md", "deliverables/person-li/幽灵草稿.md")
			},
			wantError: "missing deliverable",
		},
		{
			name: "board target_person_id unknown",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "board.json"), `"target_person_id": "person-li"`, `"target_person_id": "person-ghost"`)
			},
			wantError: "unknown target_person_id",
		},
		{
			name: "deliverable subdirectory for unknown person",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "projects", "CT-99999", "deliverables", "person-ghost", "草稿.md"), "# 草稿\n")
			},
			wantError: "unknown person dir",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writeValidSyntheticSeed(t)
			tc.mutate(t, root)
			err := validateSeedRoot(root)
			if err == nil {
				t.Fatalf("expected validation error containing %q, got nil", tc.wantError)
			}
			if !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("expected error containing %q, got:\n%v", tc.wantError, err)
			}
		})
	}
}

// validateSeedRoot runs the full Slice M1 contract check over company/ and every project under projects/*.
func validateSeedRoot(rootDir string) error {
	var errs []string

	manualPath := filepath.Join(rootDir, companyDirName, productManualFile)
	if err := checkPureMarkdownFile(manualPath); err != nil {
		errs = append(errs, fmt.Sprintf("company/product-manual.md: %v", err))
	}

	projectsRoot := filepath.Join(rootDir, projectsDirName)
	entries, err := os.ReadDir(projectsRoot)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Sprintf("read projects dir: %v", err))
		}
	} else {
		for _, entry := range entries {
			if !entry.IsDir() {
				errs = append(errs, fmt.Sprintf("projects/%s: unexpected non-directory entry", entry.Name()))
				continue
			}
			projectDir := filepath.Join(projectsRoot, entry.Name())
			errs = append(errs, validateProjectDir(projectDir, entry.Name())...)
		}
	}

	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "\n"))
	}
	return nil
}

func validateProjectDir(projectDir, dirName string) []string {
	var errs []string
	prefix := "projects/" + dirName

	if err := checkPureMarkdownFile(filepath.Join(projectDir, "AGENT.md")); err != nil {
		errs = append(errs, fmt.Sprintf("%s/AGENT.md: %v", prefix, err))
	}

	var proj workspace.Project
	if err := decodeStrictJSON(filepath.Join(projectDir, "project.json"), &proj); err != nil {
		errs = append(errs, fmt.Sprintf("%s/project.json: %v", prefix, err))
	}

	var people workspace.PeopleFile
	if err := decodeStrictJSON(filepath.Join(projectDir, "people.json"), &people); err != nil {
		errs = append(errs, fmt.Sprintf("%s/people.json: %v", prefix, err))
	}

	var board workspace.BoardFile
	if err := decodeStrictJSON(filepath.Join(projectDir, "board.json"), &board); err != nil {
		errs = append(errs, fmt.Sprintf("%s/board.json: %v", prefix, err))
	}

	var audits workspace.AuditsFile
	if err := decodeStrictJSON(filepath.Join(projectDir, ".audits.json"), &audits); err != nil {
		errs = append(errs, fmt.Sprintf("%s/.audits.json: %v", prefix, err))
	}

	if _, err := os.Stat(filepath.Join(projectDir, ".last_diff.json")); err == nil {
		var diff workspace.ProjectDiff
		if err := decodeStrictJSON(filepath.Join(projectDir, ".last_diff.json"), &diff); err != nil {
			errs = append(errs, fmt.Sprintf("%s/.last_diff.json: %v", prefix, err))
		}
	}

	if len(errs) > 0 {
		return errs
	}

	personIDs := make(map[string]bool, len(people.People))
	for i, p := range people.People {
		if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.Org) == "" {
			errs = append(errs, fmt.Sprintf("%s/people.json[%d]: id, name, org are required", prefix, i))
		}
		if personIDs[p.ID] {
			errs = append(errs, fmt.Sprintf("%s/people.json: duplicate person id %q", prefix, p.ID))
		}
		personIDs[p.ID] = true
		if !p.Role.IsValid() {
			errs = append(errs, fmt.Sprintf("%s/people.json[%s]: invalid role %q", prefix, p.ID, p.Role))
		}
		for _, rule := range p.Boundaries {
			errs = append(errs, validateRuleItem(projectDir, fmt.Sprintf("%s/people.json[%s].boundaries[%s]", prefix, p.ID, rule.ID), rule)...)
		}
	}

	if proj.ID != dirName {
		errs = append(errs, fmt.Sprintf("%s/project.json: id %q does not match directory name %q", prefix, proj.ID, dirName))
	}
	if strings.TrimSpace(proj.Name) == "" || strings.TrimSpace(proj.ClientOrg) == "" {
		errs = append(errs, fmt.Sprintf("%s/project.json: name and client_org are required", prefix))
	}
	if !proj.Status.IsValid() {
		errs = append(errs, fmt.Sprintf("%s/project.json: invalid status %q", prefix, proj.Status))
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(proj.Stage)); n < 1 || n > 15 {
		errs = append(errs, fmt.Sprintf("%s/project.json: stage length %d out of 1..15", prefix, n))
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(proj.Summary)); n < 1 || n > 160 {
		errs = append(errs, fmt.Sprintf("%s/project.json: summary length %d out of 1..160", prefix, n))
	}
	for _, ws := range proj.Workstreams {
		if strings.TrimSpace(ws.ID) == "" || strings.TrimSpace(ws.Title) == "" || !ws.Status.IsValid() {
			errs = append(errs, fmt.Sprintf("%s/project.json: invalid workstream %q", prefix, ws.ID))
		}
	}
	for _, cu := range proj.CardUpdates {
		loc := fmt.Sprintf("%s/project.json.card_updates[%s]", prefix, cu.ID)
		if strings.TrimSpace(cu.ID) == "" || strings.TrimSpace(cu.Field) == "" || strings.TrimSpace(cu.NewValue) == "" || strings.TrimSpace(cu.Reason) == "" {
			errs = append(errs, fmt.Sprintf("%s: required fields missing", loc))
		}
		if !cu.Status.IsValid() {
			errs = append(errs, fmt.Sprintf("%s: invalid status %q", loc, cu.Status))
		}
		if len(cu.Evidence) == 0 {
			errs = append(errs, fmt.Sprintf("%s: evidence is required", loc))
		}
		for _, ev := range cu.Evidence {
			errs = append(errs, validateEvidenceRef(projectDir, loc, ev)...)
		}
	}
	for _, cf := range proj.Conflicts {
		loc := fmt.Sprintf("%s/project.json.conflicts[%s]", prefix, cf.ID)
		if strings.TrimSpace(cf.ID) == "" || strings.TrimSpace(cf.Topic) == "" {
			errs = append(errs, fmt.Sprintf("%s: id and topic are required", loc))
		}
		for i, side := range cf.Sides {
			sideLoc := fmt.Sprintf("%s.sides[%d]", loc, i)
			if !personIDs[side.PersonID] {
				errs = append(errs, fmt.Sprintf("%s: unknown person_id %q", sideLoc, side.PersonID))
			}
			if strings.TrimSpace(side.Stance) == "" {
				errs = append(errs, fmt.Sprintf("%s: stance is required", sideLoc))
			}
			if len(side.Evidence) == 0 {
				errs = append(errs, fmt.Sprintf("%s: evidence is required", sideLoc))
			}
			for _, ev := range side.Evidence {
				errs = append(errs, validateEvidenceRef(projectDir, sideLoc, ev)...)
			}
		}
	}
	for _, rule := range proj.Guardrails {
		errs = append(errs, validateRuleItem(projectDir, fmt.Sprintf("%s/project.json.guardrails[%s]", prefix, rule.ID), rule)...)
	}

	boardIDs := make(map[string]bool, len(board.Items))
	for _, item := range board.Items {
		loc := fmt.Sprintf("%s/board.json[%s]", prefix, item.ID)
		if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Title) == "" || strings.TrimSpace(item.Description) == "" {
			errs = append(errs, fmt.Sprintf("%s: id, title, description are required", loc))
		}
		if boardIDs[item.ID] {
			errs = append(errs, fmt.Sprintf("%s: duplicate board item id", loc))
		}
		boardIDs[item.ID] = true
		if !item.Column.IsValid() {
			errs = append(errs, fmt.Sprintf("%s: invalid column %q", loc, item.Column))
		}
		if item.TargetPersonID != "" && !personIDs[item.TargetPersonID] {
			errs = append(errs, fmt.Sprintf("%s: unknown target_person_id %q", loc, item.TargetPersonID))
		}
		if item.DeliverablePath != "" {
			if err := checkProjectRelFile(projectDir, "deliverables", item.DeliverablePath); err != nil {
				errs = append(errs, fmt.Sprintf("%s.deliverable_path: %v", loc, err))
			}
		}
		if item.CrossProject != nil {
			if strings.TrimSpace(item.CrossProject.TargetProjectID) == "" || strings.TrimSpace(item.CrossProject.Reason) == "" {
				errs = append(errs, fmt.Sprintf("%s.cross_project: target_project_id and reason are required", loc))
			}
		}
		for _, ev := range item.RaisedEvidence {
			errs = append(errs, validateEvidenceRef(projectDir, loc+".raised_evidence", ev)...)
		}
		for _, ev := range item.ResolvedEvidence {
			errs = append(errs, validateEvidenceRef(projectDir, loc+".resolved_evidence", ev)...)
		}
	}

	for relPath, rec := range audits.Records {
		loc := fmt.Sprintf("%s/.audits.json[%s]", prefix, relPath)
		if err := checkProjectRelFile(projectDir, "deliverables", relPath); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", loc, err))
		}
		if rec.RecipientID != "" && rec.RecipientID != "_shared" && !personIDs[rec.RecipientID] {
			errs = append(errs, fmt.Sprintf("%s: unknown recipient_id %q", loc, rec.RecipientID))
		}
	}

	deliverablesRoot := filepath.Join(projectDir, "deliverables")
	if entries, err := os.ReadDir(deliverablesRoot); err == nil {
		for _, entry := range entries {
			if entry.IsDir() && entry.Name() != "_shared" && !personIDs[entry.Name()] {
				errs = append(errs, fmt.Sprintf("%s/deliverables/%s: unknown person dir", prefix, entry.Name()))
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, fmt.Sprintf("%s/deliverables: %v", prefix, err))
	}

	walkErr := filepath.WalkDir(projectDir, func(fullPath string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.ToLower(filepath.Ext(d.Name())) != ".md" {
			return nil
		}
		if err := checkPureMarkdownFile(fullPath); err != nil {
			rel, _ := filepath.Rel(projectDir, fullPath)
			errs = append(errs, fmt.Sprintf("%s/%s: %v", prefix, filepath.ToSlash(rel), err))
		}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, fmt.Sprintf("%s: walk markdown files: %v", prefix, walkErr))
	}

	return errs
}

func validateRuleItem(projectDir, loc string, rule workspace.RuleItem) []string {
	var errs []string
	if strings.TrimSpace(rule.ID) == "" || strings.TrimSpace(rule.Content) == "" {
		errs = append(errs, fmt.Sprintf("%s: id and content are required", loc))
	}
	if !rule.Level.IsValid() {
		errs = append(errs, fmt.Sprintf("%s: invalid level %q", loc, rule.Level))
	}
	for _, ev := range rule.Evidence {
		errs = append(errs, validateEvidenceRef(projectDir, loc, ev)...)
	}
	return errs
}

func validateEvidenceRef(projectDir, loc string, ev workspace.EvidenceRef) []string {
	if err := checkProjectRelFile(projectDir, "sources", ev.SourcePath); err != nil {
		return []string{fmt.Sprintf("%s: %v", loc, err)}
	}

	normQuote := stripSpaces(ev.Quote)
	if utf8.RuneCountInString(normQuote) < 4 {
		return []string{fmt.Sprintf("%s: quote %q has fewer than 4 non-space runes", loc, ev.Quote)}
	}

	srcBytes, err := os.ReadFile(filepath.Join(projectDir, filepath.FromSlash(ev.SourcePath)))
	if err != nil {
		return []string{fmt.Sprintf("%s: read source %q: %v", loc, ev.SourcePath, err)}
	}

	if !strings.Contains(stripSpaces(string(srcBytes)), normQuote) {
		return []string{fmt.Sprintf("%s: quote %q not found in %q", loc, ev.Quote, ev.SourcePath)}
	}
	return nil
}

func checkProjectRelFile(projectDir, requiredSubdir, relPath string) error {
	trimmed := strings.TrimSpace(relPath)
	if trimmed == "" || strings.HasPrefix(trimmed, "/") || strings.Contains(trimmed, "\\") {
		return fmt.Errorf("path %q must stay under %s/", relPath, requiredSubdir)
	}
	cleaned := path.Clean(trimmed)
	prefix := requiredSubdir + "/"
	if !strings.HasPrefix(cleaned, prefix) || cleaned == requiredSubdir {
		return fmt.Errorf("path %q must stay under %s/", relPath, requiredSubdir)
	}

	fullPath := filepath.Join(projectDir, filepath.FromSlash(cleaned))
	info, err := os.Stat(fullPath)
	if err != nil {
		kind := "file"
		switch requiredSubdir {
		case "sources":
			kind = "source"
		case "deliverables":
			kind = "deliverable"
		}
		return fmt.Errorf("missing %s %q: %w", kind, relPath, err)
	}
	if info.IsDir() {
		return fmt.Errorf("path %q is a directory", relPath)
	}
	return nil
}

func checkPureMarkdownFile(fullPath string) error {
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return err
	}
	text := strings.TrimPrefix(string(raw), "\uFEFF")
	if strings.TrimSpace(text) == "" {
		return errors.New("markdown file is empty")
	}
	if strings.HasPrefix(text, "---\n") || strings.HasPrefix(text, "---\r\n") || strings.TrimSpace(text) == "---" {
		return errors.New("markdown file must not start with YAML frontmatter")
	}
	return nil
}

func decodeStrictJSON(fullPath string, dst any) error {
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("unexpected trailing JSON content")
	}
	return nil
}

func stripSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func writeValidSyntheticSeed(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	writeTestFile(t, filepath.Join(root, "company", "product-manual.md"), "# 沧汀水下科技产品手册\n\n汐眼 S2 标准包。\n")

	projRoot := filepath.Join(root, "projects", "CT-99999")
	writeTestFile(t, filepath.Join(projRoot, "AGENT.md"), "# 项目盘面记忆\n\n先确认技术接口清单。\n")
	writeTestFile(t, filepath.Join(projRoot, "sources", "2026-12-22_现场录音.md"),
		"说话人1：下周三之前\n必须确认　接口清单，并且严禁向业主提及未确认报价。\n说话人2：我这边希望先走标准包测试，不加定制工具。\n")
	writeTestFile(t, filepath.Join(projRoot, "deliverables", "person-li", "配合清单.md"), "# 现场复查配合清单\n\n请确认点位基准。\n")
	writeTestFile(t, filepath.Join(projRoot, "deliverables", "_shared", "项目备忘.md"), "# 项目备忘\n\n等待工程排期。\n")

	people := workspace.PeopleFile{
		People: []workspace.Person{
			{
				ID:       "person-li",
				Name:     "李工",
				Org:      "某水利局",
				Role:     workspace.PersonRoleClientTech,
				Title:    "技术负责人",
				Concerns: []string{"接口数据格式"},
				Boundaries: []workspace.RuleItem{
					{
						ID:      "rule-p1",
						Level:   workspace.RuleLevelRedline,
						Content: "严禁向业主提及未确认报价",
						Evidence: []workspace.EvidenceRef{
							{
								SourcePath: "sources/2026-12-22_现场录音.md",
								Quote:      "严禁向业主提及未确认报价",
							},
						},
					},
				},
			},
			{
				ID:         "person-wang",
				Name:       "王经理",
				Org:        "渠道代理",
				Role:       workspace.PersonRoleChannelPartner,
				Concerns:   []string{"标准包快速交付"},
				Boundaries: []workspace.RuleItem{},
			},
		},
	}

	proj := workspace.Project{
		ID:        "CT-99999",
		Name:      "测试水库巡检项目",
		ClientOrg: "某水利局",
		Status:    workspace.ProjectStatusActive,
		Stage:     "技术对齐中",
		Summary:   "客户要求先走标准包测试并确认接口清单。",
		Workstreams: []workspace.Workstream{
			{
				ID:      "ws-1",
				Title:   "标准包演示",
				Status:  workspace.WorkstreamStatusActive,
				Summary: "安排样机测试",
			},
		},
		CardUpdates: []workspace.CardUpdate{
			{
				ID:       "cu-1",
				Field:    "时间节点",
				OldValue: "待定",
				NewValue: "下周三前确认接口清单",
				Reason:   "现场明确了截止时间",
				Status:   workspace.CardUpdateStatusPending,
				Evidence: []workspace.EvidenceRef{
					{
						SourcePath: "sources/2026-12-22_现场录音.md",
						Quote:      "下周三之前\n必须确认\t接口清单",
					},
				},
			},
		},
		Conflicts: []workspace.Conflict{
			{
				ID:    "cf-1",
				Topic: "首期配置范围",
				Sides: []workspace.ConflictSide{
					{
						PersonID: "person-wang",
						Stance:   "先走标准包测试，不加定制工具",
						Evidence: []workspace.EvidenceRef{
							{
								SourcePath: "sources/2026-12-22_现场录音.md",
								Quote:      "先走标准包测试，不加定制工具",
							},
						},
					},
				},
			},
		},
		Guardrails: []workspace.RuleItem{
			{
				ID:      "gr-1",
				Level:   workspace.RuleLevelRedline,
				Content: "不得口头承诺未评估定制功能",
				Evidence: []workspace.EvidenceRef{
					{
						SourcePath: "sources/2026-12-22_现场录音.md",
						Quote:      "不加定制工具",
					},
				},
			},
		},
	}

	board := workspace.BoardFile{
		Items: []workspace.BoardItem{
			{
				ID:              "bi-1",
				Title:           "发送现场配合清单",
				Description:     "向李工发送复查配合清单并确认接口",
				Column:          workspace.BoardColumnTodo,
				TargetPersonID:  "person-li",
				DeliverablePath: "deliverables/person-li/配合清单.md",
				RaisedEvidence: []workspace.EvidenceRef{
					{
						SourcePath: "sources/2026-12-22_现场录音.md",
						Quote:      "下周三之前必须确认接口清单",
					},
				},
			},
			{
				ID:             "bi-2",
				Title:          "确认首期是否包含定制工具",
				Description:    "已确认首期仅走标准包测试",
				Column:         workspace.BoardColumnResolved,
				TargetPersonID: "person-wang",
				ResolvedEvidence: []workspace.EvidenceRef{
					{
						SourcePath: "sources/2026-12-22_现场录音.md",
						Quote:      "先走标准包测试，不加定制工具",
					},
				},
				ResolutionNote: "代理已明确首期不加定制工具",
			},
		},
	}

	audits := workspace.AuditsFile{
		Records: map[string]workspace.FirewallAuditRecord{
			"deliverables/person-li/配合清单.md": {
				CheckedAt:   "2026-12-22T18:00:00+08:00",
				RecipientID: "person-li",
				Passed:      true,
				Checks: []workspace.FirewallRuleCheck{
					{
						RuleID:      "rule-p1",
						RuleSummary: "未提及未确认报价",
						Passed:      true,
					},
				},
			},
		},
	}

	writeTestJSON(t, filepath.Join(projRoot, "people.json"), people)
	writeTestJSON(t, filepath.Join(projRoot, "project.json"), proj)
	writeTestJSON(t, filepath.Join(projRoot, "board.json"), board)
	writeTestJSON(t, filepath.Join(projRoot, ".audits.json"), audits)

	return root
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func writeTestJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	writeTestFile(t, path, string(data)+"\n")
}

func mustReadString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func mustReplaceInFile(t *testing.T, path, oldText, newText string) {
	t.Helper()
	raw := mustReadString(t, path)
	if !strings.Contains(raw, oldText) {
		t.Fatalf("file %s does not contain %q", path, oldText)
	}
	writeTestFile(t, path, strings.Replace(raw, oldText, newText, 1))
}
