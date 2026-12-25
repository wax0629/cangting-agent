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

func TestSnapshotProject(t *testing.T) {
	mgr, err := New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库大坝巡检",
		ClientOrg: "砚湖水利局",
		AgentMD:   "# 砚湖项目记忆\n保持单源限额红线。\n",
	}); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	if err := mgr.WriteProjectMarkdown("CT-26114", "sources/2026-12-22_现场录音.md", "邱工要求先做二号闸墩复查。"); err != nil {
		t.Fatalf("WriteProjectMarkdown source failed: %v", err)
	}
	if err := mgr.WriteProjectMarkdown("CT-26114", "deliverables/_shared/复查方案草稿.md", "# 复查方案\n待确认点位。"); err != nil {
		t.Fatalf("WriteProjectMarkdown deliverable failed: %v", err)
	}

	snap, err := mgr.SnapshotProject("CT-26114")
	if err != nil {
		t.Fatalf("SnapshotProject failed: %v", err)
	}

	if snap.ProjectID != "CT-26114" {
		t.Fatalf("ProjectID = %q, want %q", snap.ProjectID, "CT-26114")
	}
	if snap.AgentMDHash == "" {
		t.Fatal("expected non-empty AgentMDHash")
	}
	if got := snap.SourceHashes["sources/2026-12-22_现场录音.md"]; got == "" {
		t.Fatal("expected source fingerprint to be recorded")
	}
	if got := snap.DeliverableHashes["deliverables/_shared/复查方案草稿.md"]; got == "" {
		t.Fatal("expected deliverable fingerprint to be recorded")
	}

	t.Run("missing AGENT.md yields empty hash without error", func(t *testing.T) {
		if err := mgr.DeleteProjectMarkdown("CT-26114", "AGENT.md"); err != nil {
			t.Fatalf("DeleteProjectMarkdown failed: %v", err)
		}
		noAgentSnap, err := mgr.SnapshotProject("CT-26114")
		if err != nil {
			t.Fatalf("SnapshotProject without AGENT.md failed: %v", err)
		}
		if noAgentSnap.AgentMDHash != "" {
			t.Fatalf("expected empty AgentMDHash when AGENT.md is absent, got %q", noAgentSnap.AgentMDHash)
		}
	})

	t.Run("unknown project returns ErrNotFound", func(t *testing.T) {
		if _, err := mgr.SnapshotProject("CT-99999"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("path escape project ID is rejected", func(t *testing.T) {
		if _, err := mgr.SnapshotProject("../etc"); !errors.Is(err, ErrPathEscape) {
			t.Fatalf("expected ErrPathEscape, got %v", err)
		}
	})
}

func TestComputeDiff(t *testing.T) {
	fixedNow := time.Date(2026, 12, 25, 10, 30, 0, 0, time.FixedZone("CST", 8*3600))
	wantComputedAt := "2026-12-25T02:30:00Z"

	t.Run("identical snapshots return empty non-nil slices and no null in JSON", func(t *testing.T) {
		snap := ProjectSnapshot{
			ProjectID:   "CT-26114",
			AgentMDHash: hashContent("# memory"),
			Project: Project{
				ID: "CT-26114",
				CardUpdates: []CardUpdate{
					{ID: "cu-1", Field: "预算", OldValue: "30万", NewValue: "45万", Status: CardUpdateStatusPending},
				},
			},
			People: PeopleFile{
				People: []Person{
					{
						ID:       "person-qiu",
						Name:     "邱工",
						Concerns: []string{"复查工期"},
						Boundaries: []RuleItem{
							{ID: "rule-1", Level: RuleLevelRedline, Content: "不承诺结构鉴定结论"},
						},
					},
				},
			},
			Board: BoardFile{
				Items: []BoardItem{
					{ID: "item-1", Title: "核实二号闸墩水深", Column: BoardColumnBlocked},
				},
			},
			SourceHashes:      map[string]string{"sources/a.md": hashContent("a")},
			DeliverableHashes: map[string]string{"deliverables/_shared/draft.md": hashContent("d")},
		}

		diff := ComputeDiff(snap, snap, fixedNow)

		if diff.ComputedAt != wantComputedAt {
			t.Fatalf("ComputedAt = %q, want %q", diff.ComputedAt, wantComputedAt)
		}
		if diff.AgentMDChanged {
			t.Fatal("expected AgentMDChanged = false")
		}
		if diff.SourcesChanged == nil || len(diff.SourcesChanged) != 0 {
			t.Fatalf("expected non-nil empty SourcesChanged, got %#v", diff.SourcesChanged)
		}
		if diff.CardUpdatesAdded == nil || len(diff.CardUpdatesAdded) != 0 {
			t.Fatalf("expected non-nil empty CardUpdatesAdded, got %#v", diff.CardUpdatesAdded)
		}
		if diff.PeopleChanged == nil || len(diff.PeopleChanged) != 0 {
			t.Fatalf("expected non-nil empty PeopleChanged, got %#v", diff.PeopleChanged)
		}
		if diff.BoardTransitions == nil || len(diff.BoardTransitions) != 0 {
			t.Fatalf("expected non-nil empty BoardTransitions, got %#v", diff.BoardTransitions)
		}
		if diff.DeliverablesUpdated == nil || len(diff.DeliverablesUpdated) != 0 {
			t.Fatalf("expected non-nil empty DeliverablesUpdated, got %#v", diff.DeliverablesUpdated)
		}

		raw, err := json.Marshal(diff)
		if err != nil {
			t.Fatalf("json.Marshal failed: %v", err)
		}
		if strings.Contains(string(raw), "null") {
			t.Fatalf("expected JSON without null, got %s", raw)
		}
	})

	t.Run("nil versus empty slices in people do not trigger false diffs", func(t *testing.T) {
		before := ProjectSnapshot{
			People: PeopleFile{
				People: []Person{
					{
						ID:       "person-qiu",
						Title:    "技术负责人",
						Concerns: nil,
						Boundaries: []RuleItem{
							{ID: "r1", Level: RuleLevelGuideline, Content: "先给样片", Evidence: nil},
						},
					},
				},
			},
		}
		after := ProjectSnapshot{
			People: PeopleFile{
				People: []Person{
					{
						ID:       "person-qiu",
						Title:    "总工",
						Concerns: []string{},
						Boundaries: []RuleItem{
							{ID: "r1", Level: RuleLevelGuideline, Content: "先给样片", Evidence: []EvidenceRef{}},
						},
					},
				},
			},
		}

		diff := ComputeDiff(before, after, fixedNow)
		if len(diff.PeopleChanged) != 0 {
			t.Fatalf("expected no people changes, got %v", diff.PeopleChanged)
		}
	})

	t.Run("detects source changes, card updates, people changes, board transitions, deliverable updates, and AGENT.md change", func(t *testing.T) {
		before := ProjectSnapshot{
			ProjectID:   "CT-26114",
			AgentMDHash: hashContent("v1"),
			Project: Project{
				ID: "CT-26114",
				CardUpdates: []CardUpdate{
					{ID: "cu-keep", NewValue: "不变", Status: CardUpdateStatusPending},
					{ID: "cu-changed", NewValue: "旧目标值", Status: CardUpdateStatusPending},
				},
			},
			People: PeopleFile{
				People: []Person{
					{ID: "person-unchanged", Concerns: []string{"价格"}, Boundaries: []RuleItem{}},
					{ID: "person-concern", Concerns: []string{"工期"}, Boundaries: []RuleItem{}},
					{
						ID:       "person-boundary",
						Concerns: []string{"合规"},
						Boundaries: []RuleItem{
							{ID: "b1", Level: RuleLevelGuideline, Content: "少发宣传稿"},
						},
					},
				},
			},
			Board: BoardFile{
				Items: []BoardItem{
					{ID: "item-stay", Title: "保留事项", Column: BoardColumnTodo},
					{ID: "item-resolve", Title: "二号闸墩水深疑点", Column: BoardColumnBlocked},
					{ID: "item-promote", Title: "确认验收模板", Column: BoardColumnBlocked},
				},
			},
			SourceHashes: map[string]string{
				"sources/01_keep.md":    hashContent("same"),
				"sources/02_modify.md":  hashContent("old"),
				"sources/03_deleted.md": hashContent("gone"),
			},
			DeliverableHashes: map[string]string{
				"deliverables/_shared/keep.md":    hashContent("same"),
				"deliverables/_shared/updated.md": hashContent("draft-v1"),
				"deliverables/_shared/removed.md": hashContent("old-draft"),
			},
		}

		after := ProjectSnapshot{
			ProjectID:   "CT-26114",
			AgentMDHash: hashContent("v2"),
			Project: Project{
				ID: "CT-26114",
				CardUpdates: []CardUpdate{
					{ID: "cu-keep", NewValue: "不变", Status: CardUpdateStatusConfirmed},
					{ID: "cu-changed", NewValue: "新目标值", Status: CardUpdateStatusPending},
					{ID: "cu-new", NewValue: "增补点位", Status: CardUpdateStatusPending},
				},
			},
			People: PeopleFile{
				People: []Person{
					{ID: "person-unchanged", Concerns: []string{"价格"}, Boundaries: []RuleItem{}},
					{ID: "person-concern", Concerns: []string{"工期", "夜间安全"}, Boundaries: []RuleItem{}},
					{
						ID:       "person-boundary",
						Concerns: []string{"合规"},
						Boundaries: []RuleItem{
							{ID: "b1", Level: RuleLevelRedline, Content: "少发宣传稿"},
						},
					},
					{ID: "person-new", Concerns: []string{"渠道保护"}, Boundaries: []RuleItem{}},
				},
			},
			Board: BoardFile{
				Items: []BoardItem{
					{ID: "item-stay", Title: "保留事项（润色标题）", Column: BoardColumnTodo},
					{ID: "item-resolve", Title: "二号闸墩水深疑点", Column: BoardColumnResolved},
					{ID: "item-promote", Title: "确认验收模板", Column: BoardColumnTodo},
					{ID: "item-new", Title: "发送复查配合清单", Column: BoardColumnTodo},
				},
			},
			SourceHashes: map[string]string{
				"sources/01_keep.md":   hashContent("same"),
				"sources/02_modify.md": hashContent("new"),
				"sources/04_added.md":  hashContent("fresh"),
			},
			DeliverableHashes: map[string]string{
				"deliverables/_shared/keep.md":    hashContent("same"),
				"deliverables/_shared/updated.md": hashContent("draft-v2"),
				"deliverables/person-new/msg.md":  hashContent("hello"),
			},
		}

		diff := ComputeDiff(before, after, fixedNow)

		wantSources := []string{"sources/02_modify.md", "sources/03_deleted.md", "sources/04_added.md"}
		if !reflect.DeepEqual(diff.SourcesChanged, wantSources) {
			t.Fatalf("SourcesChanged = %v, want %v", diff.SourcesChanged, wantSources)
		}

		wantCardUpdates := []string{"cu-changed", "cu-new"}
		if !reflect.DeepEqual(diff.CardUpdatesAdded, wantCardUpdates) {
			t.Fatalf("CardUpdatesAdded = %v, want %v", diff.CardUpdatesAdded, wantCardUpdates)
		}

		wantPeople := []string{"person-boundary", "person-concern", "person-new"}
		if !reflect.DeepEqual(diff.PeopleChanged, wantPeople) {
			t.Fatalf("PeopleChanged = %v, want %v", diff.PeopleChanged, wantPeople)
		}

		wantTransitions := []BoardTransition{
			{ItemID: "item-resolve", Title: "二号闸墩水深疑点", FromColumn: BoardColumnBlocked, ToColumn: BoardColumnResolved},
			{ItemID: "item-promote", Title: "确认验收模板", FromColumn: BoardColumnBlocked, ToColumn: BoardColumnTodo},
			{ItemID: "item-new", Title: "发送复查配合清单", FromColumn: "", ToColumn: BoardColumnTodo},
		}
		if !reflect.DeepEqual(diff.BoardTransitions, wantTransitions) {
			t.Fatalf("BoardTransitions = %#v, want %#v", diff.BoardTransitions, wantTransitions)
		}

		wantDeliverables := []string{"deliverables/_shared/updated.md", "deliverables/person-new/msg.md"}
		if !reflect.DeepEqual(diff.DeliverablesUpdated, wantDeliverables) {
			t.Fatalf("DeliverablesUpdated = %v, want %v", diff.DeliverablesUpdated, wantDeliverables)
		}

		if !diff.AgentMDChanged {
			t.Fatal("expected AgentMDChanged = true")
		}
	})
}

func TestSnapshotAndComputeDiffEndToEnd(t *testing.T) {
	mgr, err := New(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26114",
		Name:      "砚湖水库大坝巡检",
		ClientOrg: "砚湖水利局",
		AgentMD:   "# 初始记忆\n",
	}); err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}
	if err := mgr.SaveBoard("CT-26114", BoardFile{
		Items: []BoardItem{
			{ID: "item-1", Title: "确认水深", Description: "待核实水深范围", Column: BoardColumnBlocked},
		},
	}); err != nil {
		t.Fatalf("SaveBoard failed: %v", err)
	}

	before, err := mgr.SnapshotProject("CT-26114")
	if err != nil {
		t.Fatalf("before SnapshotProject failed: %v", err)
	}

	if err := mgr.WriteProjectMarkdown("CT-26114", "sources/2026-12-23_微信.md", "邱工确认水深不超过18米。"); err != nil {
		t.Fatalf("write source failed: %v", err)
	}
	if err := mgr.WriteProjectMarkdown("CT-26114", "deliverables/_shared/跟进回复.md", "收到，已按18米工况准备设备。"); err != nil {
		t.Fatalf("write deliverable failed: %v", err)
	}
	if err := mgr.SaveBoard("CT-26114", BoardFile{
		Items: []BoardItem{
			{ID: "item-1", Title: "确认水深", Description: "已确认不超过18米", Column: BoardColumnResolved},
			{ID: "item-2", Title: "发送设备配合清单", Description: "周四前发给邱工", Column: BoardColumnTodo},
		},
	}); err != nil {
		t.Fatalf("update board failed: %v", err)
	}

	after, err := mgr.SnapshotProject("CT-26114")
	if err != nil {
		t.Fatalf("after SnapshotProject failed: %v", err)
	}

	now := time.Date(2026, 12, 25, 4, 0, 0, 0, time.UTC)
	diff := ComputeDiff(before, after, now)
	if err := mgr.SaveLastDiff("CT-26114", diff); err != nil {
		t.Fatalf("SaveLastDiff failed: %v", err)
	}
	loaded, err := mgr.ReadLastDiff("CT-26114")
	if err != nil {
		t.Fatalf("ReadLastDiff failed: %v", err)
	}

	if !reflect.DeepEqual(loaded, diff) {
		t.Fatalf("persisted diff mismatch: got %#v, want %#v", loaded, diff)
	}
	if !reflect.DeepEqual(loaded.SourcesChanged, []string{"sources/2026-12-23_微信.md"}) {
		t.Fatalf("SourcesChanged = %v", loaded.SourcesChanged)
	}
	if !reflect.DeepEqual(loaded.DeliverablesUpdated, []string{"deliverables/_shared/跟进回复.md"}) {
		t.Fatalf("DeliverablesUpdated = %v", loaded.DeliverablesUpdated)
	}
	if len(loaded.BoardTransitions) != 2 {
		t.Fatalf("expected 2 board transitions, got %#v", loaded.BoardTransitions)
	}
	if loaded.AgentMDChanged {
		t.Fatal("expected AgentMDChanged = false")
	}
}

