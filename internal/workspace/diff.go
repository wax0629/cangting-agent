package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"time"
)

// ProjectSnapshot captures a point-in-time state and content fingerprints of a project for diff calculation.
type ProjectSnapshot struct {
	ProjectID         string
	AgentMDHash       string
	Project           Project
	People            PeopleFile
	Board             BoardFile
	SourceHashes      map[string]string
	DeliverableHashes map[string]string
}

// SnapshotProject captures the current structured files and Markdown content fingerprints of a project.
func (m *Manager) SnapshotProject(projectID string) (ProjectSnapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	proj, err := m.readProjectLocked(projectID)
	if err != nil {
		return ProjectSnapshot{}, err
	}

	var agentMDHash string
	agentMD, err := m.readProjectMarkdownLocked(projectID, agentMDFile)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			return ProjectSnapshot{}, err
		}
	} else {
		agentMDHash = hashContent(agentMD)
	}

	people, err := m.readPeopleLocked(projectID)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	board, err := m.readBoardLocked(projectID)
	if err != nil {
		return ProjectSnapshot{}, err
	}

	sourceHashes, err := m.snapshotMarkdownHashesLocked(projectID, m.listSourcesLocked)
	if err != nil {
		return ProjectSnapshot{}, err
	}
	deliverableHashes, err := m.snapshotMarkdownHashesLocked(projectID, m.listDeliverablesLocked)
	if err != nil {
		return ProjectSnapshot{}, err
	}

	return ProjectSnapshot{
		ProjectID:         projectID,
		AgentMDHash:       agentMDHash,
		Project:           proj,
		People:            people,
		Board:             board,
		SourceHashes:      sourceHashes,
		DeliverableHashes: deliverableHashes,
	}, nil
}

// ComputeDiff computes a deterministic ProjectDiff between two project snapshots.
func ComputeDiff(before, after ProjectSnapshot, now time.Time) ProjectDiff {
	diff := ProjectDiff{
		ComputedAt:          now.UTC().Format(time.RFC3339),
		SourcesChanged:      diffSourceHashes(before.SourceHashes, after.SourceHashes),
		CardUpdatesAdded:    diffCardUpdates(before.Project.CardUpdates, after.Project.CardUpdates),
		PeopleChanged:       diffPeople(before.People.People, after.People.People),
		BoardTransitions:    diffBoardTransitions(before.Board.Items, after.Board.Items),
		DeliverablesUpdated: diffDeliverableHashes(before.DeliverableHashes, after.DeliverableHashes),
		AgentMDChanged:      before.AgentMDHash != after.AgentMDHash,
	}
	return normalizeProjectDiff(diff)
}

func (m *Manager) snapshotMarkdownHashesLocked(projectID string, listFn func(string) ([]FileEntry, error)) (map[string]string, error) {
	entries, err := listFn(projectID)
	if err != nil {
		return nil, err
	}
	hashes := make(map[string]string, len(entries))
	for _, entry := range entries {
		content, err := m.readProjectMarkdownLocked(projectID, entry.RelPath)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return nil, err
		}
		hashes[entry.RelPath] = hashContent(content)
	}
	return hashes, nil
}

func hashContent(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func diffSourceHashes(before, after map[string]string) []string {
	changed := make([]string, 0)
	for relPath, afterHash := range after {
		if beforeHash, ok := before[relPath]; !ok || beforeHash != afterHash {
			changed = append(changed, relPath)
		}
	}
	for relPath := range before {
		if _, ok := after[relPath]; !ok {
			changed = append(changed, relPath)
		}
	}
	slices.Sort(changed)
	return slices.Compact(changed)
}

func diffDeliverableHashes(before, after map[string]string) []string {
	updated := make([]string, 0)
	for relPath, afterHash := range after {
		if beforeHash, ok := before[relPath]; !ok || beforeHash != afterHash {
			updated = append(updated, relPath)
		}
	}
	slices.Sort(updated)
	return slices.Compact(updated)
}

func diffCardUpdates(before, after []CardUpdate) []string {
	beforeVals := make(map[string]string, len(before))
	for _, cu := range before {
		beforeVals[cu.ID] = cu.NewValue
	}

	added := make([]string, 0)
	for _, cu := range after {
		if prevVal, ok := beforeVals[cu.ID]; !ok || prevVal != cu.NewValue {
			added = append(added, cu.ID)
		}
	}
	slices.Sort(added)
	return slices.Compact(added)
}

func diffPeople(before, after []Person) []string {
	beforeMap := make(map[string]Person, len(before))
	for _, p := range before {
		beforeMap[p.ID] = p
	}

	changed := make([]string, 0)
	for _, p := range after {
		prev, ok := beforeMap[p.ID]
		if !ok || !slices.Equal(prev.Concerns, p.Concerns) || !ruleItemsEqual(prev.Boundaries, p.Boundaries) {
			changed = append(changed, p.ID)
		}
	}
	slices.Sort(changed)
	return slices.Compact(changed)
}

func ruleItemsEqual(a, b []RuleItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Level != b[i].Level ||
			a[i].Content != b[i].Content ||
			!slices.Equal(a[i].Evidence, b[i].Evidence) {
			return false
		}
	}
	return true
}

func diffBoardTransitions(before, after []BoardItem) []BoardTransition {
	beforeCols := make(map[string]BoardColumn, len(before))
	for _, item := range before {
		beforeCols[item.ID] = item.Column
	}

	transitions := make([]BoardTransition, 0)
	for _, item := range after {
		prevCol, ok := beforeCols[item.ID]
		if !ok {
			transitions = append(transitions, BoardTransition{
				ItemID:     item.ID,
				Title:      item.Title,
				FromColumn: "",
				ToColumn:   item.Column,
			})
			continue
		}
		if prevCol != item.Column {
			transitions = append(transitions, BoardTransition{
				ItemID:     item.ID,
				Title:      item.Title,
				FromColumn: prevCol,
				ToColumn:   item.Column,
			})
		}
	}
	return transitions
}
