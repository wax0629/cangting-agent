//go:build eval_agent

// Package agent implements the real-model business pitfall evaluation, holdout
// generalization benchmark, and Single-Prompt Baseline vs Full Harness
// comparison suite (#3, #46).
//
// This package is an external black-box harness: it MUST NOT import internal/*,
// cmd/*, or scripts/* packages and interacts with the compiled cangting binary
// exclusively through public HTTP REST and SSE APIs.
package agent
