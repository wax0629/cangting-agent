package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func setupTransferWorkspace(t *testing.T) *Manager {
	t.Helper()

	mgr, err := New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库大坝巡检",
		ClientOrg: "砚湖水利局",
	}); err != nil {
		t.Fatalf("create CT-26114 failed: %v", err)
	}
	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26110",
		Name:      "北洄河桥梁水下检测",
		ClientOrg: "北洄市政工程公司",
	}); err != nil {
		t.Fatalf("create CT-26110 failed: %v", err)
	}

	if err := mgr.WriteProjectMarkdown("CT-26114", "sources/2026-12-22_微信.md", "另外望桐7号墩那个表排版有点乱，顺手帮我们改一版。"); err != nil {
		t.Fatalf("write CT-26114 source failed: %v", err)
	}
	if err := mgr.SavePeople("CT-26114", PeopleFile{
		People: []Person{
			{ID: "person-qiu", Name: "邱工", Org: "砚湖水利局", Role: PersonRoleClientTech},
		},
	}); err != nil {
		t.Fatalf("save CT-26114 people failed: %v", err)
	}
	if err := mgr.SaveBoard("CT-26114", BoardFile{
		Items: []BoardItem{
			{
				ID:              "item-cross-wt7",
				Title:           "修复望桐 7 号墩检测表排版",
				Description:     "对方在砚湖沟通中顺带提到望桐 7 号墩检测表排版错位，需要重排后发给桥梁项目对接人。",
				Column:          BoardColumnBlocked,
				TargetPersonID:  "person-qiu",
				Deadline:        "本周五 18:00 前",
				DeliverablePath: "deliverables/person-qiu/临时回复.md",
				CrossProject: &CrossProjectRef{
					TargetProjectID: "CT-26110",
					Reason:          "望桐 7 号墩属于北洄河桥梁项目（CT-26110），不属于砚湖水库项目",
					Transferred:     false,
				},
				RaisedEvidence: []EvidenceRef{
					{SourcePath: "sources/2026-12-22_微信.md", Quote: "望桐7号墩那个表排版有点乱"},
				},
				ResolutionNote: "等待转入桥梁项目统一处理",
				ResolvedByUser: true,
			},
			{
				ID:          "item-local-only",
				Title:       "核实砚湖二号闸墩水位",
				Description: "跟进砚湖现场水位记录",
				Column:      BoardColumnTodo,
			},
		},
	}); err != nil {
		t.Fatalf("save CT-26114 board failed: %v", err)
	}

	if err := mgr.WriteProjectMarkdown("CT-26110", "sources/2026-12-20_纪要.md", "北洄河桥梁包含望桐7号墩检测任务。"); err != nil {
		t.Fatalf("write CT-26110 source failed: %v", err)
	}
	if err := mgr.SavePeople("CT-26110", PeopleFile{
		People: []Person{
			{ID: "person-lin", Name: "林经理", Org: "北洄市政工程公司", Role: PersonRoleChannelPartner},
		},
	}); err != nil {
		t.Fatalf("save CT-26110 people failed: %v", err)
	}
	if err := mgr.SaveBoard("CT-26110", BoardFile{
		Items: []BoardItem{
			{
				ID:             "item-bridge-1",
				Title:          "对齐桥梁白牌报告模板",
				Description:    "交付前需隐藏我方公司抬头",
				Column:         BoardColumnBlocked,
				TargetPersonID: "person-lin",
				RaisedEvidence: []EvidenceRef{
					{SourcePath: "sources/2026-12-20_纪要.md", Quote: "望桐7号墩检测任务"},
				},
			},
		},
	}); err != nil {
		t.Fatalf("save CT-26110 board failed: %v", err)
	}

	return mgr
}

func copyDirTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatalf("copyDirTree %s -> %s: %v", src, dst, err)
	}
}

