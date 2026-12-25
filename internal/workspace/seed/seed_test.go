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
	"testing/fstest"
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

func TestFailureRecoveryAndAtomicPublish(t *testing.T) {
	t.Run("project creation failure leaves manual unpublished and retry succeeds", func(t *testing.T) {
		dataDir := t.TempDir()
		srcFS := fstest.MapFS{
			"company/product-manual.md": {Data: []byte("# 产品手册\n")},
			"projects/CT-TEST/AGENT.md": {Data: []byte("# 盘面\n")},
		}

		blocker := filepath.Join(dataDir, "projects", "CT-TEST")
		if err := os.MkdirAll(filepath.Dir(blocker), 0o750); err != nil {
			t.Fatalf("mkdir projects: %v", err)
		}
		if err := os.WriteFile(blocker, []byte("blocking-file"), 0o644); err != nil {
			t.Fatalf("write blocker: %v", err)
		}

		initialized, err := ensureInitializedFromFS(dataDir, srcFS)
		if err == nil {
			t.Fatal("expected initialization to fail when project directory is blocked by a file")
		}
		if initialized {
			t.Fatal("failed initialization must report initialized=false")
		}

		manualPath := filepath.Join(dataDir, "company", "product-manual.md")
		if _, err := os.Stat(manualPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("product-manual.md must not be published when project materialization fails, err=%v", err)
		}

		if err := os.Remove(blocker); err != nil {
			t.Fatalf("remove blocker: %v", err)
		}

		initialized, err = ensureInitializedFromFS(dataDir, srcFS)
		if err != nil {
			t.Fatalf("retry ensureInitializedFromFS failed: %v", err)
		}
		if !initialized {
			t.Fatal("retry after partial failure should report initialized=true")
		}

		gotAgent, err := os.ReadFile(filepath.Join(dataDir, "projects", "CT-TEST", "AGENT.md"))
		if err != nil {
			t.Fatalf("read recovered AGENT.md: %v", err)
		}
		if string(gotAgent) != "# 盘面\n" {
			t.Fatalf("unexpected AGENT.md content: %q", string(gotAgent))
		}
		gotManual, err := os.ReadFile(manualPath)
		if err != nil {
			t.Fatalf("read recovered product-manual.md: %v", err)
		}
		if string(gotManual) != "# 产品手册\n" {
			t.Fatalf("unexpected product-manual.md content: %q", string(gotManual))
		}
	})

	t.Run("manual write failure leaves no partial marker or temp files and retry succeeds", func(t *testing.T) {
		dataDir := t.TempDir()
		companyDir := filepath.Join(dataDir, "company")
		if err := os.MkdirAll(companyDir, 0o750); err != nil {
			t.Fatalf("mkdir company: %v", err)
		}
		if err := os.Chmod(companyDir, 0o550); err != nil {
			t.Fatalf("chmod company read-only: %v", err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(companyDir, 0o750)
		})

		initialized, err := EnsureInitialized(dataDir)
		if err == nil {
			t.Fatal("expected EnsureInitialized to fail when company/ is read-only")
		}
		if initialized {
			t.Fatal("failed EnsureInitialized must report initialized=false")
		}

		entries, err := os.ReadDir(companyDir)
		if err != nil {
			t.Fatalf("read company dir: %v", err)
		}
		if len(entries) != 0 {
			t.Fatalf("expected no partial manual or temp files in company/, got %d entries", len(entries))
		}

		if err := os.Chmod(companyDir, 0o750); err != nil {
			t.Fatalf("restore company permissions: %v", err)
		}

		initialized, err = EnsureInitialized(dataDir)
		if err != nil {
			t.Fatalf("retry EnsureInitialized failed: %v", err)
		}
		if !initialized {
			t.Fatal("retry EnsureInitialized should report initialized=true")
		}

		wantManual, err := fs.ReadFile(assetsFS, "assets/company/product-manual.md")
		if err != nil {
			t.Fatalf("read embedded manual: %v", err)
		}
		gotManual, err := os.ReadFile(filepath.Join(companyDir, "product-manual.md"))
		if err != nil {
			t.Fatalf("read materialized manual: %v", err)
		}
		if !bytes.Equal(gotManual, wantManual) {
			t.Fatal("recovered product-manual.md does not match embedded asset")
		}
	})
}

