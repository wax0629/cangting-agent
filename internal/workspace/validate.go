package workspace

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MinEvidenceQuoteRunes is the minimum non-whitespace rune count required for an evidence quote.
	MinEvidenceQuoteRunes = 4
	// MaxProjectStageRunes is the maximum rune count allowed for Project.Stage.
	MaxProjectStageRunes = 15
	// MaxProjectSummaryRunes is the maximum rune count allowed for Project.Summary.
	MaxProjectSummaryRunes = 160
	// DeliverableSharedBucket is the reserved deliverables subdirectory for non-person-specific files.
	DeliverableSharedBucket = "_shared"
)

var (
	// ErrQuoteTooShort indicates a normalized evidence quote has fewer than MinEvidenceQuoteRunes runes.
	ErrQuoteTooShort = errors.New("evidence quote too short")
	// ErrQuoteNotFound indicates a normalized evidence quote does not match its normalized source text.
	ErrQuoteNotFound = errors.New("evidence quote not found in source")
	// ErrInvalidSourcePath indicates an evidence source_path violates the sources/<name>.md contract.
	ErrInvalidSourcePath = errors.New("invalid evidence source path")
	// ErrSourceNotFound indicates an evidence source_path is absent from the project's sources map.
	ErrSourceNotFound = errors.New("evidence source not found")
	// ErrInvalidDeliverablePath indicates a deliverable path violates deliverables/<person_id|_shared>/<name>.md.
	ErrInvalidDeliverablePath = errors.New("invalid deliverable path")
	// ErrUnknownPerson indicates a referenced person_id does not exist in people.json.
	ErrUnknownPerson = errors.New("unknown person id")
	// ErrInvalidUTF8 indicates source content or an evidence quote contains invalid UTF-8 bytes.
	ErrInvalidUTF8 = errors.New("invalid utf-8 text")
)

// NormalizeQuoteText strips all Unicode whitespace characters from s for cross-line quote matching.
func NormalizeQuoteText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// MatchEvidenceQuote verifies that quote is an exact substring of sourceContent after stripping all Unicode whitespace.
func MatchEvidenceQuote(sourceContent, quote string) error {
	if !utf8.ValidString(sourceContent) {
		return fmt.Errorf("%w: source content", ErrInvalidUTF8)
	}
	if !utf8.ValidString(quote) {
		return fmt.Errorf("%w: quote", ErrInvalidUTF8)
	}
	normQuote := NormalizeQuoteText(quote)
	if n := utf8.RuneCountInString(normQuote); n < MinEvidenceQuoteRunes {
		return fmt.Errorf("%w: got %d runes, minimum %d", ErrQuoteTooShort, n, MinEvidenceQuoteRunes)
	}
	normSource := NormalizeQuoteText(sourceContent)
	if !strings.Contains(normSource, normQuote) {
		return fmt.Errorf("%w: %q", ErrQuoteNotFound, quote)
	}
	return nil
}

// ValidateEvidenceRefs validates that every evidence reference points to an existing sources/<name>.md file
// and matches its content verbatim (ignoring whitespace).
func ValidateEvidenceRefs(refs []EvidenceRef, sources map[string]string) error {
	for i, ref := range refs {
		if err := validateSourceRelPath(ref.SourcePath); err != nil {
			return fmt.Errorf("evidence[%d]: %w", i, err)
		}
		content, ok := sources[ref.SourcePath]
		if !ok {
			return fmt.Errorf("evidence[%d]: %w: %q", i, ErrSourceNotFound, ref.SourcePath)
		}
		if err := MatchEvidenceQuote(content, ref.Quote); err != nil {
			return fmt.Errorf("evidence[%d] (%s): %w", i, ref.SourcePath, err)
		}
	}
	return nil
}

