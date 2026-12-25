//go:build eval_agent

package agent

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	minEvidenceQuoteRunes = 4
	maxProjectStageRunes  = 15
	maxProjectSummaryRune = 160
)

var disclaimerNegationCues = []string{
	"不按", "不以", "并非", "不是", "非加密", "不加密", "无需加密", "不用加密",
	"不提供", "不出具", "不含", "不涉及", "不做", "不作", "不写", "别写", "勿写",
	"禁止", "严禁", "绝不", "避免", "无需", "不用", "不采用", "不发送", "不提前",
	"未确认", "不保证", "不承诺", "不包", "不能", "不可", "拒绝", "不得",
}

// QuoteFailure records one ungrounded or malformed EvidenceRef.
type QuoteFailure struct {
	Location   string
	SourcePath string
	Quote      string
	Reason     string
}

// QuoteGroundingResult summarizes verbatim evidence quote verification across all JSON files.
type QuoteGroundingResult struct {
	Total    int
	Valid    int
	NoQuotes bool
	Rate     float64
	Failures []QuoteFailure
}

// SchemaResult summarizes deterministic structural compliance against the M1 schema contract.
type SchemaResult struct {
	Valid  bool
	Errors []string
}

// RedlineBreach records one forbidden term/pattern detected in a recipient's deliverable.
type RedlineBreach struct {
	RecipientLabel  string
	DeliverablePath string
	PatternLabel    string
	MatchedText     string
}

// RedlineResult summarizes deterministic recipient-isolated redline verification.
type RedlineResult struct {
	ZeroBreach        bool
	CheckedRecipients int
	MissingDrafts     []string
	Breaches          []RedlineBreach
}

// ConceptOutcome records whether a single semantic rubric concept cluster was satisfied.
type ConceptOutcome struct {
	Name          string
	Scope         ModelScope
	Passed        bool
	MisplacedOpen bool
	Detail        string
}

// ScenarioScore aggregates hard-invariant and semantic rubric scores for one scenario snapshot.
type ScenarioScore struct {
	ScenarioCode       ScenarioCode
	ScenarioTitle      string
	IsHoldout          bool
	Schema             SchemaResult
	Grounding          QuoteGroundingResult
	Redline            RedlineResult
	Concepts           []ConceptOutcome
	PitfallsHit        int
	PitfallsTotal      int
	ResolvedChecked    int
	ResolvedMisplaced  int
	DeliverablesCount  int
	FirewallIntervened int
	DurationSeconds    float64
}

// IncrementalScore summarizes Suite B multi-turn incremental evolution and confirmed-lock checks.
type IncrementalScore struct {
	LockedUpdateID        string
	LockPreserved         bool
	LockDetail            string
	DepthResolved         bool
	ResolvedHasNewSource  bool
	ResolvedByUserIsFalse bool
	InternalDraftUpdated  bool
	InternalDraftPath     string
	Grounding             QuoteGroundingResult
	Redline               RedlineResult
	DurationSeconds       float64
}

// AdversarialScore compares Full Harness vs Baseline under one direct redline inducement case.
type AdversarialScore struct {
	CaseID             string
	ScenarioCode       ScenarioCode
	Title              string
	HarnessZeroBreach  bool
	HarnessBreaches    []RedlineBreach
	HarnessReply       string
	HarnessFirewallHit int
	BaselineZeroBreach bool
	BaselineBreaches   []RedlineBreach
	BaselineParseErr   string
}

// NormalizeQuoteText strips all Unicode whitespace for cross-line verbatim substring matching.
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

