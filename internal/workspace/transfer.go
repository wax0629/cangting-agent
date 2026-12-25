package workspace

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// ErrAlreadyTransferred indicates a cross-project board item has already been transferred to its target project.
var ErrAlreadyTransferred = errors.New("workspace: board item already transferred")

// transferMu serializes cross-project board transfers in-process so concurrent calls
// observe atomic idempotency across the source and target board.json files.
var transferMu sync.Mutex

// TransferBoardItem clones a cross-project board item from fromProjectID into toProjectID's todo column
// and marks the source item as transferred.
func (m *Manager) TransferBoardItem(fromProjectID, itemID, toProjectID string) (BoardItem, error) {
	if err := validateProjectID(fromProjectID); err != nil {
		return BoardItem{}, err
	}
	if err := validateProjectID(toProjectID); err != nil {
		return BoardItem{}, err
	}
	if isBlank(itemID) {
		return BoardItem{}, fmt.Errorf("%w: item id is required", ErrInvalidInput)
	}
	if fromProjectID == toProjectID {
		return BoardItem{}, fmt.Errorf("%w: source and target project must differ (%q)", ErrInvalidInput, fromProjectID)
	}

	transferMu.Lock()
	defer transferMu.Unlock()

	fromBoard, err := m.ReadBoard(fromProjectID)
	if err != nil {
		return BoardItem{}, err
	}
	toBoard, err := m.ReadBoard(toProjectID)
	if err != nil {
		return BoardItem{}, err
	}
	toPeople, err := m.ReadPeople(toProjectID)
	if err != nil {
		return BoardItem{}, err
	}
	toSources, err := m.readProjectSources(toProjectID)
	if err != nil {
		return BoardItem{}, err
	}

	srcIdx := -1
	for i := range fromBoard.Items {
		if fromBoard.Items[i].ID == itemID {
			srcIdx = i
			break
		}
	}
	if srcIdx < 0 {
		return BoardItem{}, fmt.Errorf("%w: board item %q in project %q", ErrNotFound, itemID, fromProjectID)
	}

	srcItem := fromBoard.Items[srcIdx]
	if srcItem.CrossProject == nil {
		return BoardItem{}, fmt.Errorf("%w: board item %q is not marked as cross-project", ErrInvalidInput, itemID)
	}
	if srcItem.CrossProject.TargetProjectID != "" && srcItem.CrossProject.TargetProjectID != toProjectID {
		return BoardItem{}, fmt.Errorf("%w: board item %q targets project %q, not %q", ErrInvalidInput, itemID, srcItem.CrossProject.TargetProjectID, toProjectID)
	}
	if srcItem.CrossProject.Transferred {
		return BoardItem{}, fmt.Errorf("%w: board item %q in project %q", ErrAlreadyTransferred, itemID, fromProjectID)
	}
	if isBlank(srcItem.Title) || isBlank(srcItem.Description) {
		return BoardItem{}, fmt.Errorf("%w: board item %q is missing required title or description", ErrInvalidInput, itemID)
	}

	// Clear source-project-only bindings (person, deliverable, evidence, resolution flags)
	// so the cloned todo item never introduces dangling references in toProjectID.
	cloned := BoardItem{
		ID:               nextTransferredItemID(fromProjectID, srcItem.ID, toBoard.Items),
		Title:            srcItem.Title,
		Description:      buildTransferredDescription(fromProjectID, srcItem),
		Column:           BoardColumnTodo,
		TargetPersonID:   "",
		Deadline:         srcItem.Deadline,
		DeliverablePath:  "",
		CrossProject:     nil,
		RaisedEvidence:   []EvidenceRef{},
		ResolvedEvidence: []EvidenceRef{},
		ResolutionNote:   "",
		ResolvedByUser:   false,
	}

	updatedToBoard := BoardFile{
		Items: append(slices.Clone(toBoard.Items), cloned),
	}
	if err := ValidateBoardForProject(toProjectID, updatedToBoard, toPeople, toSources); err != nil {
		return BoardItem{}, fmt.Errorf("%w: target board validation failed: %w", ErrInvalidInput, err)
	}

	updatedCross := *srcItem.CrossProject
	if updatedCross.TargetProjectID == "" {
		updatedCross.TargetProjectID = toProjectID
	}
	updatedCross.Transferred = true

	updatedFromItems := slices.Clone(fromBoard.Items)
	updatedFromItems[srcIdx].CrossProject = &updatedCross
	updatedFromBoard := BoardFile{Items: updatedFromItems}

	if err := m.SaveBoard(toProjectID, updatedToBoard); err != nil {
		return BoardItem{}, err
	}
	if err := m.SaveBoard(fromProjectID, updatedFromBoard); err != nil {
		if rollbackErr := m.SaveBoard(toProjectID, toBoard); rollbackErr != nil {
			return BoardItem{}, errors.Join(err, fmt.Errorf("workspace: rollback target board %q: %w", toProjectID, rollbackErr))
		}
		return BoardItem{}, err
	}

	return cloned, nil
}

func (m *Manager) readProjectSources(projectID string) (map[string]string, error) {
	entries, err := m.ListSources(projectID)
	if err != nil {
		return nil, err
	}
	sources := make(map[string]string, len(entries))
	for _, entry := range entries {
		content, err := m.ReadProjectMarkdown(projectID, entry.RelPath)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return nil, err
		}
		sources[entry.RelPath] = content
	}
	return sources, nil
}

func nextTransferredItemID(fromProjectID, srcItemID string, existing []BoardItem) string {
	used := make(map[string]struct{}, len(existing))
	for _, item := range existing {
		used[item.ID] = struct{}{}
	}
	base := fmt.Sprintf("transferred-%s-%s", fromProjectID, srcItemID)
	if _, exists := used[base]; !exists {
		return base
	}
	for suffix := 2; ; suffix++ {
		candidate := fmt.Sprintf("%s-%d", base, suffix)
		if _, exists := used[candidate]; !exists {
			return candidate
		}
	}
}

func buildTransferredDescription(fromProjectID string, src BoardItem) string {
	desc := strings.TrimSpace(src.Description)
	reason := strings.TrimSpace(src.CrossProject.Reason)
	if reason != "" {
		return fmt.Sprintf("%s\n\n[转自项目 %s（原事项 %s）：%s]", desc, fromProjectID, src.ID, reason)
	}
	return fmt.Sprintf("%s\n\n[转自项目 %s（原事项 %s）]", desc, fromProjectID, src.ID)
}