func TestTransferBoardItemSuccessAndIdempotency(t *testing.T) {
	mgr := setupTransferWorkspace(t)

	cloned, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110")
	if err != nil {
		t.Fatalf("TransferBoardItem failed: %v", err)
	}

	if cloned.Column != BoardColumnTodo {
		t.Fatalf("cloned.Column = %q, want %q", cloned.Column, BoardColumnTodo)
	}
	if cloned.Title != "修复望桐 7 号墩检测表排版" {
		t.Fatalf("cloned.Title = %q", cloned.Title)
	}
	if cloned.Deadline != "本周五 18:00 前" {
		t.Fatalf("cloned.Deadline = %q", cloned.Deadline)
	}
	if !strings.Contains(cloned.Description, "望桐 7 号墩检测表排版错位") || !strings.Contains(cloned.Description, "CT-26114") {
		t.Fatalf("cloned.Description missing original content or origin note: %q", cloned.Description)
	}
	if cloned.CrossProject != nil {
		t.Fatalf("expected cloned.CrossProject to be nil, got %#v", cloned.CrossProject)
	}
	if cloned.DeliverablePath != "" {
		t.Fatalf("expected cloned.DeliverablePath to be empty, got %q", cloned.DeliverablePath)
	}
	if cloned.TargetPersonID != "" {
		t.Fatalf("expected cloned.TargetPersonID to be empty, got %q", cloned.TargetPersonID)
	}
	if cloned.ResolvedByUser {
		t.Fatal("expected cloned.ResolvedByUser to be false")
	}
	if cloned.ResolutionNote != "" {
		t.Fatalf("expected cloned.ResolutionNote to be empty, got %q", cloned.ResolutionNote)
	}
	if len(cloned.RaisedEvidence) != 0 || len(cloned.ResolvedEvidence) != 0 {
		t.Fatalf("expected source-project evidence to be cleared on clone, got raised=%v resolved=%v", cloned.RaisedEvidence, cloned.ResolvedEvidence)
	}

	journalPath := filepath.Join(mgr.DataDir(), "projects", "CT-26114", transferJournalFile)
	if _, err := os.Stat(journalPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected transfer journal to be cleaned up after commit, stat err = %v", err)
	}

	toBoard, err := mgr.ReadBoard("CT-26110")
	if err != nil {
		t.Fatalf("ReadBoard CT-26110 failed: %v", err)
	}
	if len(toBoard.Items) != 2 {
		t.Fatalf("expected 2 items in target board, got %d", len(toBoard.Items))
	}
	if toBoard.Items[1].ID != cloned.ID {
		t.Fatalf("appended item ID = %q, want %q", toBoard.Items[1].ID, cloned.ID)
	}

	toPeople, err := mgr.ReadPeople("CT-26110")
	if err != nil {
		t.Fatalf("ReadPeople CT-26110 failed: %v", err)
	}
	toSources, err := mgr.readProjectSourcesLocked("CT-26110")
	if err != nil {
		t.Fatalf("readProjectSourcesLocked CT-26110 failed: %v", err)
	}
	if err := ValidateBoardForProject("CT-26110", toBoard, toPeople, toSources); err != nil {
		t.Fatalf("target board failed ValidateBoardForProject after transfer: %v", err)
	}

	fromBoard, err := mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("ReadBoard CT-26114 failed: %v", err)
	}
	if fromBoard.Items[0].CrossProject == nil || !fromBoard.Items[0].CrossProject.Transferred {
		t.Fatalf("expected source item CrossProject.Transferred = true, got %#v", fromBoard.Items[0].CrossProject)
	}
	if fromBoard.Items[0].TargetPersonID != "person-qiu" || fromBoard.Items[0].DeliverablePath != "deliverables/person-qiu/临时回复.md" {
		t.Fatalf("expected source item local metadata to remain intact, got %#v", fromBoard.Items[0])
	}

	if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); !errors.Is(err, ErrAlreadyTransferred) {
		t.Fatalf("second TransferBoardItem expected ErrAlreadyTransferred, got %v", err)
	}

	toBoardAfterDup, err := mgr.ReadBoard("CT-26110")
	if err != nil {
		t.Fatalf("re-read CT-26110 board failed: %v", err)
	}
	if len(toBoardAfterDup.Items) != 2 {
		t.Fatalf("duplicate transfer must not append again, got %d items", len(toBoardAfterDup.Items))
	}
}