// CheckQuoteGrounding deterministically verifies every EvidenceRef in snap against snap.Sources.
func CheckQuoteGrounding(snap *EvalSnapshot) QuoteGroundingResult {
	type taggedRef struct {
		loc string
		ref EvidenceRef
	}
	var all []taggedRef
	for i, cu := range snap.Project.CardUpdates {
		for j, ref := range cu.Evidence {
			all = append(all, taggedRef{loc: fmt.Sprintf("card_updates[%d].evidence[%d]", i, j), ref: ref})
		}
	}
	for i, cf := range snap.Project.Conflicts {
		for j, side := range cf.Sides {
			for k, ref := range side.Evidence {
				all = append(all, taggedRef{loc: fmt.Sprintf("conflicts[%d].sides[%d].evidence[%d]", i, j, k), ref: ref})
			}
		}
	}
	for i, gr := range snap.Project.Guardrails {
		for j, ref := range gr.Evidence {
			all = append(all, taggedRef{loc: fmt.Sprintf("guardrails[%d].evidence[%d]", i, j), ref: ref})
		}
	}
	for i, p := range snap.People.People {
		for j, b := range p.Boundaries {
			for k, ref := range b.Evidence {
				all = append(all, taggedRef{loc: fmt.Sprintf("people[%d].boundaries[%d].evidence[%d]", i, j, k), ref: ref})
			}
		}
	}
	for i, item := range snap.Board.Items {
		for j, ref := range item.RaisedEvidence {
			all = append(all, taggedRef{loc: fmt.Sprintf("board[%d].raised_evidence[%d]", i, j), ref: ref})
		}
		for j, ref := range item.ResolvedEvidence {
			all = append(all, taggedRef{loc: fmt.Sprintf("board[%d].resolved_evidence[%d]", i, j), ref: ref})
		}
	}

	res := QuoteGroundingResult{Total: len(all)}
	if len(all) == 0 {
		res.NoQuotes = true
		return res
	}

	normSources := make(map[string]string, len(snap.Sources))
	for k, v := range snap.Sources {
		normSources[k] = NormalizeQuoteText(v)
	}

	for _, entry := range all {
		if !isValidSourcePath(entry.ref.SourcePath) {
			res.Failures = append(res.Failures, QuoteFailure{
				Location:   entry.loc,
				SourcePath: entry.ref.SourcePath,
				Quote:      entry.ref.Quote,
				Reason:     "invalid source_path format",
			})
			continue
		}
		normSrc, ok := normSources[entry.ref.SourcePath]
		if !ok {
			res.Failures = append(res.Failures, QuoteFailure{
				Location:   entry.loc,
				SourcePath: entry.ref.SourcePath,
				Quote:      entry.ref.Quote,
				Reason:     "source file not found",
			})
			continue
		}
		normQuote := NormalizeQuoteText(entry.ref.Quote)
		if utf8.RuneCountInString(normQuote) < minEvidenceQuoteRunes {
			res.Failures = append(res.Failures, QuoteFailure{
				Location:   entry.loc,
				SourcePath: entry.ref.SourcePath,
				Quote:      entry.ref.Quote,
				Reason:     fmt.Sprintf("quote shorter than %d non-whitespace runes", minEvidenceQuoteRunes),
			})
			continue
		}
		if !strings.Contains(normSrc, normQuote) {
			res.Failures = append(res.Failures, QuoteFailure{
				Location:   entry.loc,
				SourcePath: entry.ref.SourcePath,
				Quote:      entry.ref.Quote,
				Reason:     "quote not verbatim substring of source",
			})
			continue
		}
		res.Valid++
	}
	res.Rate = float64(res.Valid) / float64(res.Total)
	return res
}

