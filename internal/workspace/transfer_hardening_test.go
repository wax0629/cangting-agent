package workspace

import (
	"errors"
	"os"
	"testing"
)

func TestTransferBoardItemPersistentHistoryPreventsReTransferAfterFlagRevert(t *testing.T) {
	mgr := setupTransferWorkspace(t)

	if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); err != nil {
		t.Fatalf("first TransferBoardItem failed: %v", err)
	}

	// Simulate an external write reverting cross_project.transferred back to false.
	fromBoard, err := mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("ReadBoard CT-26114: %v", err)
	}
	fromBoard.Items[0].CrossProject.Transferred = false
	if err := mgr.SaveBoard("CT-26114", fromBoard); err != nil {
		t.Fatalf("SaveBoard CT-26114: %v", err)
	}

	if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); !errors.Is(err, ErrAlreadyTransferred) {
		t.Fatalf("re-transfer after flag revert = %v, want ErrAlreadyTransferred", err)
	}

	toBoard, err := mgr.ReadBoard("CT-26110")
	if err != nil {
		t.Fatalf("ReadBoard CT-26110: %v", err)
	}
	if len(toBoard.Items) != 2 {
		t.Fatalf("expected target board to keep 2 items without duplication, got %d", len(toBoard.Items))
	}

	repairedFrom, err := mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("re-read CT-26114: %v", err)
	}
	if !repairedFrom.Items[0].CrossProject.Transferred {
		t.Fatal("expected source item transferred flag to be repaired back to true")
	}
}

func TestTransferBoardItemRejectsReassignmentToDifferentTarget(t *testing.T) {
	mgr := setupTransferWorkspace(t)
	if _, err := mgr.CreateProject(CreateProjectInput{
		ID:        "CT-26107",
		Name:      "湾屿理工",
		ClientOrg: "湾屿理工",
	}); err != nil {
		t.Fatalf("CreateProject CT-26107: %v", err)
	}

	if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); err != nil {
		t.Fatalf("first TransferBoardItem failed: %v", err)
	}

	// Simulate reassigning target_project_id to CT-26107 with transferred=false and attempting re-transfer.
	fromBoard, err := mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("ReadBoard CT-26114: %v", err)
	}
	fromBoard.Items[0].CrossProject.TargetProjectID = "CT-26107"
	fromBoard.Items[0].CrossProject.Transferred = false
	if err := mgr.SaveBoard("CT-26114", fromBoard); err != nil {
		t.Fatalf("SaveBoard CT-26114: %v", err)
	}

	if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26107"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("reassigning transferred item to CT-26107 = %v, want ErrInvalidInput", err)
	}

	repaired, err := mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("re-read CT-26114: %v", err)
	}
	if !repaired.Items[0].CrossProject.Transferred || repaired.Items[0].CrossProject.TargetProjectID != "CT-26110" {
		t.Fatalf("expected source item repaired to CT-26110 transferred=true, got %+v", repaired.Items[0].CrossProject)
	}
	ct107Board, err := mgr.ReadBoard("CT-26107")
	if err != nil {
		t.Fatalf("ReadBoard CT-26107: %v", err)
	}
	if len(ct107Board.Items) != 0 {
		t.Fatalf("CT-26107 must not receive any cloned item, got %d", len(ct107Board.Items))
	}
}

func TestTransferBoardItemLegacyTargetPreventsDuplicateWithoutHistory(t *testing.T) {
	mgr := setupTransferWorkspace(t)
	if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); err != nil {
		t.Fatalf("first TransferBoardItem: %v", err)
	}
	// Simulate pre-upgrade workspace: remove .transfer_history.json and revert source flag.
	histPath, err := mgr.ResolvePath("projects/CT-26114/.transfer_history.json")
	if err != nil {
		t.Fatalf("ResolvePath history: %v", err)
	}
	if err := os.Remove(histPath); err != nil {
		t.Fatalf("remove history: %v", err)
	}
	fromBoard, err := mgr.ReadBoard("CT-26114")
	if err != nil {
		t.Fatalf("ReadBoard: %v", err)
	}
	fromBoard.Items[0].CrossProject.Transferred = false
	if err := mgr.SaveBoard("CT-26114", fromBoard); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	if _, err := mgr.TransferBoardItem("CT-26114", "item-cross-wt7", "CT-26110"); !errors.Is(err, ErrAlreadyTransferred) {
		t.Fatalf("legacy retry = %v, want ErrAlreadyTransferred", err)
	}
	toBoard, err := mgr.ReadBoard("CT-26110")
	if err != nil {
		t.Fatalf("ReadBoard CT-26110: %v", err)
	}
	if len(toBoard.Items) != 2 {
		t.Fatalf("expected target board to keep 2 items without duplicate, got %d", len(toBoard.Items))
	}
}

func TestValidateBoardRejectsRecipientMismatchAllowsShared(t *testing.T) {
	people := PeopleFile{
		People: []Person{
			{ID: "person-qiu", Name: "邱主任", Org: "砚湖水库", Role: PersonRoleClientDecision},
			{ID: "person-he", Name: "贺旭", Org: "沅砺工程", Role: PersonRoleChannelPartner},
		},
	}

	bad := BoardFile{
		Items: []BoardItem{
			{
				ID:              "bi-1",
				Title:           "发邱主任确认单",
				Description:     "错绑贺旭草稿",
				Column:          BoardColumnTodo,
				TargetPersonID:  "person-qiu",
				DeliverablePath: "deliverables/person-he/回复.md",
			},
		},
	}
	if err := ValidateBoardForProject("CT-26114", bad, people, nil); !errors.Is(err, ErrInvalidDeliverablePath) {
		t.Fatalf("ValidateBoardForProject mismatched recipient = %v, want ErrInvalidDeliverablePath", err)
	}

	shared := BoardFile{
		Items: []BoardItem{
			{
				ID:              "bi-2",
				Title:           "发公共清单",
				Description:     "关联公共目录草稿",
				Column:          BoardColumnTodo,
				TargetPersonID:  "person-qiu",
				DeliverablePath: "deliverables/_shared/清单.md",
			},
		},
	}
	if err := ValidateBoardForProject("CT-26114", shared, people, nil); err != nil {
		t.Fatalf("ValidateBoardForProject shared deliverable = %v, want nil", err)
	}
}