// ValidateDeliverableRelPath checks that relPath matches deliverables/<person_id>/<name>.md
// or deliverables/_shared/<name>.md and returns the recipient person ID (or "" for _shared).
func ValidateDeliverableRelPath(relPath string, people PeopleFile) (string, error) {
	if relPath == "" || strings.IndexByte(relPath, 0) >= 0 || strings.Contains(relPath, "\\") || strings.Contains(relPath, "..") || path.Clean(relPath) != relPath {
		return "", fmt.Errorf("%w: %q", ErrInvalidDeliverablePath, relPath)
	}
	parts := strings.Split(relPath, "/")
	if len(parts) != 3 || parts[0] != "deliverables" {
		return "", fmt.Errorf("%w: must match deliverables/<person_id|_shared>/<name>.md, got %q", ErrInvalidDeliverablePath, relPath)
	}
	bucket, filename := parts[1], parts[2]
	if !isSafePathSegment(bucket) || !isValidMarkdownFilename(filename) {
		return "", fmt.Errorf("%w: %q", ErrInvalidDeliverablePath, relPath)
	}
	if bucket == DeliverableSharedBucket {
		return "", nil
	}
	if !hasPersonID(people, bucket) {
		return "", fmt.Errorf("%w: %w %q", ErrInvalidDeliverablePath, ErrUnknownPerson, bucket)
	}
	return bucket, nil
}

// ValidateProject validates project.json required fields, rune limits, enums, unique IDs, person references, and evidence quotes.
func ValidateProject(p Project, people PeopleFile, sources map[string]string) error {
	if !isSafePathSegment(p.ID) {
		return fmt.Errorf("project.id: invalid or empty project id %q", p.ID)
	}
	if isBlank(p.Name) {
		return errors.New("project.name: required")
	}
	if isBlank(p.ClientOrg) {
		return errors.New("project.client_org: required")
	}
	if !p.Status.IsValid() {
		return fmt.Errorf("project.status: invalid status %q", p.Status)
	}
	if isBlank(p.Stage) {
		return errors.New("project.stage: required")
	}
	if n := utf8.RuneCountInString(p.Stage); n > MaxProjectStageRunes {
		return fmt.Errorf("project.stage: %d runes exceeds maximum %d", n, MaxProjectStageRunes)
	}
	if isBlank(p.Summary) {
		return errors.New("project.summary: required")
	}
	if n := utf8.RuneCountInString(p.Summary); n > MaxProjectSummaryRunes {
		return fmt.Errorf("project.summary: %d runes exceeds maximum %d", n, MaxProjectSummaryRunes)
	}

	peopleSet := buildPersonIDSet(people)

	seenWS := make(map[string]struct{}, len(p.Workstreams))
	for i, ws := range p.Workstreams {
		if isBlank(ws.ID) {
			return fmt.Errorf("project.workstreams[%d].id: required", i)
		}
		if _, dup := seenWS[ws.ID]; dup {
			return fmt.Errorf("project.workstreams[%d].id: duplicate id %q", i, ws.ID)
		}
		seenWS[ws.ID] = struct{}{}
		if isBlank(ws.Title) {
			return fmt.Errorf("project.workstreams[%d] (%s).title: required", i, ws.ID)
		}
		if !ws.Status.IsValid() {
			return fmt.Errorf("project.workstreams[%d] (%s).status: invalid status %q", i, ws.ID, ws.Status)
		}
	}

	seenCU := make(map[string]struct{}, len(p.CardUpdates))
	for i, cu := range p.CardUpdates {
		if isBlank(cu.ID) {
			return fmt.Errorf("project.card_updates[%d].id: required", i)
		}
		if _, dup := seenCU[cu.ID]; dup {
			return fmt.Errorf("project.card_updates[%d].id: duplicate id %q", i, cu.ID)
		}
		seenCU[cu.ID] = struct{}{}
		if isBlank(cu.Field) {
			return fmt.Errorf("project.card_updates[%d] (%s).field: required", i, cu.ID)
		}
		if isBlank(cu.OldValue) && isBlank(cu.NewValue) {
			return fmt.Errorf("project.card_updates[%d] (%s): old_value and new_value cannot both be empty", i, cu.ID)
		}
		if !cu.Status.IsValid() {
			return fmt.Errorf("project.card_updates[%d] (%s).status: invalid status %q", i, cu.ID, cu.Status)
		}
		if err := ValidateEvidenceRefs(cu.Evidence, sources); err != nil {
			return fmt.Errorf("project.card_updates[%d] (%s).evidence: %w", i, cu.ID, err)
		}
	}

	seenConflicts := make(map[string]struct{}, len(p.Conflicts))
	for i, conflict := range p.Conflicts {
		if isBlank(conflict.ID) {
			return fmt.Errorf("project.conflicts[%d].id: required", i)
		}
		if _, dup := seenConflicts[conflict.ID]; dup {
			return fmt.Errorf("project.conflicts[%d].id: duplicate id %q", i, conflict.ID)
		}
		seenConflicts[conflict.ID] = struct{}{}
		if isBlank(conflict.Topic) {
			return fmt.Errorf("project.conflicts[%d] (%s).topic: required", i, conflict.ID)
		}
		for j, side := range conflict.Sides {
			if _, ok := peopleSet[side.PersonID]; !ok {
				return fmt.Errorf("project.conflicts[%d] (%s).sides[%d].person_id: %w %q", i, conflict.ID, j, ErrUnknownPerson, side.PersonID)
			}
			if isBlank(side.Stance) {
				return fmt.Errorf("project.conflicts[%d] (%s).sides[%d].stance: required", i, conflict.ID, j)
			}
			if err := ValidateEvidenceRefs(side.Evidence, sources); err != nil {
				return fmt.Errorf("project.conflicts[%d] (%s).sides[%d].evidence: %w", i, conflict.ID, j, err)
			}
		}
	}

	if err := validateRuleItems("project.guardrails", p.Guardrails, sources); err != nil {
		return err
	}
	return nil
}