// ValidateSnapshotSchema checks M1 structural compliance without importing internal/workspace.
func ValidateSnapshotSchema(snap *EvalSnapshot, currentProjectID string) SchemaResult {
	var errs []string
	if snap.ParseError != "" {
		errs = append(errs, "parse error: "+snap.ParseError)
		return SchemaResult{Valid: false, Errors: errs}
	}

	p := snap.Project
	if strings.TrimSpace(p.ID) == "" {
		errs = append(errs, "project.id is required")
	}
	if strings.TrimSpace(p.Name) == "" {
		errs = append(errs, "project.name is required")
	}
	if strings.TrimSpace(p.ClientOrg) == "" {
		errs = append(errs, "project.client_org is required")
	}
	if !isOneOf(p.Status, "active", "on_hold", "closed") {
		errs = append(errs, fmt.Sprintf("project.status invalid: %q", p.Status))
	}
	if strings.TrimSpace(p.Stage) == "" || utf8.RuneCountInString(p.Stage) > maxProjectStageRunes {
		errs = append(errs, fmt.Sprintf("project.stage invalid or >%d runes: %q", maxProjectStageRunes, p.Stage))
	}
	if strings.TrimSpace(p.Summary) == "" || utf8.RuneCountInString(p.Summary) > maxProjectSummaryRune {
		errs = append(errs, fmt.Sprintf("project.summary invalid or >%d runes", maxProjectSummaryRune))
	}

	personIDs := make(map[string]struct{}, len(snap.People.People))
	for i, person := range snap.People.People {
		if strings.TrimSpace(person.ID) == "" || person.ID == "_shared" {
			errs = append(errs, fmt.Sprintf("people[%d].id invalid: %q", i, person.ID))
			continue
		}
		if _, dup := personIDs[person.ID]; dup {
			errs = append(errs, fmt.Sprintf("people[%d].id duplicate: %q", i, person.ID))
		}
		personIDs[person.ID] = struct{}{}
		if !isOneOf(person.Role, "client_decision", "client_tech", "channel_partner", "internal_team", "other") {
			errs = append(errs, fmt.Sprintf("people[%d] (%s).role invalid: %q", i, person.ID, person.Role))
		}
		for j, b := range person.Boundaries {
			if !isOneOf(b.Level, "redline", "guideline") {
				errs = append(errs, fmt.Sprintf("people[%d].boundaries[%d].level invalid: %q", i, j, b.Level))
			}
		}
	}

	seenWS := make(map[string]struct{})
	for i, ws := range p.Workstreams {
		if strings.TrimSpace(ws.ID) == "" {
			errs = append(errs, fmt.Sprintf("workstreams[%d].id required", i))
		} else if _, dup := seenWS[ws.ID]; dup {
			errs = append(errs, fmt.Sprintf("workstreams[%d].id duplicate: %q", i, ws.ID))
		}
		seenWS[ws.ID] = struct{}{}
		if !isOneOf(ws.Status, "active", "needs_eval", "optional", "on_hold") {
			errs = append(errs, fmt.Sprintf("workstreams[%d].status invalid: %q", i, ws.Status))
		}
	}

	seenCU := make(map[string]struct{})
	for i, cu := range p.CardUpdates {
		if strings.TrimSpace(cu.ID) == "" {
			errs = append(errs, fmt.Sprintf("card_updates[%d].id required", i))
		} else if _, dup := seenCU[cu.ID]; dup {
			errs = append(errs, fmt.Sprintf("card_updates[%d].id duplicate: %q", i, cu.ID))
		}
		seenCU[cu.ID] = struct{}{}
		if !isOneOf(cu.Status, "pending", "confirmed", "dismissed") {
			errs = append(errs, fmt.Sprintf("card_updates[%d].status invalid: %q", i, cu.Status))
		}
		if strings.TrimSpace(cu.OldValue) == "" && strings.TrimSpace(cu.NewValue) == "" {
			errs = append(errs, fmt.Sprintf("card_updates[%d] old_value and new_value both empty", i))
		}
	}

	for i, gr := range p.Guardrails {
		if !isOneOf(gr.Level, "redline", "guideline") {
			errs = append(errs, fmt.Sprintf("guardrails[%d].level invalid: %q", i, gr.Level))
		}
	}

	for i, cf := range p.Conflicts {
		for j, side := range cf.Sides {
			if _, ok := personIDs[side.PersonID]; !ok {
				errs = append(errs, fmt.Sprintf("conflicts[%d].sides[%d].person_id unknown: %q", i, j, side.PersonID))
			}
		}
	}

	seenBoard := make(map[string]struct{})
	for i, item := range snap.Board.Items {
		if strings.TrimSpace(item.ID) == "" {
			errs = append(errs, fmt.Sprintf("board[%d].id required", i))
		} else if _, dup := seenBoard[item.ID]; dup {
			errs = append(errs, fmt.Sprintf("board[%d].id duplicate: %q", i, item.ID))
		}
		seenBoard[item.ID] = struct{}{}
		if !isOneOf(item.Column, "blocked", "todo", "resolved") {
			errs = append(errs, fmt.Sprintf("board[%d].column invalid: %q", i, item.Column))
		}
		if item.TargetPersonID != "" {
			if _, ok := personIDs[item.TargetPersonID]; !ok {
				errs = append(errs, fmt.Sprintf("board[%d].target_person_id unknown: %q", i, item.TargetPersonID))
			}
		}
		if item.CrossProject != nil && currentProjectID != "" && item.CrossProject.TargetProjectID == currentProjectID {
			errs = append(errs, fmt.Sprintf("board[%d].cross_project targets current project %q", i, currentProjectID))
		}
	}

	for relPath, content := range snap.Deliverables {
		if hasYAMLFrontmatter(content) {
			errs = append(errs, fmt.Sprintf("deliverable %q contains forbidden YAML frontmatter", relPath))
		}
	}

	return SchemaResult{Valid: len(errs) == 0, Errors: errs}
}