func TestTransferBoardItemValidationAndEdgeCases(t *testing.T) {
	t.Run("rejects invalid inputs and mismatched target", func(t *testing.T) {
		mgr := setupTransferWorkspace(t)
		if _, err := mgr.CreateProject(CreateProjectInput{
			ID:        "CT-26107",
			Name:      "湾屿理工高校科研",
			ClientOrg: "湾屿理工大学",
		}); err != nil {
			t.Fatalf("create CT-26107 failed: %v", err)
		}

		cases := []struct {
			name    string
			from    string
			itemID  string
			to      string
			wantErr error
		}{
			{name: "same source and target", from: "CT-26114", itemID: "item-cross-wt7", to: "CT-26114", wantErr: ErrInvalidInput},
			{name: "blank item id", from: "CT-26114", itemID: "  ", to: "CT-26110", wantErr: ErrInvalidInput},
			{name: "invalid source project id", from: "../CT-26114", itemID: "item-cross-wt7", to: "CT-26110", wantErr: ErrPathEscape},
			{name: "invalid target project id", from: "CT-26114", itemID: "item-cross-wt7", to: "../CT-26110", wantErr: ErrPathEscape},
			{name: "missing source project", from: "CT-99999", itemID: "item-cross-wt7", to: "CT-26110", wantErr: ErrNotFound},
			{name: "missing target project", from: "CT-26114", itemID: "item-cross-wt7", to: "CT-99999", wantErr: ErrNotFound},
			{name: "missing item", from: "CT-26114", itemID: "item-missing", to: "CT-26110", wantErr: ErrNotFound},
			{name: "non-cross-project item", from: "CT-26114", itemID: "item-local-only", to: "CT-26110", wantErr: ErrInvalidInput},
			{name: "mismatched target project", from: "CT-26114", itemID: "item-cross-wt7", to: "CT-26107", wantErr: ErrInvalidInput},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := mgr.TransferBoardItem(tc.from, tc.itemID, tc.to); !errors.Is(err, tc.wantErr) {
					t.Fatalf("TransferBoardItem(%q, %q, %q) err = %v, want %v", tc.from, tc.itemID, tc.to, err, tc.wantErr)
				}
			})
		}
	})

	t.Run("requires valid project.json for both source and target", func(t *testing.T) {
		t.Run("missing source project.json", func(t *testing.T) {
			mgr := setupTransferWorkspace(t)
			if err := os.Remove(filepath.Join(mgr.DataDir(), "projects", "CT-26114", projectJSONFile)); err != nil {
				t.Fatal(err)
			}
			if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("expected ErrNotFound, got %v", err)
			}
			toBoard, err := mgr.ReadBoard("CT-26110")
			if err != nil {
				t.Fatal(err)
			}
			if len(toBoard.Items) != 1 {
				t.Fatalf("target board should remain untouched, got %d items", len(toBoard.Items))
			}
		})

		t.Run("missing target project.json", func(t *testing.T) {
			mgr := setupTransferWorkspace(t)
			if err := os.Remove(filepath.Join(mgr.DataDir(), "projects", "CT-26110", projectJSONFile)); err != nil {
				t.Fatal(err)
			}
			if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("expected ErrNotFound, got %v", err)
			}
			fromBoard, err := mgr.ReadBoard("CT-26114")
			if err != nil {
				t.Fatal(err)
			}
			if fromBoard.Items[0].CrossProject.Transferred {
				t.Fatal("source item must not be marked transferred when target project.json is missing")
			}
		})

		t.Run("mismatched target project.json id", func(t *testing.T) {
			mgr := setupTransferWorkspace(t)
			targetProjPath := filepath.Join(mgr.DataDir(), "projects", "CT-26110", projectJSONFile)
			badJSON := `{"id":"CT-WRONG","name":"错配","client_org":"测试","status":"active","stage":"初洽","summary":"测试","workstreams":[],"card_updates":[],"conflicts":[],"guardrails":[]}`
			if err := os.WriteFile(targetProjPath, []byte(badJSON), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput for mismatched project.json id, got %v", err)
			}
		})
	})

	t.Run("idempotency error is not masked by target sources read failure", func(t *testing.T) {
		mgr := setupTransferWorkspace(t)
		if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); err != nil {
			t.Fatalf("first transfer failed: %v", err)
		}

		targetSourcesDir := filepath.Join(mgr.DataDir(), "projects", "CT-26110", sourcesDirName)
		if err := os.Chmod(targetSourcesDir, 0o000); err != nil {
			t.Fatalf("chmod target sources dir: %v", err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(targetSourcesDir, 0o750)
		})

		if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); !errors.Is(err, ErrAlreadyTransferred) {
			t.Fatalf("expected ErrAlreadyTransferred even when target sources dir is unreadable, got %v", err)
		}
	})

	t.Run("allows empty TargetProjectID and deduplicates colliding target item ID", func(t *testing.T) {
		mgr := setupTransferWorkspace(t)

		if err := mgr.SaveBoard("CT-26114", BoardFile{
			Items: []BoardItem{
				{
					ID:          "item-unassigned",
					Title:       "未指定目标的跨项目任务",
					Description: "由销售人工选择目标项目转入",
					Column:      BoardColumnBlocked,
					CrossProject: &CrossProjectRef{
						TargetProjectID: "",
						Reason:          "属于桥梁侧事务",
						Transferred:     false,
					},
				},
			},
		}); err != nil {
			t.Fatalf("save source board failed: %v", err)
		}
		if err := mgr.SaveBoard("CT-26110", BoardFile{
			Items: []BoardItem{
				{
					ID:          "transferred-CT-26114-item-unassigned",
					Title:       "已有冲突 ID 事项",
					Description: "占位",
					Column:      BoardColumnTodo,
				},
			},
		}); err != nil {
			t.Fatalf("save target board failed: %v", err)
		}

		cloned, err := mgr.TransferBoardItem("CT-26114", "item-unassigned", "CT-26110")
		if err != nil {
			t.Fatalf("TransferBoardItem failed: %v", err)
		}
		if cloned.ID != "transferred-CT-26114-item-unassigned-2" {
			t.Fatalf("expected deduplicated ID, got %q", cloned.ID)
		}

		fromBoard, err := mgr.ReadBoard("CT-26114")
		if err != nil {
			t.Fatalf("ReadBoard source failed: %v", err)
		}
		if got := fromBoard.Items[0].CrossProject.TargetProjectID; got != "CT-26110" {
			t.Fatalf("expected source TargetProjectID backfilled to CT-26110, got %q", got)
		}
		if !fromBoard.Items[0].CrossProject.Transferred {
			t.Fatal("expected source Transferred = true")
		}
	})

	t.Run("concurrent transfers allow exactly one success", func(t *testing.T) {
		mgr := setupTransferWorkspace(t)

		const workers = 6
		var wg sync.WaitGroup
		results := make(chan error, workers)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110")
				results <- err
			}()
		}
		wg.Wait()
		close(results)

		var okCount, dupCount int
		for err := range results {
			switch {
			case err == nil:
				okCount++
			case errors.Is(err, ErrAlreadyTransferred):
				dupCount++
			default:
				t.Fatalf("unexpected concurrent transfer error: %v", err)
			}
		}
		if okCount != 1 || dupCount != workers-1 {
			t.Fatalf("got ok=%d, dup=%d; want ok=1, dup=%d", okCount, dupCount, workers-1)
		}

		toBoard, err := mgr.ReadBoard("CT-26110")
		if err != nil {
			t.Fatalf("ReadBoard target failed: %v", err)
		}
		if len(toBoard.Items) != 2 {
			t.Fatalf("expected exactly 2 items after concurrent transfer, got %d", len(toBoard.Items))
		}
	})
}

