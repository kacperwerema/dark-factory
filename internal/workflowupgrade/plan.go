package workflowupgrade

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// CustomStamp marks a hand-built workflow.yaml: no hints, no proposals.
const CustomStamp = "custom"

// DefaultTemplate is the template an unstamped workflow.yaml is
// compared with when --template is not given.
const DefaultTemplate = "development"

// Upgrade plan statuses.
const (
	StatusUpToDate        = "up_to_date"
	StatusBehind          = "behind"
	StatusUnstamped       = "unstamped"
	StatusCustom          = "custom"
	StatusUnknownTemplate = "unknown_template"
	// StatusUndecided: the stamp is current but the record leaves proposals
	// undecided; the owner picks or declines them.
	StatusUndecided = "undecided"
	// StatusStaleRecord: the stamp is current but the file has features its
	// record doesn't list; `issue-cli workflow scan` records them.
	StatusStaleRecord = "stale_record"
)

// ReadStamp returns the raw `template:` value of a workflow file.
func ReadStamp(raw []byte) string {
	var doc struct {
		Template string `yaml:"template"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return ""
	}
	return strings.TrimSpace(doc.Template)
}

// ParseStamp splits "development@v0.36.0" into name and version.
func ParseStamp(stamp string) (name, version string, ok bool) {
	name, version, found := strings.Cut(stamp, "@")
	name, version = strings.TrimSpace(name), strings.TrimSpace(version)
	if !found || name == "" || ParseVersion(version) == nil {
		return "", "", false
	}
	return name, version, true
}

// BundledVersion is the version in the bundled template's own stamp.
func BundledVersion(name string) (string, error) {
	data, err := ReadTemplate(name)
	if err != nil {
		return "", err
	}
	stampName, version, ok := ParseStamp(ReadStamp(data))
	if !ok || stampName != name {
		return "", fmt.Errorf("bundled template %q has no valid `template: %s@vX.Y.Z` stamp — this is a build issue", name, name)
	}
	return version, nil
}

// ParseVersion parses vX.Y.Z (the leading v is optional) into its numbers.
func ParseVersion(v string) []int {
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return nil
	}
	nums := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil
		}
		nums[i] = n
	}
	return nums
}

// CompareVersions returns -1, 0 or 1. Unparseable versions sort first.
func CompareVersions(a, b string) int {
	va, vb := ParseVersion(a), ParseVersion(b)
	switch {
	case va == nil && vb == nil:
		return 0
	case va == nil:
		return -1
	case vb == nil:
		return 1
	}
	for i := 0; i < 3; i++ {
		if va[i] != vb[i] {
			if va[i] < vb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

type Proposal struct {
	Number     int    `json:"number"`
	ID         string `json:"id"`
	Kind       string `json:"kind"` // "new", or "update" for a newer version of an installed feature
	Version    string `json:"version"`
	Installed  string `json:"installed_version,omitempty"`
	Category   string `json:"category"`
	InTemplate bool   `json:"in_template"`
	Declined   bool   `json:"declined,omitempty"`
	// Present: an update whose feature the file already has; only its
	// features: record is older, so `workflow scan --installed` records it
	// and nothing in the file needs adding.
	Present  bool   `json:"present_in_file,omitempty"`
	Title    string `json:"title"`
	What     string `json:"what"`
	Why      string `json:"why"`
	Where    string `json:"where"`
	Snippet  string `json:"snippet"`
	Question string `json:"question"`
	// Setup is the entry's steps beyond the snippet (owner or agent).
	Setup []SetupStep `json:"setup,omitempty"`
	// Needs lists required entries the project lacks; only --all lists
	// such a proposal.
	Needs []string `json:"needs,omitempty"`
	// Experiment is the experiment that measured the feature, if any.
	Experiment *ExperimentRef `json:"experiment,omitempty"`
}

type Plan struct {
	Status       string `json:"status"`
	WorkflowFile string `json:"workflow_file"`
	Template     string `json:"template"`
	Current      string `json:"current"`
	Latest       string `json:"latest"`
	// RecordSource is "record" when the file has a features: record (it
	// decides what is installed) or "detection" when the catalog probes do.
	RecordSource string     `json:"record_source"`
	Record       *RecordOut `json:"record,omitempty"`
	All          bool       `json:"all"`
	Proposals    []Proposal `json:"proposals"`
	Present      []string   `json:"already_present"`
	Declined     []string   `json:"declined"`
	Unrecorded   []string   `json:"detected_unrecorded"`
	// Undecided lists the proposals made without --all: the features the
	// record leaves for the owner to pick or decline.
	Undecided []string `json:"undecided"`
	// Missing lists the proposals whose feature is not in the file: the
	// ones to adopt. RecordOnly lists the features the file has whose
	// record is older (a Present update) or absent (Unrecorded): `workflow
	// scan` records them, nothing to adopt.
	Missing    []string `json:"missing"`
	RecordOnly []string `json:"record_only"`
	BackupPath string   `json:"backup_path,omitempty"`
	Steps      []string `json:"steps"`
	Message    string   `json:"message"`
}

type RecordOut struct {
	Installed []string `json:"installed"`
	Declined  []string `json:"declined"`
}

const (
	ProposalNew    = "new"
	ProposalUpdate = "update"
)

// BuildPlan compares a workflow file with the bundled templates and
// the feature catalog and lists the features to propose. It reads only;
// templateFlag picks the template for an unstamped file, and all lists every
// catalog feature the file lacks (ignoring the stamp, propose: and
// templates:), declined ones included.
//
// What counts as installed comes from the features: record when the file has
// one, otherwise from the catalog's detection probes.
func BuildPlan(path string, raw []byte, templateFlag string, all bool) (*Plan, error) {
	plan := &Plan{WorkflowFile: path, All: all, Proposals: []Proposal{}, Present: []string{}, Declined: []string{}, Unrecorded: []string{}, Undecided: []string{}, Missing: []string{}, RecordOnly: []string{}, Steps: []string{}}
	done, err := planTemplate(plan, ReadStamp(raw), strings.TrimSpace(templateFlag))
	if err != nil {
		return nil, err
	}
	if done {
		return plan, nil
	}

	latest, err := BundledVersion(plan.Template)
	if err != nil {
		if !IsBundled(plan.Template) {
			plan.Status = StatusUnknownTemplate
			plan.Message = fmt.Sprintf("no bundled template named %q (bundled: %s).", plan.Template, strings.Join(Templates(), ", "))
			return plan, nil
		}
		return nil, err
	}
	plan.Latest = latest
	upToDate := plan.Status == "" && CompareVersions(plan.Current, latest) >= 0
	if plan.Status == "" {
		plan.Status = StatusBehind
		if upToDate {
			plan.Status = StatusUpToDate
		}
	}

	scan, err := newEntryScan(plan, raw, all)
	if err != nil {
		return nil, err
	}
	for _, e := range scan.entries {
		scan.propose(plan, e)
	}
	// The missing ones first, so the numbers run in order through the
	// "missing" block and on into the "present, record only" one.
	sort.SliceStable(plan.Proposals, func(i, j int) bool { return !plan.Proposals[i].Present && plan.Proposals[j].Present })
	for i := range plan.Proposals {
		plan.Proposals[i].Number = i + 1
	}
	plan.Missing, plan.RecordOnly = splitProposals(plan.Proposals, plan.Unrecorded)

	// A current stamp is up to date only when the record decides
	// everything: an unrecorded feature or an undecided proposal is not.
	if upToDate && len(plan.Unrecorded) > 0 {
		plan.Status, upToDate = StatusStaleRecord, false
	} else if upToDate && len(plan.Undecided) > 0 {
		plan.Status, upToDate = StatusUndecided, false
	}

	stampLine := fmt.Sprintf("template: %s@%s", plan.Template, latest)
	switch {
	case len(plan.Proposals) == 0:
		nothingToPropose(plan, path, stampLine, upToDate, scan.hasRecord)
	case len(plan.Missing) == 0:
		recordOnlySteps(plan, path, stampLine)
	default:
		adoptSteps(plan, path, stampLine)
	}
	return plan, nil
}

// planTemplate reads the stamp into the plan's template and current
// version; done is true when the plan is complete (custom or unknown).
func planTemplate(plan *Plan, stamp, templateFlag string) (done bool, err error) {
	if stamp == CustomStamp {
		plan.Status = StatusCustom
		plan.Template = CustomStamp
		plan.Message = "workflow.yaml is marked `template: custom`; there is nothing to upgrade. Remove the line or set `template: <name>@<version>` to get proposals."
		return true, nil
	}
	if stamp == "" {
		plan.Status = StatusUnstamped
		plan.Template = templateFlag
		if plan.Template == "" {
			plan.Template = DefaultTemplate
		}
		return false, nil
	}
	name, version, ok := ParseStamp(stamp)
	if !ok {
		plan.Status = StatusUnknownTemplate
		plan.Template = stamp
		plan.Message = fmt.Sprintf("`template: %s` is not <name>@vX.Y.Z (e.g. %s@%s) or custom. Fix the stamp, or remove it and pass --template.", stamp, DefaultTemplate, "v0.36.0")
		return true, nil
	}
	if templateFlag != "" && templateFlag != name {
		return false, fmt.Errorf("workflow.yaml is stamped %s; --template only applies to an unstamped workflow.yaml", stamp)
	}
	plan.Template, plan.Current = name, version
	return false, nil
}

// entryScan is what BuildPlan weighs each catalog entry against: the
// file, its features: record and the template's own features.
type entryScan struct {
	all        bool
	entries    []Entry
	idx        map[string]Entry
	inTemplate map[string]bool
	hasRecord  bool
	installed  map[string]string
	declined   map[string]bool
	doc        map[string]any
}

func newEntryScan(plan *Plan, raw []byte, all bool) (*entryScan, error) {
	entries, err := Catalog()
	if err != nil {
		return nil, err
	}
	inTemplate, err := templateFeatures(plan.Template)
	if err != nil {
		return nil, err
	}
	rec, hasRecord := ReadRecord(raw)
	installed, declined := RecordIndex(rec)
	plan.RecordSource = "detection"
	if hasRecord {
		plan.RecordSource = "record"
		plan.Record = &RecordOut{Installed: append([]string{}, rec.Installed...), Declined: append([]string{}, rec.Declined...)}
	}
	return &entryScan{all: all, entries: entries, idx: catalogIndex(entries), inTemplate: inTemplate,
		hasRecord: hasRecord, installed: installed, declined: declined, doc: ParseDoc(raw)}, nil
}

// has reports whether the project has entry id: recorded or detected.
func (s *entryScan) has(id string) bool {
	if _, ok := s.installed[id]; ok {
		return true
	}
	return Detect(s.idx[id], s.doc).Matches > 0
}

// propose sorts one catalog entry into the plan: proposed, present,
// declined, unrecorded or left out.
func (s *entryScan) propose(plan *Plan, e Entry) {
	// newer: the stamp predates the entry, so the project hasn't been
	// offered this version yet. Only a file without a features: record
	// is gated by it. With a record, the record decides: an entry that
	// is neither installed nor declined is proposed whatever the stamp
	// says, so bumping the stamp can't hide an undecided feature.
	newer := s.hasRecord || plan.Current == "" || CompareVersions(e.Version, plan.Current) > 0
	var needs []string
	for _, id := range e.Requires {
		if !s.has(id) {
			needs = append(needs, id)
		}
	}
	pending := newer && e.Propose && e.appliesTo(plan.Template) && len(needs) == 0
	offer := s.all || pending
	p := Proposal{
		ID:         e.ID,
		Kind:       ProposalNew,
		Version:    e.Version,
		Category:   e.Category,
		InTemplate: s.inTemplate[e.ID],
		Title:      e.Title,
		What:       strings.TrimSpace(e.What),
		Why:        strings.TrimSpace(e.Why),
		Where:      e.Where,
		Snippet:    strings.ReplaceAll(strings.TrimRight(e.Snippet, "\n"), "{{today}}", time.Now().Format("2006-01-02")),
		Question:   e.Question,
		Setup:      e.Setup,
		Needs:      needs,
		Experiment: e.Experiment,
	}
	if s.hasRecord {
		if s.recorded(plan, e, p, newer) {
			return
		}
	} else if Detect(e, s.doc).Matches > 0 {
		plan.Present = append(plan.Present, e.ID)
		return
	}
	if offer {
		plan.Proposals = append(plan.Proposals, p)
	}
	if pending {
		plan.Undecided = append(plan.Undecided, e.ID)
	}
}

// recorded handles an entry the features: record installs or declines, or
// the file has unrecorded; it reports whether it did.
func (s *entryScan) recorded(plan *Plan, e Entry, p Proposal, newer bool) bool {
	if v, ok := s.installed[e.ID]; ok {
		plan.Present = append(plan.Present, e.ID)
		if (s.all || newer) && v != "" && CompareVersions(e.Version, v) > 0 {
			p.Kind, p.Installed = ProposalUpdate, v
			p.Present = Detect(e, s.doc).Matches > 0
			plan.Proposals = append(plan.Proposals, p)
			if newer {
				plan.Undecided = append(plan.Undecided, e.ID)
			}
		}
		return true
	}
	if s.declined[e.ID] {
		plan.Declined = append(plan.Declined, e.ID)
		if s.all {
			p.Declined = true
			plan.Proposals = append(plan.Proposals, p)
		}
		return true
	}
	if Detect(e, s.doc).Matches > 0 {
		// In the file but not in the record: scan, don't propose.
		plan.Unrecorded = append(plan.Unrecorded, e.ID)
		return true
	}
	return false
}

// nothingToPropose writes the message and steps of a plan with no
// proposals.
func nothingToPropose(plan *Plan, path, stampLine string, upToDate, hasRecord bool) {
	switch {
	case plan.Status == StatusStaleRecord:
		plan.Message = fmt.Sprintf("workflow.yaml's stamp matches the bundled %s template (%s), but its %s.", plan.Template, plan.Latest, plan.StaleRecord())
	case upToDate && hasRecord:
		plan.Message = fmt.Sprintf("workflow.yaml is up to date with the bundled %s template (%s).", plan.Template, plan.Latest)
	case upToDate:
		plan.Message = fmt.Sprintf("workflow.yaml is up to date with the bundled %s template (%s). It has no features: record yet; `issue-cli workflow scan` writes one.", plan.Template, plan.Latest)
		plan.Steps = append(plan.Steps, "Record the features the file has: `issue-cli workflow scan` (preview with --dry-run).")
	default:
		plan.Message = fmt.Sprintf("No features to propose: workflow.yaml already has everything the bundled %s template (%s) offers. Add `%s` at the top of workflow.yaml to record that.", plan.Template, plan.Latest, stampLine)
		plan.Steps = append(plan.Steps, fmt.Sprintf("Set the stamp: add or update `%s` at the top of %s.", stampLine, path))
		if !hasRecord {
			plan.Steps = append(plan.Steps, "Record the features the file has: `issue-cli workflow scan` (preview with --dry-run).")
		}
	}
	if len(plan.Unrecorded) > 0 {
		plan.Steps = append(plan.Steps, "Some features are in the file but not in its features: record; run `issue-cli workflow scan` to record them.")
	}
}

// recordOnlySteps writes the message and steps of a plan whose every
// proposal is a feature the file already has at an older record version:
// nothing to adopt, only the record to bring up.
func recordOnlySteps(plan *Plan, path, stampLine string) {
	present := presentUpdates(plan.Proposals)
	plan.Message = fmt.Sprintf("Nothing missing: workflow.yaml already has every feature the bundled %s template (%s) proposes; %d present, record only (%s), recorded at an older version.", plan.Template, plan.Latest, len(present), strings.Join(present, ", "))
	plan.Steps = []string{
		fmt.Sprintf("Record them at the catalog version: `issue-cli workflow scan --installed %s` (preview with --dry-run). Nothing else in the file changes.", strings.Join(present, ",")),
		fmt.Sprintf("Set the stamp at the top of %s: `%s`.", path, stampLine),
		"Validate: run `issue-cli process workflow` and fix anything under == Warnings (workflow.yaml) ==.",
	}
	if len(plan.Unrecorded) > 0 {
		plan.Steps = append(plan.Steps, "Some features are in the file but not in its features: record; `issue-cli workflow scan` records them with the rest.")
	}
}

// adoptSteps writes the message, backup path and steps of a plan with
// missing features to adopt.
func adoptSteps(plan *Plan, path, stampLine string) {
	plan.BackupPath = NextBackupPath(path)
	note := ""
	switch plan.Status {
	case StatusStaleRecord:
		note = fmt.Sprintf("The stamp matches the bundled %s template (%s), but the %s. ", plan.Template, plan.Latest, plan.StaleRecord())
	case StatusUndecided:
		note = fmt.Sprintf("The stamp matches the bundled %s template (%s), but the features: record leaves %d undecided; `issue-cli workflow scan --installed/--declined` records each pick. ", plan.Template, plan.Latest, len(plan.Undecided))
	}
	split := ""
	if n := len(plan.RecordOnly); n > 0 {
		split = fmt.Sprintf(" (%d more present in the file, record only: `issue-cli workflow scan` records them)", n)
	}
	plan.Message = note + fmt.Sprintf("%d missing feature(s) to propose%s. Only act on them if the operator asked you to upgrade workflow.yaml; otherwise tell them an upgrade is available and stop.", len(plan.Missing), split)
	plan.Steps = []string{
		"Continue only if the operator explicitly asked for a workflow upgrade. Otherwise tell them it is available (`issue-cli workflow upgrade` lists it) and stop.",
		"Propose the items one at a time: say what it is and why it helps, ask its question, and note whether the human picks or declines it. Don't apply anything they didn't pick.",
		fmt.Sprintf("Back up the current file: cp %s %s", path, plan.BackupPath),
		fmt.Sprintf("Write the new %s: the old content plus each picked snippet, adapted to the project's own status names and sections. Keep every existing customisation; ask the human when a snippet conflicts with one.", filepath.Base(path)),
		fmt.Sprintf("Only once every proposal is installed or declined, set the stamp at the top of the file: `%s`. While any is undecided, leave the stamp as it is.", stampLine),
		"Record the result: `issue-cli workflow scan --installed <picked ids> --declined <declined ids>` (comma-separated). It writes the features: record, and upgrade stops proposing declined items; the human can re-open one later with `issue-cli workflow scan --forget <id>`.",
		"Validate: run `issue-cli process workflow` and fix anything under == Warnings (workflow.yaml) ==.",
		"Existing issues keep the checklist sections they already have; new sections appear as issues pass the changed transitions.",
	}
}

// splitProposals sorts the proposals into the missing ones (not in the
// file) and the record-only ones: Present updates, then the unrecorded ids.
func splitProposals(proposals []Proposal, unrecorded []string) (missing, recordOnly []string) {
	missing, recordOnly = []string{}, []string{}
	for _, p := range proposals {
		if p.Present {
			recordOnly = append(recordOnly, p.ID)
		} else {
			missing = append(missing, p.ID)
		}
	}
	return missing, append(recordOnly, unrecorded...)
}

// presentUpdates is the ids of the proposals the file already has.
func presentUpdates(proposals []Proposal) []string {
	ids := []string{}
	for _, p := range proposals {
		if p.Present {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

// StaleRecord is the warning for a features: record that misses features
// the file has, whatever the stamp says; "" otherwise. Undecided proposals
// are the owner's call, not staleness.
func (p *Plan) StaleRecord() string {
	if p == nil || len(p.Unrecorded) == 0 {
		return ""
	}
	return fmt.Sprintf("features: record is stale: %s detected in the file but not recorded; `issue-cli workflow scan` records it", strings.Join(p.Unrecorded, ", "))
}

// templateFeatures is the set of feature ids in a bundled template's
// own features: record.
func templateFeatures(name string) (map[string]bool, error) {
	data, err := ReadTemplate(name)
	if err != nil {
		return nil, err
	}
	rec, _ := ReadRecord(data)
	installed, _ := RecordIndex(rec)
	set := make(map[string]bool, len(installed))
	for id := range installed {
		set[id] = true
	}
	return set, nil
}

func IsBundled(name string) bool {
	for _, t := range Templates() {
		if t == name {
			return true
		}
	}
	return false
}

// NextBackupPath returns the first workflow.oldN.yaml next to path
// that doesn't exist yet.
func NextBackupPath(path string) string {
	dir := filepath.Dir(path)
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	for n := 1; ; n++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s.old%d.yaml", base, n))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
}
