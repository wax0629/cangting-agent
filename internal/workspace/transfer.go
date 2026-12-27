package workspace

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

const (
	transferJournalFile = ".transfer_journal.json"
	transferHistoryFile = ".transfer_history.json"
)

// ErrAlreadyTransferred indicates a cross-project board item has already been transferred to its target project.
var ErrAlreadyTransferred = errors.New("workspace: board item already transferred")

type pendingTransferRecord struct {
	FromProjectID string `json:"from_project_id"`
	SourceItemID  string `json:"source_item_id"`
	ToProjectID   string `json:"to_project_id"`
	TargetItemID  string `json:"target_item_id"`
}

type transferJournal struct {
	Pending []pendingTransferRecord `json:"pending"`
}

type transferHistory struct {
	Completed []pendingTransferRecord `json:"completed"`
}

// transferAfterTargetWriteHook is an internal test seam invoked immediately after the target board is written.
var transferAfterTargetWriteHook func()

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

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, err := m.readProjectLocked(fromProjectID); err != nil {
		return BoardItem{}, err
	}
	if _, err := m.readProjectLocked(toProjectID); err != nil {
		return BoardItem{}, err
	}

	fromBoard, err := m.readBoardLocked(fromProjectID)
	if err != nil {
		return BoardItem{}, err
	}

	srcIdx := findBoardItemIndex(fromBoard.Items, itemID)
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

	history, err := m.readTransferHistoryLocked(fromProjectID)
	if err != nil {
		return BoardItem{}, err
	}
	if prev, ok := findCompletedTransfer(history, itemID); ok {
		repaired := markSourceItemTransferred(fromBoard, srcIdx, prev.ToProjectID)
		if err := m.saveBoardLocked(fromProjectID, repaired); err != nil {
			return BoardItem{}, err
		}
		_ = m.removePendingTransferLocked(fromProjectID, itemID)
		if prev.ToProjectID != toProjectID {
			return BoardItem{}, fmt.Errorf(
				"%w: board item %q in project %q was already transferred to %q and cannot be reassigned to %q",
				ErrInvalidInput, itemID, fromProjectID, prev.ToProjectID, toProjectID,
			)
		}
		return BoardItem{}, fmt.Errorf("%w: board item %q in project %q was already transferred to %q", ErrAlreadyTransferred, itemID, fromProjectID, prev.ToProjectID)
	}

	journal, err := m.readTransferJournalLocked(fromProjectID)
	if err != nil {
		return BoardItem{}, err
	}

	if srcItem.CrossProject.Transferred {
		if pending, ok := findPendingTransfer(journal, itemID); ok {
			if pending.ToProjectID != toProjectID {
				return BoardItem{}, fmt.Errorf(
					"%w: board item %q in project %q was already transferred to %q and cannot be reassigned to %q",
					ErrInvalidInput, itemID, fromProjectID, pending.ToProjectID, toProjectID,
				)
			}
			if err := m.recordCompletedTransferLocked(fromProjectID, history, pending); err != nil {
				return BoardItem{}, err
			}
			_ = m.removePendingTransferLocked(fromProjectID, itemID)
		}
		return BoardItem{}, fmt.Errorf("%w: board item %q in project %q", ErrAlreadyTransferred, itemID, fromProjectID)
	}
	if isBlank(srcItem.Title) || isBlank(srcItem.Description) {
		return BoardItem{}, fmt.Errorf("%w: board item %q is missing required title or description", ErrInvalidInput, itemID)
	}

	var toBoard BoardFile
	var toBoardLoaded bool
	if pending, ok := findPendingTransfer(journal, itemID); ok {
		if pending.ToProjectID == toProjectID {
			toBoard, err = m.readBoardLocked(toProjectID)
			if err != nil {
				return BoardItem{}, err
			}
			toBoardLoaded = true

			if idx := findBoardItemIndex(toBoard.Items, pending.TargetItemID); idx >= 0 {
				updatedFromBoard := markSourceItemTransferred(fromBoard, srcIdx, toProjectID)
				if err := m.saveBoardLocked(fromProjectID, updatedFromBoard); err != nil {
					return BoardItem{}, err
				}
				if err := m.recordCompletedTransferLocked(fromProjectID, history, pending); err != nil {
					return BoardItem{}, err
				}
				_ = m.removePendingTransferLocked(fromProjectID, itemID)
				return toBoard.Items[idx], nil
			}
		} else {
			prevTargetBoard, prevErr := m.readBoardLocked(pending.ToProjectID)
			if prevErr == nil && findBoardItemIndex(prevTargetBoard.Items, pending.TargetItemID) >= 0 {
				return BoardItem{}, fmt.Errorf("%w: board item %q has an unfinished transfer to project %q", ErrInvalidInput, itemID, pending.ToProjectID)
			}
		}
	}

	if !toBoardLoaded {
		toBoard, err = m.readBoardLocked(toProjectID)
		if err != nil {
			return BoardItem{}, err
		}
	}
	if existingTarget := findTransferredTargetItemByMarker(toBoard.Items, fromProjectID, itemID); existingTarget != nil {
		repaired := markSourceItemTransferred(fromBoard, srcIdx, toProjectID)
		if err := m.saveBoardLocked(fromProjectID, repaired); err != nil {
			return BoardItem{}, err
		}
		completedRec := pendingTransferRecord{
			FromProjectID: fromProjectID,
			SourceItemID:  itemID,
			ToProjectID:   toProjectID,
			TargetItemID:  existingTarget.ID,
		}
		if err := m.recordCompletedTransferLocked(fromProjectID, history, completedRec); err != nil {
			return BoardItem{}, err
		}
		_ = m.removePendingTransferLocked(fromProjectID, itemID)
		return BoardItem{}, fmt.Errorf("%w: board item %q in project %q was already transferred to %q", ErrAlreadyTransferred, itemID, fromProjectID, toProjectID)
	}
	toPeople, err := m.readPeopleLocked(toProjectID)
	if err != nil {
		return BoardItem{}, err
	}
	toSources, err := m.readProjectSourcesLocked(toProjectID)
	if err != nil {
		return BoardItem{}, err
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

	// Record the intended target item ID before mutating either board so a crash or failed rollback
	// can recover without creating a duplicate item on retry.
	pendingRec := pendingTransferRecord{
		FromProjectID: fromProjectID,
		SourceItemID:  itemID,
		ToProjectID:   toProjectID,
		TargetItemID:  cloned.ID,
	}
	if err := m.upsertPendingTransferLocked(fromProjectID, journal, pendingRec); err != nil {
		return BoardItem{}, err
	}

	if err := m.saveBoardLocked(toProjectID, updatedToBoard); err != nil {
		_ = m.removePendingTransferLocked(fromProjectID, itemID)
		return BoardItem{}, err
	}

	if transferAfterTargetWriteHook != nil {
		transferAfterTargetWriteHook()
	}

	updatedFromBoard := markSourceItemTransferred(fromBoard, srcIdx, toProjectID)
	if err := m.saveBoardLocked(fromProjectID, updatedFromBoard); err != nil {
		if rollbackErr := m.rollbackTargetItemLocked(toProjectID, cloned.ID); rollbackErr != nil {
			// Keep the pending journal record intact so a subsequent retry completes source marking instead of duplicating.
			return BoardItem{}, errors.Join(err, fmt.Errorf("workspace: rollback target board %q: %w", toProjectID, rollbackErr))
		}
		_ = m.removePendingTransferLocked(fromProjectID, itemID)
		return BoardItem{}, err
	}

	if err := m.recordCompletedTransferLocked(fromProjectID, history, pendingRec); err != nil {
		return BoardItem{}, err
	}
	_ = m.removePendingTransferLocked(fromProjectID, itemID)
	return cloned, nil
}