func TestComputeDiffZeroTimeDeterministic(t *testing.T) {
	snap := ProjectSnapshot{ProjectID: "CT-26114"}
	first := ComputeDiff(snap, snap, time.Time{})
	second := ComputeDiff(snap, snap, time.Time{})

	if first.ComputedAt != "0001-01-01T00:00:00Z" {
		t.Fatalf("ComputedAt = %q, want %q", first.ComputedAt, "0001-01-01T00:00:00Z")
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("expected identical output for zero time, got %#v vs %#v", first, second)
	}
}

func TestSnapshotProjectConsistencyUnderConcurrentWrites(t *testing.T) {
	t.Run("snapshot never observes rolled-back transfer item", func(t *testing.T) {
		mgr := setupTransferWorkspace(t)
		readerMgr, err := New(mgr.DataDir())
		if err != nil {
			t.Fatalf("New readerMgr failed: %v", err)
		}

		fromDir := filepath.Join(mgr.DataDir(), "projects", "CT-26114")
		hookEntered := make(chan struct{})
		releaseHook := make(chan struct{})
		origHook := transferAfterTargetWriteHook
		t.Cleanup(func() {
			transferAfterTargetWriteHook = origHook
			_ = os.Chmod(fromDir, 0o750)
		})

		transferAfterTargetWriteHook = func() {
			close(hookEntered)
			<-releaseHook
			_ = os.Chmod(fromDir, 0o555)
		}

		transferDone := make(chan error, 1)
		go func() {
			_, terr := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110")
			transferDone <- terr
		}()

		<-hookEntered

		snapDone := make(chan ProjectSnapshot, 1)
		snapErr := make(chan error, 1)
		go func() {
			snap, serr := readerMgr.SnapshotProject("CT-26110")
			if serr != nil {
				snapErr <- serr
				return
			}
			snapDone <- snap
		}()

		// Give the concurrent SnapshotProject goroutine time to block on the workspace read lock.
		time.Sleep(25 * time.Millisecond)
		close(releaseHook)

		if err := <-transferDone; err == nil {
			t.Fatal("expected transfer to fail when source project dir is read-only")
		}
		if err := os.Chmod(fromDir, 0o750); err != nil {
			t.Fatalf("restore source dir perm: %v", err)
		}

		select {
		case err := <-snapErr:
			t.Fatalf("SnapshotProject failed: %v", err)
		case snap := <-snapDone:
			for _, item := range snap.Board.Items {
				if strings.HasPrefix(item.ID, "transferred-CT-26114-") {
					t.Fatalf("snapshot observed rolled-back transfer item %q", item.ID)
				}
			}
		}
	})

	t.Run("snapshot never observes new deliverable paired with stale board", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		writerMgr, err := New(dataDir)
		if err != nil {
			t.Fatalf("New writerMgr failed: %v", err)
		}
		readerMgr, err := New(dataDir)
		if err != nil {
			t.Fatalf("New readerMgr failed: %v", err)
		}
		if _, err := writerMgr.CreateProject(CreateProjectInput{
			ID:        "CT-26114",
			Name:      "砚湖水库大坝巡检",
			ClientOrg: "砚湖水利局",
		}); err != nil {
			t.Fatalf("CreateProject failed: %v", err)
		}

		const rounds = 20
		for round := range rounds {
			itemID := fmt.Sprintf("item-%d", round)
			delivPath := fmt.Sprintf("deliverables/_shared/confirm-%d.md", round)
			if err := writerMgr.SaveBoard("CT-26114", BoardFile{
				Items: []BoardItem{
					{ID: itemID, Title: "核实水深", Description: "待核实", Column: BoardColumnBlocked},
				},
			}); err != nil {
				t.Fatalf("init board round %d: %v", round, err)
			}

			stop := make(chan struct{})
			errCh := make(chan error, 1)
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
						snap, serr := readerMgr.SnapshotProject("CT-26114")
						if serr != nil {
							select {
							case errCh <- serr:
							default:
							}
							return
						}
						_, hasDeliv := snap.DeliverableHashes[delivPath]
						if hasDeliv && len(snap.Board.Items) == 1 && snap.Board.Items[0].ID == itemID && snap.Board.Items[0].Column != BoardColumnResolved {
							select {
							case errCh <- fmt.Errorf("round %d: torn snapshot saw %s with board column %s", round, delivPath, snap.Board.Items[0].Column):
							default:
							}
							return
						}
					}
				}
			}()

			if err := writerMgr.SaveBoard("CT-26114", BoardFile{
				Items: []BoardItem{
					{ID: itemID, Title: "核实水深", Description: "已确认", Column: BoardColumnResolved},
				},
			}); err != nil {
				close(stop)
				wg.Wait()
				t.Fatalf("resolve board round %d: %v", round, err)
			}
			if err := writerMgr.WriteProjectMarkdown("CT-26114", delivPath, "确认草稿内容"); err != nil {
				close(stop)
				wg.Wait()
				t.Fatalf("write deliverable round %d: %v", round, err)
			}

			close(stop)
			wg.Wait()

			select {
			case serr := <-errCh:
				t.Fatal(serr)
			default:
			}
		}
	})
}