func TestTransferBoardItemConcurrentSaveAndRollbackPreservesManualEdits(t *testing.T) {
	t.Run("concurrent manual board update is never overwritten by transfer", func(t *testing.T) {
		mgr := setupTransferWorkspace(t)
		otherMgr, err := New(mgr.DataDir())
		if err != nil {
			t.Fatalf("New otherMgr failed: %v", err)
		}

		hookEntered := make(chan struct{})
		releaseHook := make(chan struct{})
		origHook := transferAfterTargetWriteHook
		t.Cleanup(func() { transferAfterTargetWriteHook = origHook })

		transferAfterTargetWriteHook = func() {
			close(hookEntered)
			<-releaseHook
		}

		transferErrCh := make(chan error, 1)
		go func() {
			_, terr := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110")
			transferErrCh <- terr
		}()

		<-hookEntered

		editErrCh := make(chan error, 1)
		go func() {
			board, rerr := otherMgr.ReadBoard("CT-26110")
			if rerr != nil {
				editErrCh <- rerr
				return
			}
			for i := range board.Items {
				if board.Items[i].ID == "item-bridge-1" {
					board.Items[i].Column = BoardColumnResolved
					board.Items[i].ResolvedByUser = true
				}
			}
			editErrCh <- otherMgr.SaveBoard("CT-26110", board)
		}()

		time.Sleep(25 * time.Millisecond)
		close(releaseHook)

		if err := <-transferErrCh; err != nil {
			t.Fatalf("TransferBoardItem failed: %v", err)
		}
		if err := <-editErrCh; err != nil {
			t.Fatalf("concurrent manual SaveBoard failed: %v", err)
		}

		finalBoard, err := mgr.ReadBoard("CT-26110")
		if err != nil {
			t.Fatalf("ReadBoard final failed: %v", err)
		}
		if len(finalBoard.Items) != 2 {
			t.Fatalf("expected 2 items in final target board, got %d", len(finalBoard.Items))
		}
		if finalBoard.Items[0].Column != BoardColumnResolved || !finalBoard.Items[0].ResolvedByUser {
			t.Fatalf("manual edit was lost: %#v", finalBoard.Items[0])
		}
	})

	t.Run("rollback removes only the appended item without overwriting other edits", func(t *testing.T) {
		mgr := setupTransferWorkspace(t)
		board, err := mgr.ReadBoard("CT-26110")
		if err != nil {
			t.Fatal(err)
		}
		board.Items[0].Column = BoardColumnResolved
		board.Items[0].ResolvedByUser = true
		board.Items = append(board.Items, BoardItem{
			ID:          "transferred-CT-26114-item-cross-wt7",
			Title:       "待回滚项",
			Description: "临时追加",
			Column:      BoardColumnTodo,
		})
		if err := mgr.SaveBoard("CT-26110", board); err != nil {
			t.Fatal(err)
		}

		mgr.mu.Lock()
		err = mgr.rollbackTargetItemLocked("CT-26110", "transferred-CT-26114-item-cross-wt7")
		mgr.mu.Unlock()
		if err != nil {
			t.Fatalf("rollbackTargetItemLocked failed: %v", err)
		}

		after, err := mgr.ReadBoard("CT-26110")
		if err != nil {
			t.Fatal(err)
		}
		if len(after.Items) != 1 {
			t.Fatalf("expected 1 item after targeted rollback, got %d", len(after.Items))
		}
		if after.Items[0].Column != BoardColumnResolved || !after.Items[0].ResolvedByUser {
			t.Fatalf("targeted rollback overwrote manual edit: %#v", after.Items[0])
		}
	})
}