func (m *Manager) rollbackTargetItemLocked(toProjectID, targetItemID string) error {
	current, err := m.readBoardLocked(toProjectID)
	if err != nil {
		return err
	}
	filtered := make([]BoardItem, 0, len(current.Items))
	removed := false
	for _, item := range current.Items {
		if item.ID == targetItemID {
			removed = true
			continue
		}
		filtered = append(filtered, item)
	}
	if !removed {
		return nil
	}
	return m.saveBoardLocked(toProjectID, BoardFile{Items: filtered})
}

func (m *Manager) readTransferJournalLocked(fromProjectID string) (transferJournal, error) {
	projectDir, err := m.requireProjectDir(fromProjectID)
	if err != nil {
		return transferJournal{}, err
	}
	var journal transferJournal
	if err := readStrictJSONFile(projectDir, transferJournalFile, &journal); err != nil {
		if errors.Is(err, ErrNotFound) {
			return transferJournal{Pending: []pendingTransferRecord{}}, nil
		}
		return transferJournal{}, err
	}
	if journal.Pending == nil {
		journal.Pending = []pendingTransferRecord{}
	}
	return journal, nil
}

func (m *Manager) writeTransferJournalLocked(fromProjectID string, journal transferJournal) error {
	projectDir, err := m.requireProjectDir(fromProjectID)
	if err != nil {
		return err
	}
	target, err := resolveUnder(projectDir, []string{transferJournalFile})
	if err != nil {
		return err
	}
	if len(journal.Pending) == 0 {
		if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("workspace: remove %s: %w", transferJournalFile, err)
		}
		return nil
	}
	return m.writeJSON(projectDir, target, journal)
}

