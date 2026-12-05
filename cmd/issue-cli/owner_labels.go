package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/experiment"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// ownerLabels are the labels that keep gates the owner's under YOLO
// (yolo.OwnerReason), the only ones create and update set: other labels
// route skills and MCP servers to workers (workers: in workflow.yaml).
// Nothing in issue-cli takes one off again.
var ownerLabels = []string{experiment.Label, tracker.TrialLabel, tracker.DesignFirstLabel}

const ownerLabelFlagHelp = "experiment (YOLO passes no gate: the owner adopts it), trial (YOLO passes its gates up to the one that adopts it) or design-first (the owner sees the design before the build); repeatable"

// trialTitlePrefix starts the title of a trial: a change to try and keep or
// drop on what it measures, as sweeps and post-mortems propose them.
const trialTitlePrefix = "try:"

// isTrialTitle reports whether title names a trial.
func isTrialTitle(title string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(title)), trialTitlePrefix)
}

// checkOwnerLabels are the --label values, lower-cased, each once.
func checkOwnerLabels(values []string) ([]string, error) {
	var out []string
	for _, v := range values {
		l := strings.ToLower(strings.TrimSpace(v))
		if !slices.Contains(ownerLabels, l) {
			return nil, fmt.Errorf("--label %q: one of %s", v, strings.Join(ownerLabels, ", "))
		}
		if !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out, nil
}

// withTrialLabel is labels for a new issue titled title: a trial's hold
// trial too, unless it is labelled experiment (which holds every gate) or
// trial already. Under YOLO a trial waits only at its adoption gate
// (yolo.AdoptionGate, D-1 of
// workflow/a-trial-titled-try-waits-for-the-owner-at-its-adoption-gate-only-and-yolo-passes-the-gates-before-it).
func withTrialLabel(title string, labels []string) []string {
	if isTrialTitle(title) && !experiment.Is(labels) && !tracker.IsTrial(labels) {
		return append(slices.Clone(labels), tracker.TrialLabel)
	}
	return labels
}

// addLabels is have with each of add it lacks (any case).
func addLabels(have, add []string) []string {
	out := slices.Clone(have)
	for _, l := range add {
		if !slices.ContainsFunc(out, func(h string) bool { return strings.EqualFold(strings.TrimSpace(h), l) }) {
			out = append(out, l)
		}
	}
	return out
}