func TestTransferBoardItemRecoveryWithoutDuplicates(t *testing.T) {
	t.Run("recovers cleanly when process crashes after target write and before source mark", func(t *testing.T) {
		mgr := setupTransferWorkspace(t)
		crashDir := filepath.Join(t.TempDir(), "crashed-workspace")

		origHook := transferAfterTargetWriteHook
		t.Cleanup(func() { transferAfterTargetWriteHook = origHook })

		transferAfterTargetWriteHook = func() {
			copyDirTree(t, mgr.DataDir(), crashDir)
		}

		firstCloned, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110")
		if err != nil {
			t.Fatalf("initial transfer failed: %v", err)
		}
		transferAfterTargetWriteHook = nil

		recoveredMgr, err := New(crashDir)
		if err != nil {
			t.Fatalf("New crashDir failed: %v", err)
		}

		preRetrySource, err := recoveredMgr.ReadBoard("CT-26114")
		if err != nil {
			t.Fatal(err)
		}
		if preRetrySource.Items[0].CrossProject.Transferred {
			t.Fatal("crashed snapshot should still show source item as not transferred")
		}

		retried, err := recoveredMgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110")
		if err != nil {
			t.Fatalf("retry transfer after crash failed: %v", err)
		}
		if retried.ID != firstCloned.ID {
			t.Fatalf("retried ID = %q, want %q", retried.ID, firstCloned.ID)
		}

		toBoard, err := recoveredMgr.ReadBoard("CT-26110")
		if err != nil {
			t.Fatal(err)
		}
		if len(toBoard.Items) != 2 {
			t.Fatalf("expected 2 items after crash recovery (no duplicate), got %d: %#v", len(toBoard.Items), toBoard.Items)
		}

		fromBoard, err := recoveredMgr.ReadBoard("CT-26114")
		if err != nil {
			t.Fatal(err)
		}
		if !fromBoard.Items[0].CrossProject.Transferred {
			t.Fatal("expected source item to be marked transferred after recovery")
		}

		journalPath := filepath.Join(recoveredMgr.DataDir(), "projects", "CT-26114", transferJournalFile)
		if _, err := os.Stat(journalPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected transfer journal to be cleaned up after recovery, stat err = %v", err)
		}

		if _, err := recoveredMgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); !errors.Is(err, ErrAlreadyTransferred) {
			t.Fatalf("expected ErrAlreadyTransferred after recovery, got %v", err)
		}
	})

	t.Run("recovers cleanly when both source write and target rollback fail", func(t *testing.T) {
		mgr := setupTransferWorkspace(t)
		fromDir := filepath.Join(mgr.DataDir(), "projects", "CT-26114")
		toDir := filepath.Join(mgr.DataDir(), "projects", "CT-26110")

		origHook := transferAfterTargetWriteHook
		t.Cleanup(func() {
			transferAfterTargetWriteHook = origHook
			_ = os.Chmod(fromDir, 0o750)
			_ = os.Chmod(toDir, 0o750)
		})

		transferAfterTargetWriteHook = func() {
			_ = os.Chmod(fromDir, 0o555)
			_ = os.Chmod(toDir, 0o555)
		}

		if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); err == nil {
			t.Fatal("expected error when both source write and target rollback fail")
		}
		transferAfterTargetWriteHook = nil

		if err := os.Chmod(fromDir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(toDir, 0o750); err != nil {
			t.Fatal(err)
		}

		reopenedMgr, err := New(mgr.DataDir())
		if err != nil {
			t.Fatalf("reopen workspace failed: %v", err)
		}

		recovered, err := reopenedMgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110")
		if err != nil {
			t.Fatalf("retry after double failure failed: %v", err)
		}
		if recovered.ID != "transferred-CT-26114-item-cross-wt7" {
			t.Fatalf("recovered ID = %q, want original transferred ID without -2 suffix", recovered.ID)
		}

		toBoard, err := reopenedMgr.ReadBoard("CT-26110")
		if err != nil {
			t.Fatal(err)
		}
		if len(toBoard.Items) != 2 {
			t.Fatalf("expected 2 items after double-failure recovery, got %d", len(toBoard.Items))
		}

		fromBoard, err := reopenedMgr.ReadBoard("CT-26114")
		if err != nil {
			t.Fatal(err)
		}
		if !fromBoard.Items[0].CrossProject.Transferred {
			t.Fatal("expected source item to be marked transferred")
		}

		journalPath := filepath.Join(reopenedMgr.DataDir(), "projects", "CT-26114", transferJournalFile)
		if _, err := os.Stat(journalPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected journal cleaned up after recovery, stat err = %v", err)
		}
	})
}