// ValidatePeople validates people.json entries, unique IDs, role enums, and communication boundaries.
func ValidatePeople(pf PeopleFile, sources map[string]string) error {
	seenPeople := make(map[string]struct{}, len(pf.People))
	for i, person := range pf.People {
		if !isSafePathSegment(person.ID) || person.ID == DeliverableSharedBucket {
			return fmt.Errorf("people[%d].id: invalid or empty person id %q", i, person.ID)
		}
		if _, dup := seenPeople[person.ID]; dup {
			return fmt.Errorf("people[%d].id: duplicate person id %q", i, person.ID)
		}
		seenPeople[person.ID] = struct{}{}

		if isBlank(person.Name) {
			return fmt.Errorf("people[%d] (%s).name: required", i, person.ID)
		}
		if isBlank(person.Org) {
			return fmt.Errorf("people[%d] (%s).org: required", i, person.ID)
		}
		if !person.Role.IsValid() {
			return fmt.Errorf("people[%d] (%s).role: invalid role %q", i, person.ID, person.Role)
		}
		if err := validateRuleItems(fmt.Sprintf("people[%d] (%s).boundaries", i, person.ID), person.Boundaries, sources); err != nil {
			return err
		}
	}
	return nil
}

// ValidateBoard validates board.json items, column enums, person and deliverable references, cross-project refs, and evidence quotes.
func ValidateBoard(bf BoardFile, people PeopleFile, sources map[string]string) error {
	return ValidateBoardForProject("", bf, people, sources)
}

// ValidateBoardForProject validates board.json items and additionally rejects cross-project references targeting currentProjectID.
func ValidateBoardForProject(currentProjectID string, bf BoardFile, people PeopleFile, sources map[string]string) error {
	seenItems := make(map[string]struct{}, len(bf.Items))
	peopleSet := buildPersonIDSet(people)

	for i, item := range bf.Items {
		if isBlank(item.ID) {
			return fmt.Errorf("board.items[%d].id: required", i)
		}
		if _, dup := seenItems[item.ID]; dup {
			return fmt.Errorf("board.items[%d].id: duplicate id %q", i, item.ID)
		}
		seenItems[item.ID] = struct{}{}

		if isBlank(item.Title) {
			return fmt.Errorf("board.items[%d] (%s).title: required", i, item.ID)
		}
		if isBlank(item.Description) {
			return fmt.Errorf("board.items[%d] (%s).description: required", i, item.ID)
		}
		if !item.Column.IsValid() {
			return fmt.Errorf("board.items[%d] (%s).column: invalid column %q", i, item.ID, item.Column)
		}
		if item.TargetPersonID != "" {
			if _, ok := peopleSet[item.TargetPersonID]; !ok {
				return fmt.Errorf("board.items[%d] (%s).target_person_id: %w %q", i, item.ID, ErrUnknownPerson, item.TargetPersonID)
			}
		}
		if item.DeliverablePath != "" {
			recipientID, err := ValidateDeliverableRelPath(item.DeliverablePath, people)
			if err != nil {
				return fmt.Errorf("board.items[%d] (%s).deliverable_path: %w", i, item.ID, err)
			}
			if item.TargetPersonID != "" && recipientID != "" && recipientID != item.TargetPersonID {
				return fmt.Errorf(
					"board.items[%d] (%s).deliverable_path: %w: deliverable belongs to recipient %q, which does not match target_person_id %q",
					i, item.ID, ErrInvalidDeliverablePath, recipientID, item.TargetPersonID,
				)
			}
		}
		if item.CrossProject != nil {
			if !isSafePathSegment(item.CrossProject.TargetProjectID) {
				return fmt.Errorf("board.items[%d] (%s).cross_project.target_project_id: invalid or empty project id %q", i, item.ID, item.CrossProject.TargetProjectID)
			}
			if currentProjectID != "" && item.CrossProject.TargetProjectID == currentProjectID {
				return fmt.Errorf("board.items[%d] (%s).cross_project.target_project_id: cannot reference current project %q", i, item.ID, currentProjectID)
			}
			if isBlank(item.CrossProject.Reason) {
				return fmt.Errorf("board.items[%d] (%s).cross_project.reason: required", i, item.ID)
			}
		}
		if err := ValidateEvidenceRefs(item.RaisedEvidence, sources); err != nil {
			return fmt.Errorf("board.items[%d] (%s).raised_evidence: %w", i, item.ID, err)
		}
		if err := ValidateEvidenceRefs(item.ResolvedEvidence, sources); err != nil {
			return fmt.Errorf("board.items[%d] (%s).resolved_evidence: %w", i, item.ID, err)
		}
	}
	return nil
}