func TestSymlinkIsolation(t *testing.T) {
	t.Run("company symlink escaping workspace blocks EnsureInitialized without touching outside", func(t *testing.T) {
		dataDir := t.TempDir()
		outsideDir := t.TempDir()

		if err := os.Symlink(outsideDir, filepath.Join(dataDir, "company")); err != nil {
			t.Fatalf("create company symlink: %v", err)
		}

		initialized, err := EnsureInitialized(dataDir)
		if err == nil {
			t.Fatal("EnsureInitialized should reject company symlink")
		}
		if initialized {
			t.Fatal("rejected EnsureInitialized must report initialized=false")
		}
		if _, err := os.Stat(filepath.Join(outsideDir, "product-manual.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("EnsureInitialized must not write outside workspace, err=%v", err)
		}
	})

	t.Run("marker file symlink to outside file is rejected instead of treated as initialized", func(t *testing.T) {
		dataDir := t.TempDir()
		outsideDir := t.TempDir()
		outsideManual := filepath.Join(outsideDir, "outside.md")
		if err := os.WriteFile(outsideManual, []byte("# outside\n"), 0o644); err != nil {
			t.Fatalf("write outside file: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(dataDir, "company"), 0o750); err != nil {
			t.Fatalf("mkdir company: %v", err)
		}
		if err := os.Symlink(outsideManual, filepath.Join(dataDir, "company", "product-manual.md")); err != nil {
			t.Fatalf("create manual symlink: %v", err)
		}

		if _, err := EnsureInitialized(dataDir); err == nil {
			t.Fatal("EnsureInitialized should reject symlinked seed marker")
		}
	})

	t.Run("projects symlink escaping workspace blocks EnsureInitialized and Reset", func(t *testing.T) {
		dataDir := t.TempDir()
		outsideDir := t.TempDir()
		sentinel := filepath.Join(outsideDir, "keep.txt")
		if err := os.WriteFile(sentinel, []byte("outside-data"), 0o644); err != nil {
			t.Fatalf("write outside sentinel: %v", err)
		}
		if err := os.Symlink(outsideDir, filepath.Join(dataDir, "projects")); err != nil {
			t.Fatalf("create projects symlink: %v", err)
		}

		srcFS := fstest.MapFS{
			"company/product-manual.md": {Data: []byte("# 手册\n")},
			"projects/CT-TEST/AGENT.md": {Data: []byte("# 盘面\n")},
		}

		if _, err := ensureInitializedFromFS(dataDir, srcFS); err == nil {
			t.Fatal("ensureInitializedFromFS should reject projects symlink")
		}
		if err := resetFromFS(dataDir, srcFS); err == nil {
			t.Fatal("resetFromFS should reject projects symlink")
		}

		got, err := os.ReadFile(sentinel)
		if err != nil || string(got) != "outside-data" {
			t.Fatalf("outside directory must remain intact, got=%q err=%v", string(got), err)
		}
		if _, err := os.Stat(filepath.Join(outsideDir, "CT-TEST")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("seed files must not be created inside outside symlink target, err=%v", err)
		}
	})

	t.Run("nested project symlink escaping workspace blocks materialization", func(t *testing.T) {
		dataDir := t.TempDir()
		outsideDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dataDir, "projects"), 0o750); err != nil {
			t.Fatalf("mkdir projects: %v", err)
		}
		if err := os.Symlink(outsideDir, filepath.Join(dataDir, "projects", "CT-TEST")); err != nil {
			t.Fatalf("create nested project symlink: %v", err)
		}

		srcFS := fstest.MapFS{
			"company/product-manual.md": {Data: []byte("# 手册\n")},
			"projects/CT-TEST/AGENT.md": {Data: []byte("# 盘面\n")},
		}

		if _, err := ensureInitializedFromFS(dataDir, srcFS); err == nil {
			t.Fatal("ensureInitializedFromFS should reject nested project symlink")
		}
		if _, err := os.Stat(filepath.Join(outsideDir, "AGENT.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("seed file must not be written through nested symlink, err=%v", err)
		}
		if _, err := os.Stat(filepath.Join(dataDir, "company", "product-manual.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("product-manual.md must not be published after symlink rejection, err=%v", err)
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

	t.Run("valid synthetic project with empty arrays and empty audit records", func(t *testing.T) {
		root := writeValidSyntheticSeed(t)
		projRoot := filepath.Join(root, "projects", "CT-99999")
		writeTestFile(t, filepath.Join(projRoot, "board.json"), `{"items":[]}`+"\n")
		writeTestFile(t, filepath.Join(projRoot, ".audits.json"), `{"records":{}}`+"\n")
		if err := validateSeedRoot(root); err != nil {
			t.Fatalf("expected empty [] and {} collections to pass, got:\n%v", err)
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
			name: "board.json null root",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "projects", "CT-99999", "board.json"), "null\n")
			},
			wantError: "JSON root must be an object",
		},
		{
			name: "board.json null items",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "projects", "CT-99999", "board.json"), `{"items":null}`+"\n")
			},
			wantError: "must not be null",
		},
		{
			name: "board.json missing items key",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "projects", "CT-99999", "board.json"), "{}\n")
			},
			wantError: "items must be a JSON array",
		},
		{
			name: ".audits.json null root",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "projects", "CT-99999", ".audits.json"), "null\n")
			},
			wantError: "JSON root must be an object",
		},
		{
			name: ".audits.json null records",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "projects", "CT-99999", ".audits.json"), `{"records":null}`+"\n")
			},
			wantError: "must not be null",
		},
		{
			name: ".audits.json missing records key",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "projects", "CT-99999", ".audits.json"), "{}\n")
			},
			wantError: "records must be a JSON object",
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
			wantError: "canonical",
		},
		{
			name: "evidence source nested dotdot segment rejected",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "project.json"), "sources/2026-12-22_现场录音.md", "sources/临时/../2026-12-22_现场录音.md")
			},
			wantError: "canonical",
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
			name: "board deliverable_path trailing space rejected",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "board.json"), `"deliverables/person-li/配合清单.md"`, `"deliverables/person-li/配合清单.md "`)
			},
			wantError: "whitespace",
		},
		{
			name: "board deliverable_path non-markdown suffix rejected",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "projects", "CT-99999", "deliverables", "person-li", "草稿.txt"), "text\n")
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "board.json"), "deliverables/person-li/配合清单.md", "deliverables/person-li/草稿.txt")
			},
			wantError: ".md",
		},
		{
			name: "board deliverable_path missing recipient directory rejected",
			mutate: func(t *testing.T, root string) {
				writeTestFile(t, filepath.Join(root, "projects", "CT-99999", "deliverables", "配合清单.md"), "# 配合清单\n")
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", "board.json"), "deliverables/person-li/配合清单.md", "deliverables/配合清单.md")
			},
			wantError: "deliverables/<person_id|_shared>/<filename>.md",
		},
		{
			name: "audit record key missing deliverable",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", ".audits.json"), "deliverables/person-li/配合清单.md", "deliverables/person-li/幽灵草稿.md")
			},
			wantError: "missing deliverable",
		},
		{
			name: "audit record key leading space rejected",
			mutate: func(t *testing.T, root string) {
				mustReplaceInFile(t, filepath.Join(root, "projects", "CT-99999", ".audits.json"), `"deliverables/person-li/配合清单.md"`, `" deliverables/person-li/配合清单.md"`)
			},
			wantError: "whitespace",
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
		} else if diff.SourcesChanged == nil || diff.CardUpdatesAdded == nil || diff.PeopleChanged == nil || diff.BoardTransitions == nil || diff.DeliverablesUpdated == nil {
			errs = append(errs, fmt.Sprintf("%s/.last_diff.json: required slice fields must be JSON arrays", prefix))
		}
	}

	if len(errs) > 0 {
		return errs
	}

	if people.People == nil {
		errs = append(errs, fmt.Sprintf("%s/people.json: people must be a JSON array", prefix))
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
		if p.Concerns == nil {
			errs = append(errs, fmt.Sprintf("%s/people.json[%s]: concerns must be a JSON array", prefix, p.ID))
		}
		if p.Boundaries == nil {
			errs = append(errs, fmt.Sprintf("%s/people.json[%s]: boundaries must be a JSON array", prefix, p.ID))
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
	if proj.Workstreams == nil {
		errs = append(errs, fmt.Sprintf("%s/project.json: workstreams must be a JSON array", prefix))
	}
	if proj.CardUpdates == nil {
		errs = append(errs, fmt.Sprintf("%s/project.json: card_updates must be a JSON array", prefix))
	}
	if proj.Conflicts == nil {
		errs = append(errs, fmt.Sprintf("%s/project.json: conflicts must be a JSON array", prefix))
	}
	if proj.Guardrails == nil {
		errs = append(errs, fmt.Sprintf("%s/project.json: guardrails must be a JSON array", prefix))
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
		if cf.Sides == nil {
			errs = append(errs, fmt.Sprintf("%s: sides must be a JSON array", loc))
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

	if board.Items == nil {
		errs = append(errs, fmt.Sprintf("%s/board.json: items must be a JSON array", prefix))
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
			if err := checkDeliverableRelFile(projectDir, personIDs, item.DeliverablePath); err != nil {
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

	if audits.Records == nil {
		errs = append(errs, fmt.Sprintf("%s/.audits.json: records must be a JSON object", prefix))
	}
	for relPath, rec := range audits.Records {
		loc := fmt.Sprintf("%s/.audits.json[%s]", prefix, relPath)
		if err := checkDeliverableRelFile(projectDir, personIDs, relPath); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", loc, err))
		}
		if rec.RecipientID != "" && rec.RecipientID != "_shared" && !personIDs[rec.RecipientID] {
			errs = append(errs, fmt.Sprintf("%s: unknown recipient_id %q", loc, rec.RecipientID))
		}
		if rec.Checks == nil {
			errs = append(errs, fmt.Sprintf("%s: checks must be a JSON array", loc))
		}
	}

	sourcesRoot := filepath.Join(projectDir, "sources")
	if entries, err := os.ReadDir(sourcesRoot); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
				errs = append(errs, fmt.Sprintf("%s/sources/%s: sources/ may only contain .md files", prefix, entry.Name()))
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, fmt.Sprintf("%s/sources: %v", prefix, err))
	}

	deliverablesRoot := filepath.Join(projectDir, "deliverables")
	if entries, err := os.ReadDir(deliverablesRoot); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				errs = append(errs, fmt.Sprintf("%s/deliverables/%s: deliverable files must live under <person_id>/ or _shared/", prefix, entry.Name()))
				continue
			}
			if entry.Name() != "_shared" && !personIDs[entry.Name()] {
				errs = append(errs, fmt.Sprintf("%s/deliverables/%s: unknown person dir", prefix, entry.Name()))
				continue
			}
			subEntries, subErr := os.ReadDir(filepath.Join(deliverablesRoot, entry.Name()))
			if subErr != nil {
				errs = append(errs, fmt.Sprintf("%s/deliverables/%s: %v", prefix, entry.Name(), subErr))
				continue
			}
			for _, subEntry := range subEntries {
				if subEntry.IsDir() || !strings.HasSuffix(subEntry.Name(), ".md") {
					errs = append(errs, fmt.Sprintf("%s/deliverables/%s/%s: deliverable entries must be .md files", prefix, entry.Name(), subEntry.Name()))
				}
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
	if err := checkSourceRelFile(projectDir, ev.SourcePath); err != nil {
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

func checkCanonicalProjectRelPath(relPath string) error {
	if relPath == "" {
		return errors.New("path must not be empty")
	}
	if strings.TrimSpace(relPath) != relPath {
		return fmt.Errorf("path %q must not have leading or trailing whitespace", relPath)
	}
	if strings.HasPrefix(relPath, "/") || strings.Contains(relPath, "\\") || path.Clean(relPath) != relPath {
		return fmt.Errorf("path %q must be a canonical relative slash path", relPath)
	}
	for _, seg := range strings.Split(relPath, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("path %q must be a canonical relative slash path", relPath)
		}
	}
	return nil
}

func checkSourceRelFile(projectDir, relPath string) error {
	if err := checkCanonicalProjectRelPath(relPath); err != nil {
		return err
	}
	parts := strings.Split(relPath, "/")
	if len(parts) != 2 || parts[0] != "sources" {
		return fmt.Errorf("source path %q must match sources/<filename>.md", relPath)
	}
	if !strings.HasSuffix(parts[1], ".md") || len(parts[1]) <= len(".md") {
		return fmt.Errorf("source path %q must end with .md", relPath)
	}
	return checkExactRegularFile(projectDir, relPath, "source")
}

func checkDeliverableRelFile(projectDir string, personIDs map[string]bool, relPath string) error {
	if err := checkCanonicalProjectRelPath(relPath); err != nil {
		return err
	}
	parts := strings.Split(relPath, "/")
	if len(parts) != 3 || parts[0] != "deliverables" {
		return fmt.Errorf("deliverable path %q must match deliverables/<person_id|_shared>/<filename>.md", relPath)
	}
	if parts[1] != "_shared" && !personIDs[parts[1]] {
		return fmt.Errorf("deliverable path %q references unknown recipient dir %q", relPath, parts[1])
	}
	if !strings.HasSuffix(parts[2], ".md") || len(parts[2]) <= len(".md") {
		return fmt.Errorf("deliverable path %q must end with .md", relPath)
	}
	return checkExactRegularFile(projectDir, relPath, "deliverable")
}

func checkExactRegularFile(projectDir, relPath, kind string) error {
	realProj, err := filepath.EvalSymlinks(projectDir)
	if err != nil {
		return err
	}
	fullPath, err := verifySafeRelPath(realProj, relPath)
	if err != nil {
		return err
	}
	info, err := os.Lstat(fullPath)
	if err != nil {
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

	var generic any
	genericDec := json.NewDecoder(bytes.NewReader(raw))
	if err := genericDec.Decode(&generic); err != nil {
		return err
	}
	if err := genericDec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("unexpected trailing JSON content")
	}
	if _, ok := generic.(map[string]any); !ok {
		return errors.New("JSON root must be an object")
	}
	if err := rejectNullValues("$", generic); err != nil {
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

func rejectNullValues(loc string, v any) error {
	if v == nil {
		return fmt.Errorf("%s must not be null", loc)
	}
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if err := rejectNullValues(loc+"."+k, val); err != nil {
				return err
			}
		}
	case []any:
		for i, val := range x {
			if err := rejectNullValues(fmt.Sprintf("%s[%d]", loc, i), val); err != nil {
				return err
			}
		}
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

func writeTestFile(t *testing.T, targetPath, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", targetPath, err)
	}
	if err := os.WriteFile(targetPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", targetPath, err)
	}
}

func writeTestJSON(t *testing.T, targetPath string, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", targetPath, err)
	}
	writeTestFile(t, targetPath, string(data)+"\n")
}

func mustReadString(t *testing.T, targetPath string) string {
	t.Helper()
	data, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read %s: %v", targetPath, err)
	}
	return string(data)
}

func mustReplaceInFile(t *testing.T, targetPath, oldText, newText string) {
	t.Helper()
	raw := mustReadString(t, targetPath)
	if !strings.Contains(raw, oldText) {
		t.Fatalf("file %s does not contain %q", targetPath, oldText)
	}
	writeTestFile(t, targetPath, strings.Replace(raw, oldText, newText, 1))
}
