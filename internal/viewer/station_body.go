package viewer

import (
	"bytes"
	"fmt"
	"html"
	"html/template"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/testids"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The station's body (G76): folded by "## " section, each block numbered
// (top-level elements in order, a heading is one) so the comments on it keep
// their place (static/station-body.js), and the data table where the body's
// <!-- data --> marker is.

// WbIssueData is the body's data table.
type WbIssueData struct {
	URL     string
	HasTier bool
	Rows    []WbIssueDataRow
}

// WbIssueDataRow is one entry; Statuses and Tiers are its selects' options,
// with the entry's own value when the marker does not list it.
type WbIssueDataRow struct {
	ID                                 int
	Description, Status, Tier, Comment string
	Statuses, Tiers                    []string
	CommentHTML                        template.HTML
}

// issueData is the body's data table; nil when the body has no marker and
// the issue no entries.
func issueData(issue *tracker.Issue, prefix string, marker tracker.DataMarker) *WbIssueData {
	store, err := tracker.LoadData(issue.FilePath)
	if err != nil {
		store = tracker.DataStore{}
	}
	if !marker.Found && len(store.Entries) == 0 {
		return nil
	}
	statuses := tracker.ResolveDataStatuses(marker.Statuses, store.Entries)
	tiers := tracker.ResolveDataTiers(marker.Tiers, store.Entries)
	d := &WbIssueData{URL: prefix + "/issue/" + issue.Slug + "/data/", HasTier: len(tiers) > 0}
	for _, e := range store.Entries {
		d.Rows = append(d.Rows, WbIssueDataRow{ID: e.ID, Description: e.Description, Status: e.Status, Tier: e.Tier, Comment: e.Comment,
			Statuses: withValue(statuses, e.Status), Tiers: withValue(tiers, e.Tier),
			CommentHTML: template.HTML(linkifyComment(e.Comment))}) // escaped by linkifyComment
	}
	return d
}

// withValue is list with v added when it is not in it.
func withValue(list []string, v string) []string {
	out := append([]string(nil), list...)
	for _, s := range list {
		if s == v {
			return out
		}
	}
	if v != "" {
		out = append(out, v)
	}
	return out
}

// dataSlot holds the table's place while the body is rewritten: a block of
// its own, which neither links nor images touch.
const dataSlot = `<div data-bd-slot></div>`

// h2Re finds a rendered "## " heading; the renderer writes each on its own
// line.
var h2Re = regexp.MustCompile(`(?m)^<h2[^>]*>(.*?)</h2>`)

var tagRe = regexp.MustCompile(`<[^>]+>`)

// blockTagRe finds the tags that open or close at the top level of a body.
var blockTagRe = regexp.MustCompile(`<(/?)([a-zA-Z][a-zA-Z0-9]*)(?:\s[^>]*)?>`)

// voidTags have no closing tag.
var voidTags = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true, "link": true, "source": true, "track": true, "wbr": true}

// topBlocks counts the top-level elements of rendered HTML and says how deep
// it ends: 0 unless it stops inside an element.
func topBlocks(h string) (blocks, depth int) {
	for _, m := range blockTagRe.FindAllStringSubmatch(h, -1) {
		switch {
		case m[1] == "/":
			depth--
		case voidTags[strings.ToLower(m[2])]:
			if depth == 0 {
				blocks++
			}
		default:
			if depth == 0 {
				blocks++
			}
			depth++
		}
	}
	return blocks, depth
}

// stationBodyParts renders the body and cuts it at each top-level "## "
// heading. The counts come from the fold (the same as the body index). Each
// part carries the number of its first block; a heading is the block before.
func (s *Server) stationBodyParts(issue *tracker.Issue, prefix, root string, slugMap map[string]string, fold []foldSection) []WbBodyPart {
	body := issue.BodyHTML()
	marker := tracker.ParseDataMarker(body)
	table := ""
	if d := issueData(issue, prefix, marker); d != nil {
		var buf bytes.Buffer
		if err := s.tmpl.ExecuteTemplate(&buf, "wb/issue-data", d); err == nil {
			table = strings.TrimSpace(buf.String())
		}
	}
	if marker.Found {
		body = body[:marker.Start] + dataSlot + body[marker.Start+len(marker.Raw):]
	} else if table != "" {
		body += dataSlot
	}
	body = rewriteRelativeImages(body, prefix, filepath.Dir(issue.FilePath), root)
	body = linkIssueRefs(body, prefix, slugMap)

	byKey := map[string]foldSection{}
	for _, f := range fold {
		byKey[f.Key] = f
	}
	var locs [][]int
	for _, loc := range h2Re.FindAllStringSubmatchIndex(body, -1) {
		// A heading inside a quote or a list is not a section.
		if _, depth := topBlocks(body[:loc[0]]); depth == 0 {
			locs = append(locs, loc)
		}
	}
	fill := func(h string) template.HTML { return template.HTML(strings.Replace(h, dataSlot, table, 1)) }
	var parts []WbBodyPart
	start := len(body)
	if len(locs) > 0 {
		start = locs[0][0]
	}
	if intro := strings.TrimSpace(body[:start]); intro != "" {
		parts = append(parts, WbBodyPart{ID: "intro", Title: "Intro", Intro: true, HTML: fill(intro), Tone: "idle"})
	}
	if n, _ := topBlocks(body); n == 0 {
		// An empty body keeps block 0: issue-cli writes its comments there.
		parts = []WbBodyPart{{ID: "intro", Title: "Intro", Intro: true, HTML: `<p>No description provided.</p>`, Tone: "idle"}}
	}
	block, _ := topBlocks(body[:start])
	for i, loc := range locs {
		end := len(body)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		title := strings.TrimSpace(html.UnescapeString(tagRe.ReplaceAllString(body[loc[2]:loc[3]], "")))
		key := headingKey(title)
		f, ok := byKey[key]
		if !ok {
			f = foldSection{ID: testids.Segment(key)}
		}
		p := WbBodyPart{ID: f.ID, Title: title, Tone: "idle", Block: block + 1, HTML: fill(body[loc[1]:end])}
		n, _ := topBlocks(body[loc[1]:end])
		block += 1 + n
		if f.Total > 0 {
			p.Count = fmt.Sprintf("%d/%d", f.Done, f.Total)
			switch {
			case f.Done == f.Total:
				p.Tone = "green"
			case ownerSection(title):
				p.Tone = "you"
			}
		}
		parts = append(parts, p)
	}
	return parts
}