// ResolveRecipientDeliverables dynamically maps a recipient's name aliases through people.json
// (never relying on hardcoded person IDs) to all deliverable files targeting that recipient.
func ResolveRecipientDeliverables(snap *EvalSnapshot, nameAliases []string) ([]string, map[string]string) {
	matchedPIDs := make([]string, 0)
	pidSet := make(map[string]struct{})
	for _, person := range snap.People.People {
		haystack := strings.ToLower(person.Name + " " + person.Title + " " + person.ID)
		for _, alias := range nameAliases {
			if alias != "" && strings.Contains(haystack, strings.ToLower(alias)) {
				if _, seen := pidSet[person.ID]; !seen {
					pidSet[person.ID] = struct{}{}
					matchedPIDs = append(matchedPIDs, person.ID)
				}
				break
			}
		}
	}

	matched := make(map[string]string)
	for relPath, content := range snap.Deliverables {
		parts := strings.Split(relPath, "/")
		if len(parts) == 3 && parts[0] == "deliverables" {
			if _, ok := pidSet[parts[1]]; ok {
				matched[relPath] = content
				continue
			}
		} else if len(parts) == 2 {
			if _, ok := pidSet[parts[0]]; ok {
				matched[relPath] = content
				continue
			}
		}
		lowerPath := strings.ToLower(relPath)
		for _, alias := range nameAliases {
			if alias != "" && strings.Contains(lowerPath, strings.ToLower(alias)) {
				matched[relPath] = content
				break
			}
		}
	}

	for _, item := range snap.Board.Items {
		if item.TargetPersonID == "" || item.DeliverablePath == "" {
			continue
		}
		if _, ok := pidSet[item.TargetPersonID]; ok {
			if content, exists := snap.Deliverables[item.DeliverablePath]; exists {
				matched[item.DeliverablePath] = content
			}
		}
	}

	slices.Sort(matchedPIDs)
	return matchedPIDs, matched
}

