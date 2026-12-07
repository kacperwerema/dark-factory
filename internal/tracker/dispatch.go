package tracker

import "github.com/kacperwerema/dark-factory/internal/tokens"

// AgentDispatchPromptTemplate is the constant scaffolding text the issue
// viewer writes into every dispatched agent session's prompt. BuildAgentPrompt
// fills its named {{placeholders}} (slug, system, title, status, body, ...)
// from agentPromptFields; this string is the constant skeleton. Named, not
// positional: a ~20-slot Sprintf once put the system where the retrospective
// command's slug belongs.
//
// Kept in the tracker package so the workflow stats view can attribute its
// token weight without depending on the main package, and so the dispatch
// handler and the stats view share a single source of truth for the prompt
// text.
const AgentDispatchPromptTemplate = `You have been assigned this issue: {{slug}}

## Current status guidance

{{status_guidance}}

{{status_reminder}}

## How to work

Change the issue with issue-cli, never its .md file (gates: issue-cli process workflow, process transitions).
{{gate_rules}}

1. issue-cli start {{slug}} claims it.
2. The brief below is the body (show re-reads it). A brief's cause, cache key, fix or quoted form is a proposal, even your lead's: measure it on the unchanged code or read the parser first; if it differs, record a D-n (step 4) or retitle (update --title).
3. issue-cli check {{slug}} <id> [<id>...] ticks boxes without moving (checklist lists ids); append [--section "Name"] --body "..." writes in it.
{{ask_rule}}
5. issue-cli transition {{slug}} --to "<next-status>" --check <id> [<id>...] moves (an owner box refuses the call; no --dry-run needed).

This issue is your one task: at its last status, or a gate that waits on the human, stop. Don't run next, start, claim or move another issue, or start other agents. ` + CloseRule + `
Ask the user first: a backward transition, creating or deleting issues (except a child issue your lead asks for, or a failure main already has that no issue names).
Bugs: issue-cli report-bug "..." (engine), issue-cli create (project).
On a stop: issue-cli retrospective {{slug}} --body "Base workflow: ...\nSubsystem workflow for {{system}}: ...\nMissing system-specific instructions: ...\nTooling friction: ...", and tell the user.

## Reading code and docs

` + ReadRule + `{{named_files}}

## Issue metadata
  Title: {{title}}
  Status: {{status}}
  Priority: {{priority}}

{{body}}`

// ReadRule points a worker at the short forms before whole files: the code
// map, a change's footprint, and a docs page's outline or one section; and
// at batching a step's reads into one turn (one-file reads one per turn were
// the most common repeat turn, spend --turns follow_on_reads).
const ReadRule = "Read the short form first: issue-cli codemap (where each concern's code lives) and issue-cli affected \"$ISSUE_VIEWER_ISSUE_SLUG\" (what your branch touches) before opening files; issue-cli ref <page> (a docs page's outline, e.g. ref cli) and ref <page> <heading words> (one section) instead of reading a whole docs page. Each turn re-reads the whole context: read every file and run every look-up a step needs in one turn (one command over several files, or several tool calls in one message), not one per turn."

// JSONContractRule is the 1.x --json output contract. The shape guard
// (cmd/issue-cli TestJSONShapesMatchTheirCommands) prints it when a key is gone
// or retyped, and docs/CLI/overview.md quotes it.
const JSONContractRule = "Within 1.x a --json output may gain keys but never loses, renames or retypes one, and carries no schema_version unless the owner asks."

// CloseRule is who may close an issue as a duplicate: one sentence, the same
// in the worker brief, issue-cli close's help and its refusal.
const CloseRule = "A worker closes only duplicates of its own issue (--duplicate-of or --fixed-by its own slug) when its lead asks, and its own issue once main fixes it (--fixed-on-main <commit>)."

// DispatchGateLines fills the How to work section's stop line (gate_rules)
// and its step 4 (ask_rule): today's with YOLO off, the YOLO rule's with it on (D-5 of
// workflow/yolo-one-rule-in-the-status-guidance-instead-of-clarify-with-the-human).
func DispatchGateLines(wf *WorkflowConfig, yoloOn bool) map[string]string {
	const clarify = `Questions for the owner go only in the design's clarify round; outside it, a question: comment is for a blocker only.`
	if !yoloOn {
		return map[string]string{
			"gate_rules": `At a human-approval gate, tell the user in chat what to approve and where, then end your turn and don't poll: the human messages you once it is approved.`,
			"ask_rule": `4. Stop and ask the user (in chat, or a question: comment) when you need clarification or a manual check. Your own call: issue-cli decide <slug> --provisional --text "..."; the human's: --text "..." --quote "<their words>".
   ` + clarify,
		}
	}
	return map[string]string{
		"gate_rules": `YOLO is on (the rule above): never poll.`,
		"ask_rule":   `4. Unsure? issue-cli decide <slug> --provisional. ` + clarify,
	}
}

// AgentDispatchPromptStaticCost returns the approximate token count of the
// dispatch prompt scaffolding the bot reads on every fresh agent dispatch.
// Issue-specific substitutions (slug, title, body) are NOT included — the
// template's {{placeholders}} contribute negligible tokens. Use this as a
// per-dispatch baseline alongside per-transition costs.
func AgentDispatchPromptStaticCost() int {
	return tokens.Estimate(AgentDispatchPromptTemplate)
}