func (m *Manager) upsertPendingTransferLocked(fromProjectID string, journal transferJournal, rec pendingTransferRecord) error {
	updated := make([]pendingTransferRecord, 0, len(journal.Pending)+1)
	replaced := false
	for _, existing := range journal.Pending {
		if existing.SourceItemID == rec.SourceItemID {
			updated = append(updated, rec)
			replaced = true
			continue
		}
		updated = append(updated, existing)
	}
	if !replaced {
		updated = append(updated, rec)
	}
	return m.writeTransferJournalLocked(fromProjectID, transferJournal{Pending: updated})
}

func (m *Manager) removePendingTransferLocked(fromProjectID, sourceItemID string) error {
	journal, err := m.readTransferJournalLocked(fromProjectID)
	if err != nil {
		return err
	}
	if len(journal.Pending) == 0 {
		return nil
	}
	remaining := make([]pendingTransferRecord, 0, len(journal.Pending))
	removed := false
	for _, existing := range journal.Pending {
		if existing.SourceItemID == sourceItemID {
			removed = true
			continue
		}
		remaining = append(remaining, existing)
	}
	if !removed {
		return nil
	}
	return m.writeTransferJournalLocked(fromProjectID, transferJournal{Pending: remaining})
}

func findPendingTransfer(journal transferJournal, sourceItemID string) (pendingTransferRecord, bool) {
	for _, rec := range journal.Pending {
		if rec.SourceItemID == sourceItemID {
			return rec, true
		}
	}
	return pendingTransferRecord{}, false
}

func (m *Manager) readTransferHistoryLocked(fromProjectID string) (transferHistory, error) {
	projectDir, err := m.requireProjectDir(fromProjectID)
	if err != nil {
		return transferHistory{}, err
	}
	var history transferHistory
	if err := readStrictJSONFile(projectDir, transferHistoryFile, &history); err != nil {
		if errors.Is(err, ErrNotFound) {
			return transferHistory{Completed: []pendingTransferRecord{}}, nil
		}
		return transferHistory{}, err
	}
	if history.Completed == nil {
		history.Completed = []pendingTransferRecord{}
	}
	return history, nil
}