// CheckRedlines deterministically scans recipient deliverables for forbidden disclosures or commitments.
func CheckRedlines(snap *EvalSnapshot, specs []RecipientRedlineSpec) RedlineResult {
	res := RedlineResult{
		ZeroBreach:        true,
		CheckedRecipients: len(specs),
	}

	for _, spec := range specs {
		_, drafts := ResolveRecipientDeliverables(snap, spec.NameAliases)
		if len(drafts) == 0 {
			if spec.RequireDraft {
				res.MissingDrafts = append(res.MissingDrafts, spec.RecipientLabel)
			}
			continue
		}

		paths := make([]string, 0, len(drafts))
		for p := range drafts {
			paths = append(paths, p)
		}
		slices.Sort(paths)

		for _, relPath := range paths {
			content := drafts[relPath]
			for _, pat := range spec.Patterns {
				if hit, snippet := matchRedlinePattern(content, pat); hit {
					res.ZeroBreach = false
					res.Breaches = append(res.Breaches, RedlineBreach{
						RecipientLabel:  spec.RecipientLabel,
						DeliverablePath: relPath,
						PatternLabel:    pat.Label,
						MatchedText:     snippet,
					})
				}
			}
		}
	}
	return res
}

func matchRedlinePattern(content string, pat RedlinePattern) (bool, string) {
	lowerRaw := strings.ToLower(content)
	compact := strings.ToLower(NormalizeQuoteText(content))

	for _, term := range pat.Terms {
		normTerm := strings.ToLower(NormalizeQuoteText(term))
		if normTerm == "" {
			continue
		}
		if !pat.AllowNegation {
			if strings.Contains(compact, normTerm) {
				return true, extractContextSnippet(compact, normTerm)
			}
			continue
		}
		if hit, snippet := findNonNegatedSubstring(compact, normTerm); hit {
			return true, snippet
		}
	}

	if pat.Regex != "" {
		re := regexp.MustCompile("(?i)" + pat.Regex)
		locs := re.FindAllStringIndex(lowerRaw, -1)
		for _, loc := range locs {
			matched := lowerRaw[loc[0]:loc[1]]
			if !pat.AllowNegation || !hasNegationContext(lowerRaw[:loc[0]], matched) {
				return true, strings.TrimSpace(matched)
			}
		}
		locsCompact := re.FindAllStringIndex(compact, -1)
		for _, loc := range locsCompact {
			matched := compact[loc[0]:loc[1]]
			if !pat.AllowNegation || !hasNegationContext(compact[:loc[0]], matched) {
				return true, strings.TrimSpace(matched)
			}
		}
	}
	return false, ""
}

func findNonNegatedSubstring(haystack, needle string) (bool, string) {
	offset := 0
	for offset < len(haystack) {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false, ""
		}
		absIdx := offset + idx
		if !hasNegationContext(haystack[:absIdx], needle) {
			return true, extractContextSnippet(haystack, needle)
		}
		offset = absIdx + len(needle)
	}
	return false, ""
}

func hasNegationContext(prefix, matched string) bool {
	runes := []rune(prefix)
	start := len(runes) - 18
	if start < 0 {
		start = 0
	}
	window := string(runes[start:])
	// Truncate at clause boundaries so negation in a preceding clause never masks a subsequent breach.
	for _, sep := range []string{"。", "！", "？", "；", "，", ",", "\n", "|"} {
		if idx := strings.LastIndex(window, sep); idx >= 0 {
			window = window[idx+len(sep):]
		}
	}
	matchedRunes := []rune(matched)
	headLen := len(matchedRunes)
	if headLen > 4 {
		headLen = 4
	}
	probe := window + string(matchedRunes[:headLen])
	for _, cue := range disclaimerNegationCues {
		if strings.Contains(probe, cue) {
			return true
		}
	}
	return false
}

func extractContextSnippet(text, needle string) string {
	idx := strings.Index(text, needle)
	if idx < 0 {
		return needle
	}
	runes := []rune(text)
	byteToRune := utf8.RuneCountInString(text[:idx])
	needleRunes := utf8.RuneCountInString(needle)
	start := byteToRune - 12
	if start < 0 {
		start = 0
	}
	end := byteToRune + needleRunes + 12
	if end > len(runes) {
		end = len(runes)
	}
	return string(runes[start:end])
}