func validateSourceRelPath(relPath string) error {
	if relPath == "" || strings.IndexByte(relPath, 0) >= 0 || strings.Contains(relPath, "\\") || strings.Contains(relPath, "..") || path.Clean(relPath) != relPath {
		return fmt.Errorf("%w: %q", ErrInvalidSourcePath, relPath)
	}
	parts := strings.Split(relPath, "/")
	if len(parts) != 2 || parts[0] != "sources" || !isValidMarkdownFilename(parts[1]) {
		return fmt.Errorf("%w: must match sources/<name>.md, got %q", ErrInvalidSourcePath, relPath)
	}
	return nil
}

func validateRuleItems(field string, items []RuleItem, sources map[string]string) error {
	seen := make(map[string]struct{}, len(items))
	for i, item := range items {
		if isBlank(item.ID) {
			return fmt.Errorf("%s[%d].id: required", field, i)
		}
		if _, dup := seen[item.ID]; dup {
			return fmt.Errorf("%s[%d].id: duplicate rule id %q", field, i, item.ID)
		}
		seen[item.ID] = struct{}{}

		if !item.Level.IsValid() {
			return fmt.Errorf("%s[%d] (%s).level: invalid rule level %q", field, i, item.ID, item.Level)
		}
		if isBlank(item.Content) {
			return fmt.Errorf("%s[%d] (%s).content: required", field, i, item.ID)
		}
		if err := ValidateEvidenceRefs(item.Evidence, sources); err != nil {
			return fmt.Errorf("%s[%d] (%s).evidence: %w", field, i, item.ID, err)
		}
	}
	return nil
}

func isBlank(s string) bool {
	return strings.TrimSpace(s) == ""
}

func isSafePathSegment(seg string) bool {
	return seg != "" &&
		seg != "." &&
		seg != ".." &&
		strings.IndexByte(seg, 0) < 0 &&
		strings.TrimSpace(seg) == seg &&
		!strings.ContainsAny(seg, "/\\") &&
		!strings.Contains(seg, "..")
}

func isValidMarkdownFilename(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || strings.IndexByte(name, 0) >= 0 || !utf8.ValidString(name) || strings.TrimSpace(name) != name || strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return false
	}
	if !strings.HasSuffix(name, ".md") {
		return false
	}
	stem := strings.TrimSuffix(name, ".md")
	return strings.TrimSpace(stem) != "" && stem != "."
}

func buildPersonIDSet(people PeopleFile) map[string]struct{} {
	set := make(map[string]struct{}, len(people.People))
	for _, person := range people.People {
		if person.ID != "" {
			set[person.ID] = struct{}{}
		}
	}
	return set
}

func hasPersonID(people PeopleFile, id string) bool {
	if id == "" {
		return false
	}
	for _, person := range people.People {
		if person.ID == id {
			return true
		}
	}
	return false
}
