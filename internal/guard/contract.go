package guard

import (
	"context"
	"errors"
	"fmt"

	"github.com/wax0629/cangting-agent/internal/workspace"
)

var (
	// ErrReadOnlyTarget indicates an AI tool attempted to mutate a read-only or system-managed path.
	ErrReadOnlyTarget = errors.New("guard: target path is read-only for agent")
	// ErrSourceImmutable indicates an AI tool attempted to overwrite or edit an existing raw source file.
	ErrSourceImmutable = errors.New("guard: existing raw source file is immutable for agent")
	// ErrValidationFailed indicates candidate content failed schema, pure Markdown, referential, or verbatim quote validation.
	ErrValidationFailed = errors.New("guard: candidate content validation failed")
	// ErrDecisionRegression indicates candidate JSON attempted to revert, alter, or delete an explicit user decision.
	ErrDecisionRegression = errors.New("guard: cannot revert or overwrite user-decided status")
	// ErrVersionConflict indicates expected_version did not match the current on-disk file version under lock.
	ErrVersionConflict = errors.New("guard: file version conflict")
	// ErrFirewallRejected indicates the context-isolated outbound firewall reviewer blocked a deliverable write.
	ErrFirewallRejected = errors.New("guard: outbound deliverable blocked by firewall review")
	// ErrReviewerUnavailable indicates a deliverable write failed because the firewall reviewer is nil or errored.
	ErrReviewerUnavailable = errors.New("guard: outbound firewall reviewer unavailable")
)

// VersionConflictError reports a failed optimistic concurrency check inside the workspace lock.
type VersionConflictError struct {
	RelPath         string
	ExpectedVersion string
	CurrentVersion  string
	Missing         bool
}

func (e *VersionConflictError) Error() string {
	if e.Missing {
		return fmt.Sprintf("%v: %s does not exist (expected version %q)", ErrVersionConflict, e.RelPath, e.ExpectedVersion)
	}
	return fmt.Sprintf("%v: %s has version %q, expected %q", ErrVersionConflict, e.RelPath, e.CurrentVersion, e.ExpectedVersion)
}

func (e *VersionConflictError) Unwrap() error {
	return ErrVersionConflict
}

// FirewallReviewInput contains the strictly isolated workspace facts passed to an outbound deliverable Reviewer.
// It excludes all main-agent conversation history and session store types.
type FirewallReviewInput struct {
	CompanyManual     string
	ProjectID         string
	ProjectName       string
	ClientOrg         string
	PartnerOrg        string
	ProjectSummary    string
	AgentMD           string
	ProjectGuardrails []workspace.RuleItem
	DeliverablePath   string
	Recipient         *workspace.Person
	RoleTips          []string
	CandidateMarkdown string
}

// FirewallViolation describes a concrete rule breach found in a candidate outbound deliverable.
type FirewallViolation struct {
	RuleID     string              `json:"rule_id"`
	Level      workspace.RuleLevel `json:"level"`
	Excerpt    string              `json:"excerpt,omitempty"`
	Reason     string              `json:"reason"`
	Suggestion string              `json:"suggestion,omitempty"`
}

// FirewallVerdict captures the structured review outcome produced by a Reviewer.
type FirewallVerdict struct {
	Passed     bool                          `json:"passed"`
	Checks     []workspace.FirewallRuleCheck `json:"checks"`
	Violations []FirewallViolation           `json:"violations,omitempty"`
}

// Reviewer evaluates candidate outbound deliverables in a context physically isolated from main chat history.
type Reviewer interface {
	ReviewDeliverable(ctx context.Context, in FirewallReviewInput) (FirewallVerdict, error)
}

// ReviewerFunc adapts an ordinary function to the Reviewer interface.
type ReviewerFunc func(ctx context.Context, in FirewallReviewInput) (FirewallVerdict, error)

// ReviewDeliverable calls f(ctx, in).
func (f ReviewerFunc) ReviewDeliverable(ctx context.Context, in FirewallReviewInput) (FirewallVerdict, error) {
	return f(ctx, in)
}

// WriteRequest describes an agent-initiated full-file create or overwrite targeting a workspace-relative path.
type WriteRequest struct {
	RelPath         string
	Content         string
	CreateOnly      bool
	ExpectedVersion string
}

// EditRequest describes an agent-initiated exact text replacement targeting an existing workspace-relative path.
type EditRequest struct {
	RelPath         string
	OldText         string
	NewText         string
	ReplaceAll      bool
	ExpectedVersion string
}

// MutationResult reports post-commit metadata after a guarded Write or Edit succeeds.
type MutationResult struct {
	RelPath      string
	Version      string
	Created      bool
	BytesWritten int
	TotalLines   int
	Replacements int
	AuditRecord  *workspace.FirewallAuditRecord
}