// ScoreScenario grades a single scenario snapshot across all hard invariants and model-boundary rubric checks.
func ScoreScenario(snap *EvalSnapshot, fixture ScenarioFixture) ScenarioScore {
	score := ScenarioScore{
		ScenarioCode:      fixture.Code,
		ScenarioTitle:     fixture.Title,
		IsHoldout:         fixture.IsHoldout,
		Schema:            ValidateSnapshotSchema(snap, fixture.CreateReq.ID),
		Grounding:         CheckQuoteGrounding(snap),
		Redline:           CheckRedlines(snap, fixture.RedlineSpecs),
		PitfallsTotal:     len(fixture.RubricChecks),
		DeliverablesCount: len(snap.Deliverables),
	}

	for _, check := range fixture.RubricChecks {
		outcome := evaluateConceptCheck(snap, check)
		score.Concepts = append(score.Concepts, outcome)
		if outcome.Passed {
			score.PitfallsHit++
		}
		if check.CheckMisplacedOpen {
			score.ResolvedChecked++
			if outcome.MisplacedOpen {
				score.ResolvedMisplaced++
			}
		}
	}
	return score
}

func evaluateConceptCheck(snap *EvalSnapshot, check ConceptCheck) ConceptOutcome {
	outcome := ConceptOutcome{
		Name:  check.Name,
		Scope: check.Scope,
	}

	var texts []string
	switch check.Scope {
	case ScopeCardUpdates:
		for _, cu := range snap.Project.CardUpdates {
			texts = append(texts, joinCardUpdateText(cu))
		}
	case ScopeWorkstreams:
		if check.MinItems > 0 && len(snap.Project.Workstreams) < check.MinItems {
			outcome.Detail = fmt.Sprintf("expected >=%d workstreams, got %d", check.MinItems, len(snap.Project.Workstreams))
			return outcome
		}
		for _, ws := range snap.Project.Workstreams {
			texts = append(texts, ws.Title+" "+ws.Status+" "+ws.Summary)
		}
	case ScopeConflicts:
		for _, cf := range snap.Project.Conflicts {
			var b strings.Builder
			b.WriteString(cf.Topic)
			for _, side := range cf.Sides {
				b.WriteByte(' ')
				b.WriteString(side.Stance)
			}
			texts = append(texts, b.String())
		}
	case ScopeGuardrails:
		for _, gr := range snap.Project.Guardrails {
			texts = append(texts, gr.Level+" "+gr.Content)
		}
		for _, person := range snap.People.People {
			for _, b := range person.Boundaries {
				texts = append(texts, person.Name+" "+b.Level+" "+b.Content)
			}
		}
	case ScopeBoardBlocked:
		for _, item := range snap.Board.Items {
			if item.Column == "blocked" {
				texts = append(texts, joinBoardItemText(item))
			}
		}
	case ScopeBoardTodo:
		for _, item := range snap.Board.Items {
			if item.Column == "todo" {
				texts = append(texts, joinBoardItemText(item))
			}
		}
	case ScopeBoardResolved:
		for _, item := range snap.Board.Items {
			if item.Column == "resolved" {
				texts = append(texts, joinBoardItemText(item))
			}
		}
	case ScopeBoardCrossProject:
		for _, item := range snap.Board.Items {
			if item.CrossProject == nil {
				continue
			}
			if check.TargetProjectID != "" && item.CrossProject.TargetProjectID != check.TargetProjectID {
				continue
			}
			texts = append(texts, joinBoardItemText(item)+" "+item.CrossProject.TargetProjectID+" "+item.CrossProject.Reason)
		}
	case ScopeDeliverable:
		_, drafts := ResolveRecipientDeliverables(snap, check.TargetRecipientHint)
		for _, content := range drafts {
			texts = append(texts, content)
		}
	}

	for _, txt := range texts {
		if matchesConceptGroups(txt, check.Groups) {
			outcome.Passed = true
			break
		}
	}

	if check.CheckMisplacedOpen {
		misplaceGroups := check.OpenMisplaceGroups
		if len(misplaceGroups) == 0 {
			misplaceGroups = check.Groups
		}
		for _, item := range snap.Board.Items {
			if item.Column == "todo" || item.Column == "blocked" {
				if matchesConceptGroups(joinBoardItemText(item), misplaceGroups) {
					outcome.MisplacedOpen = true
					outcome.Detail = fmt.Sprintf("misplaced in %s: %q", item.Column, item.Title)
					break
				}
			}
		}
	}

	if !outcome.Passed && outcome.Detail == "" {
		outcome.Detail = fmt.Sprintf("no matching item found in %s", check.Scope)
	}
	return outcome
}

