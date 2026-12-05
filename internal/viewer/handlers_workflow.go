package viewer

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/retro"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

type RetroEntry struct {
	FileName     string
	FilePath     string
	IssueSlug    string
	IssueTitle   string
	Status       string
	System       string
	Date         string
	BodyHTML     string
	BodyRaw      string
	ModTime      time.Time
	ReviewStatus string
	// sectionsLower is the lowercased text of the labelled lines, kept
	// with the parse: the Retro page's pattern looks every term of the
	// selected retro up in every other one.
	sectionsLower string
}

// lowerSections is r's lowercased labelled-lines text (retro.SectionsText).
func (r *RetroEntry) lowerSections() string {
	if r.sectionsLower == "" {
		r.sectionsLower = strings.ToLower(retro.SectionsText(r.BodyRaw))
	}
	return r.sectionsLower
}

type ToolBugReportView struct {
	FileName    string
	FilePath    string
	IssueSlug   string
	Description string
	Tool        string
	Timestamp   string
	Status      string
}

type statusUpdateResponse struct {
	Status string `json:"status"`
}

func (s *Server) handleRetros(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string) {
	issues, err := proj.LoadIssues()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	retros, err := loadRetrospectives(proj)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	bugs, err := loadRelatedToolBugs(issues)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.handleRetroWb(w, r, proj, prefix, retros, bugs)
}

// retroCache keeps parsed retros: every agents model lists them all, and a
// body rendered to HTML is the expensive part.
var retroCache tracker.FileCache[*RetroEntry]

// retroFileText is the string parseRetroFile makes of a file; a test swaps
// it to watch that string get collected.
var retroFileText = func(data []byte) string { return string(data) }

func parseRetroFile(path string, info os.FileInfo) (*RetroEntry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := retroFileText(data)
	meta, body := retro.Parse(text)
	if strings.TrimSpace(body) == "" {
		body = strings.TrimSpace(text)
	}
	// body and meta are substrings of text: a kept one would pin the whole
	// file copy for as long as the entry is cached.
	body = strings.Clone(body)
	for k, v := range meta {
		meta[k] = strings.Clone(v)
	}
	page, err := tracker.ParseDocPage(filepath.Base(path), []byte(body))
	if err != nil {
		return nil, err
	}
	return &RetroEntry{
		sectionsLower: strings.ToLower(retro.SectionsText(body)),
		FileName:      info.Name(),
		FilePath:      path,
		IssueSlug:     meta["Issue"],
		IssueTitle:    meta["Title"],
		Status:        meta["Status"],
		System:        meta["System"],
		Date:          meta["Date"],
		BodyHTML:      page.BodyHTML,
		BodyRaw:       body,
		ModTime:       info.ModTime(),
		ReviewStatus:  normalizeRetroReviewStatus(meta["ReviewStatus"]),
	}, nil
}

func loadRetrospectives(proj *tracker.Project) ([]*RetroEntry, error) {
	retroDir := filepath.Join(projectRoot(proj), "retros")
	info, err := os.Stat(retroDir)
	if err != nil || !info.IsDir() {
		retroCache.Prune(retroDir, nil)
		return nil, nil
	}

	var retros []*RetroEntry
	seen := map[string]bool{}
	err = filepath.WalkDir(retroDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}

		fileInfo, err := d.Info()
		if err != nil {
			return err
		}
		seen[path] = true
		entry, err := retroCache.Get(path, fileInfo, func() (*RetroEntry, error) { return parseRetroFile(path, fileInfo) })
		if err != nil {
			return err
		}
		c := *entry
		retros = append(retros, &c)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking retros directory %s: %w", retroDir, err)
	}
	// A retro deleted or archived since the last walk leaves the cache.
	retroCache.Prune(retroDir, seen)

	sort.Slice(retros, func(i, j int) bool {
		return retros[i].ModTime.After(retros[j].ModTime)
	})

	return retros, nil
}

func loadRelatedToolBugs(issues []*tracker.Issue) ([]*ToolBugReportView, error) {
	issueSlugs := map[string]bool{}
	for _, issue := range issues {
		issueSlugs[issue.Slug] = true
	}

	type bugReport struct {
		IssueSlug   string `json:"issue_slug"`
		Description string `json:"description"`
		Tool        string `json:"tool"`
		Timestamp   string `json:"ts"`
		Status      string `json:"status"`
	}

	bugDir := filepath.Join(".", "bugs")
	info, err := os.Stat(bugDir)
	if err != nil || !info.IsDir() {
		return nil, nil
	}

	var bugs []*ToolBugReportView
	err = filepath.WalkDir(bugDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// report-bug --import moves the reports it filed into imported/.
			if d.Name() == "imported" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".json") {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		var report bugReport
		if err := json.Unmarshal(data, &report); err != nil {
			return nil
		}
		if report.IssueSlug == "" || !issueSlugs[report.IssueSlug] {
			return nil
		}

		bugs = append(bugs, &ToolBugReportView{
			FileName:    d.Name(),
			FilePath:    path,
			IssueSlug:   report.IssueSlug,
			Description: report.Description,
			Tool:        report.Tool,
			Timestamp:   report.Timestamp,
			Status:      normalizeBugStatus(report.Status),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking bugs directory %s: %w", bugDir, err)
	}

	sort.Slice(bugs, func(i, j int) bool {
		return bugs[i].Timestamp > bugs[j].Timestamp
	})

	return bugs, nil
}

func normalizeRetroReviewStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "open":
		return "open"
	case "processed", "done":
		return "processed"
	default:
		return "open"
	}
}

func normalizeBugStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "open":
		return "open"
	case "fixed", "done":
		return "fixed"
	case "wontfix", "won't fix", "wont-fix":
		return "wontfix"
	default:
		return "open"
	}
}

func countBugsByStatus(bugs []*ToolBugReportView) map[string]int {
	counts := map[string]int{
		"open":    0,
		"fixed":   0,
		"wontfix": 0,
	}
	for _, bug := range bugs {
		counts[normalizeBugStatus(bug.Status)]++
	}
	return counts
}

func findRetroByFileName(proj *tracker.Project, fileName string) (*RetroEntry, error) {
	retros, err := loadRetrospectives(proj)
	if err != nil {
		return nil, err
	}
	for _, retro := range retros {
		if retro.FileName == fileName {
			return retro, nil
		}
	}
	return nil, nil
}

func (s *Server) handleUpdateRetroStatus(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string) {
	fileName := strings.TrimPrefix(r.URL.Path, prefix+"/retros/retro/")
	fileName = strings.TrimSuffix(fileName, "/status")
	fileName = strings.TrimSpace(fileName)
	if fileName == "" || strings.Contains(fileName, "/") || strings.Contains(fileName, `\`) {
		http.NotFound(w, r)
		return
	}

	var body struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid JSON body"}`, http.StatusBadRequest)
		return
	}
	status := normalizeRetroReviewStatus(body.Status)

	retro, err := findRetroByFileName(proj, fileName)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, strings.ReplaceAll(err.Error(), `"`, `'`)), http.StatusInternalServerError)
		return
	}
	if retro == nil {
		http.NotFound(w, r)
		return
	}

	if err := writeRetrospectiveStatus(retro, status); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, strings.ReplaceAll(err.Error(), `"`, `'`)), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(statusUpdateResponse{Status: status})
}

func writeRetrospectiveStatus(retro *RetroEntry, status string) error {
	if retro == nil {
		return fmt.Errorf("retro is required")
	}
	content, err := os.ReadFile(retro.FilePath)
	if err != nil {
		return err
	}
	updated := replaceOrInsertRetrospectiveStatus(string(content), status)
	return os.WriteFile(retro.FilePath, []byte(updated), 0644)
}

func replaceOrInsertRetrospectiveStatus(content string, status string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "ReviewStatus:") {
			lines[i] = "ReviewStatus: " + status
			return strings.Join(lines, "\n")
		}
	}

	insertAt := -1
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "Date:") {
			insertAt = i + 1
		}
	}
	if insertAt == -1 {
		insertAt = 0
		for insertAt < len(lines) && strings.TrimSpace(lines[insertAt]) == "" {
			insertAt++
		}
		if insertAt < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[insertAt]), "#") {
			insertAt++
		}
		for insertAt < len(lines) && strings.TrimSpace(lines[insertAt]) != "" {
			insertAt++
		}
	}

	newLines := append([]string{}, lines[:insertAt]...)
	newLines = append(newLines, "ReviewStatus: "+status)
	newLines = append(newLines, lines[insertAt:]...)
	return strings.Join(newLines, "\n")
}

func (s *Server) handleUpdateBugStatus(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string) {
	fileName := strings.TrimPrefix(r.URL.Path, prefix+"/retros/bug/")
	fileName = strings.TrimSuffix(fileName, "/status")
	fileName = strings.TrimSpace(fileName)
	if fileName == "" || strings.Contains(fileName, "/") || strings.Contains(fileName, `\`) {
		http.NotFound(w, r)
		return
	}

	var body struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid JSON body"}`, http.StatusBadRequest)
		return
	}
	status := normalizeBugStatus(body.Status)

	issues, err := proj.LoadIssues()
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, strings.ReplaceAll(err.Error(), `"`, `'`)), http.StatusInternalServerError)
		return
	}
	bugs, err := loadRelatedToolBugs(issues)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, strings.ReplaceAll(err.Error(), `"`, `'`)), http.StatusInternalServerError)
		return
	}

	var target *ToolBugReportView
	for _, bug := range bugs {
		if bug.FileName == fileName {
			target = bug
			break
		}
	}
	if target == nil {
		http.NotFound(w, r)
		return
	}

	if err := writeBugStatus(target.FilePath, status); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, strings.ReplaceAll(err.Error(), `"`, `'`)), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(statusUpdateResponse{Status: status})
}

func writeBugStatus(path string, status string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	var data map[string]interface{}
	if err := json.Unmarshal(content, &data); err != nil {
		return err
	}
	data["status"] = status

	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(encoded, '\n'), 0644)
}