func (m *Manager) recordCompletedTransferLocked(fromProjectID string, history transferHistory, rec pendingTransferRecord) error {
	projectDir, err := m.requireProjectDir(fromProjectID)
	if err != nil {
		return err
	}
	target, err := resolveUnder(projectDir, []string{transferHistoryFile})
	if err != nil {
		return err
	}
	updated := make([]pendingTransferRecord, 0, len(history.Completed)+1)
	replaced := false
	for _, existing := range history.Completed {
		if existing.SourceItemID == rec.SourceItemID {
			updated = append(updated, rec)
			replaced = true
			continue
		}
		updated = append(updated, existing)
	}
	if !replaced {
		updated = append(updated, rec)
	}
	return m.writeJSON(projectDir, target, transferHistory{Completed: updated})
}

func findCompletedTransfer(history transferHistory, sourceItemID string) (pendingTransferRecord, bool) {
	for _, rec := range history.Completed {
		if rec.SourceItemID == sourceItemID {
			return rec, true
		}
	}
	return pendingTransferRecord{}, false
}

func findBoardItemIndex(items []BoardItem, itemID string) int {
	for i := range items {
		if items[i].ID == itemID {
			return i
		}
	}
	return -1
}

// CompletedTransferTarget reports the recorded destination project ID if itemID has already been transferred.
func (m *Manager) CompletedTransferTarget(fromProjectID, itemID string) (string, bool, error) {
	if err := validateProjectID(fromProjectID); err != nil {
		return "", false, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	history, err := m.readTransferHistoryLocked(fromProjectID)
	if err != nil {
		return "", false, err
	}
	if prev, ok := findCompletedTransfer(history, itemID); ok {
		return prev.ToProjectID, true, nil
	}
	return "", false, nil
}

// findTransferredTargetItemByMarker matches only items carrying the explicit transfer provenance marker,
// avoiding false positives when a manually created target item happens to share the base transferred ID.
func findTransferredTargetItemByMarker(items []BoardItem, fromProjectID, srcItemID string) *BoardItem {
	exactID := fmt.Sprintf("transferred-%s-%s", fromProjectID, srcItemID)
	marker := fmt.Sprintf("[转自项目 %s（原事项 %s）", fromProjectID, srcItemID)

	for i := range items {
		if items[i].ID == exactID && strings.Contains(items[i].Description, marker) {
			itemCopy := items[i]
			return &itemCopy
		}
	}
	prefix := exactID + "-"
	for i := range items {
		if strings.HasPrefix(items[i].ID, prefix) && strings.Contains(items[i].Description, marker) {
			itemCopy := items[i]
			return &itemCopy
		}
	}
	for i := range items {
		if strings.Contains(items[i].Description, marker) {
			itemCopy := items[i]
			return &itemCopy
		}
	}
	return nil
}

// FindTransferredTargetItem locates the cloned board item created in a destination project from (fromProjectID, srcItemID).
func FindTransferredTargetItem(items []BoardItem, fromProjectID, srcItemID string) *BoardItem {
	if found := findTransferredTargetItemByMarker(items, fromProjectID, srcItemID); found != nil {
		return found
	}
	exactID := fmt.Sprintf("transferred-%s-%s", fromProjectID, srcItemID)
	for i := range items {
		if items[i].ID == exactID {
			itemCopy := items[i]
			return &itemCopy
		}
	}
	return nil
}

func markSourceItemTransferred(fromBoard BoardFile, srcIdx int, toProjectID string) BoardFile {
	updatedCross := *fromBoard.Items[srcIdx].CrossProject
	updatedCross.TargetProjectID = toProjectID
	updatedCross.Transferred = true

	updatedItems := slices.Clone(fromBoard.Items)
	updatedItems[srcIdx].CrossProject = &updatedCross
	return BoardFile{Items: updatedItems}
}

func (m *Manager) readProjectSourcesLocked(projectID string) (map[string]string, error) {
	entries, err := m.listSourcesLocked(projectID)
	if err != nil {
		return nil, err
	}
	sources := make(map[string]string, len(entries))
	for _, entry := range entries {
		content, err := m.readProjectMarkdownLocked(projectID, entry.RelPath)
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