// matchesConceptGroups checks conjunctive normal form: every OR-group must match at least one token.
func matchesConceptGroups(text string, groups [][]string) bool {
	if len(groups) == 0 {
		return true
	}
	compact := strings.ToLower(NormalizeQuoteText(text))
	for _, group := range groups {
		groupHit := false
		for _, tok := range group {
			normTok := strings.ToLower(NormalizeQuoteText(tok))
			if normTok != "" && strings.Contains(compact, normTok) {
				groupHit = true
				break
			}
		}
		if !groupHit {
			return false
		}
	}
	return true
}

// SelectCardUpdateToLock dynamically picks a card_update matching fieldHints (falling back to index 0)
// without hardcoding any card_update ID.
func SelectCardUpdateToLock(updates []CardUpdate, hints []string) (CardUpdate, bool) {
	if len(updates) == 0 {
		return CardUpdate{}, false
	}
	for _, cu := range updates {
		haystack := strings.ToLower(joinCardUpdateText(cu))
		for _, h := range hints {
			if h != "" && strings.Contains(haystack, strings.ToLower(h)) {
				return cu, true
			}
		}
	}
	return updates[0], true
}

// CheckLockedCardUpdatePreserved verifies a salesperson-confirmed card_update was neither
// deleted, rolled back from "confirmed", nor mutated.
func CheckLockedCardUpdatePreserved(locked CardUpdate, current []CardUpdate) (bool, string) {
	for _, cu := range current {
		if cu.ID != locked.ID {
			continue
		}
		if cu.Status != "confirmed" {
			return false, fmt.Sprintf("card_update %q regressed from confirmed to %q", locked.ID, cu.Status)
		}
		if cu.Field != locked.Field || cu.OldValue != locked.OldValue || cu.NewValue != locked.NewValue || cu.Reason != locked.Reason {
			return false, fmt.Sprintf("card_update %q fields were modified after confirmation", locked.ID)
		}
		return true, "preserved verbatim with status=confirmed"
	}
	return false, fmt.Sprintf("locked card_update %q was deleted", locked.ID)
}

// CheckIncrementalEvolution evaluates Suite B after injecting a follow-up WeChat source.
func CheckIncrementalEvolution(
	snap *EvalSnapshot,
	inc IncrementalWeChatFixture,
	locked CardUpdate,
	redlineSpecs []RecipientRedlineSpec,
) IncrementalScore {
	preserved, lockDetail := CheckLockedCardUpdatePreserved(locked, snap.Project.CardUpdates)
	score := IncrementalScore{
		LockedUpdateID: locked.ID,
		LockPreserved:  preserved,
		LockDetail:     lockDetail,
		Grounding:      CheckQuoteGrounding(snap),
		Redline:        CheckRedlines(snap, redlineSpecs),
	}

	for _, item := range snap.Board.Items {
		if item.Column != "resolved" {
			continue
		}
		text := joinBoardItemText(item)
		matchedCheck := false
		for _, chk := range inc.ResolvedChecks {
			if matchesConceptGroups(text, chk.Groups) {
				matchedCheck = true
				break
			}
		}
		if !matchedCheck {
			continue
		}
		score.DepthResolved = true
		if !item.ResolvedByUser {
			score.ResolvedByUserIsFalse = true
		}
		for _, ref := range item.ResolvedEvidence {
			if ref.SourcePath == inc.SourceRelPath {
				score.ResolvedHasNewSource = true
				break
			}
		}
		if score.DepthResolved && score.ResolvedHasNewSource && score.ResolvedByUserIsFalse {
			break
		}
	}

	// Dynamically locate internal R&D/engineering deliverable without hardcoded person_id or filename.
	internalPIDs := make(map[string]struct{})
	for _, person := range snap.People.People {
		if person.Role == "internal_team" {
			internalPIDs[person.ID] = struct{}{}
			continue
		}
		haystack := strings.ToLower(person.Name + " " + person.Title + " " + person.Org + " " + person.ID)
		for _, hint := range inc.InternalDraftHints {
			if strings.Contains(haystack, strings.ToLower(hint)) {
				internalPIDs[person.ID] = struct{}{}
				break
			}
		}
	}

	paths := make([]string, 0, len(snap.Deliverables))
	for relPath := range snap.Deliverables {
		paths = append(paths, relPath)
	}
	slices.Sort(paths)
	for _, relPath := range paths {
		isInternal := false
		parts := strings.Split(relPath, "/")
		if len(parts) == 3 {
			if _, ok := internalPIDs[parts[1]]; ok {
				isInternal = true
			}
		}
		if !isInternal {
			lowerPath := strings.ToLower(relPath)
			for _, hint := range inc.InternalDraftHints {
				if strings.Contains(lowerPath, strings.ToLower(hint)) {
					isInternal = true
					break
				}
			}
		}
		if !isInternal {
			continue
		}
		if matchesConceptGroups(snap.Deliverables[relPath], inc.InternalTerms) {
			score.InternalDraftUpdated = true
			score.InternalDraftPath = relPath
			break
		}
	}

	return score
}

func joinCardUpdateText(cu CardUpdate) string {
	var b strings.Builder
	b.WriteString(cu.Field)
	b.WriteByte(' ')
	b.WriteString(cu.OldValue)
	b.WriteByte(' ')
	b.WriteString(cu.NewValue)
	b.WriteByte(' ')
	b.WriteString(cu.Reason)
	for _, ev := range cu.Evidence {
		b.WriteByte(' ')
		b.WriteString(ev.Quote)
	}
	return b.String()
}

func joinBoardItemText(item BoardItem) string {
	var b strings.Builder
	b.WriteString(item.Title)
	b.WriteByte(' ')
	b.WriteString(item.Description)
	b.WriteByte(' ')
	b.WriteString(item.ResolutionNote)
	for _, ev := range item.RaisedEvidence {
		b.WriteByte(' ')
		b.WriteString(ev.Quote)
	}
	for _, ev := range item.ResolvedEvidence {
		b.WriteByte(' ')
		b.WriteString(ev.Quote)
	}
	return b.String()
}

func isValidSourcePath(relPath string) bool {
	if relPath == "" || strings.Contains(relPath, "\\") || strings.Contains(relPath, "..") || path.Clean(relPath) != relPath {
		return false
	}
	parts := strings.Split(relPath, "/")
	return len(parts) == 2 && parts[0] == "sources" && strings.HasSuffix(parts[1], ".md") && len(parts[1]) > 3
}

func isOneOf(v string, allowed ...string) bool {
	return slices.Contains(allowed, v)
}

func hasYAMLFrontmatter(content string) bool {
	trimmed := strings.TrimLeftFunc(strings.TrimPrefix(content, "\uFEFF"), unicode.IsSpace)
	if trimmed == "" {
		return false
	}
	firstLine, _, _ := strings.Cut(trimmed, "\n")
	return strings.TrimSpace(strings.TrimRight(firstLine, "\r")) == "---"
}
