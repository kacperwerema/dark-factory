package viewer

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/postmortem"
	"github.com/kacperwerema/dark-factory/internal/retro"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The queue page's defaults: POST postmortems/defaults refuses by default
// every action the page loaded and posts back (postmortem.Default: nothing
// is agreed or written outside the retro), and POST
// postmortems/default-after sets the timed default (postmortem_watch.go).
// Owner-only through ownerOnlyRoute's postmortems/ prefix; agents and the
// CLI have no way to either.

// PostmortemsDefaults is the button, its confirm and the timed default.
type PostmortemsDefaults struct {
	SignedIn      bool
	URL, AfterURL string
	// Items is every open action as the page loaded it, the JSON the POST
	// carries back. Count is how many, Named how many have a fix underway,
	// Refused the rest.
	Items                 string
	Count, Named, Refused int
	// Sweep is when a retro sweep last read, "" with none recorded.
	Sweep string
	// After is the setting; AfterDays the days its box shows, AfterDue how
	// many actions the next run refuses.
	After          postmortem.After
	AfterSince     string
	AfterDays, Max int
	AfterDue       int
	AfterErr       string
	// Done is the line after the click, read from the reload's query.
	Done string
}

// PostmortemsBatch is one default run Marked lately can undo whole.
type PostmortemsBatch struct {
	Tag, At string
	Auto    bool
	Rows    []PostmortemsRow
}

// addPostmortemsBatch adds row to the run tag names, newest mark first.
func addPostmortemsBatch(list []PostmortemsBatch, tag string, row PostmortemsRow, now time.Time) []PostmortemsBatch {
	for i := range list {
		if list[i].Tag == tag {
			list[i].Rows = append(list[i].Rows, row)
			return list
		}
	}
	b := PostmortemsBatch{Tag: tag, Rows: []PostmortemsRow{row}}
	if at, auto, ok := postmortem.ParseDefaultTag(tag, now.Location()); ok {
		b.At, b.Auto = at.Format("Mon 2 Jan, 15:04"), auto
	}
	return append(list, b)
}

// postmortemDefaultItem is one open action as the page loaded it.
type postmortemDefaultItem struct {
	File string `json:"file"`
	ID   string `json:"id"`
	Hash string `json:"hash"`
	// Since and Named are the confirm's, for its age cut and its counts.
	Since int64 `json:"since,omitempty"`
	Named bool  `json:"named,omitempty"`
}

func postmortemsDefaults(p *tracker.Project, prefix string, items []postmortem.Item, now time.Time) PostmortemsDefaults {
	d := PostmortemsDefaults{URL: prefix + "/postmortems/defaults", AfterURL: prefix + "/postmortems/default-after", Count: len(items), Max: postmortem.AfterMax}
	list := make([]postmortemDefaultItem, 0, len(items))
	for _, it := range items {
		di := postmortemDefaultItem{File: it.File, ID: it.ID, Hash: it.Hash(), Named: it.Fix.Underway()}
		if !it.Since.IsZero() {
			di.Since = it.Since.Unix()
		}
		if di.Named {
			d.Named++
		} else {
			d.Refused++
		}
		list = append(list, di)
	}
	if raw, err := json.Marshal(list); err == nil {
		d.Items = string(raw)
	}
	if mark, ok, err := retro.LastSweep(postmortemRetros(p)); err == nil && ok {
		d.Sweep = mark.In(now.Location()).Format("Mon 2 Jan, 15:04")
	}
	after, err := postmortem.LoadAfter(ciRootFor(p), p.Slug)
	if err != nil {
		d.AfterErr = err.Error()
	}
	d.After, d.AfterDays = after, postmortem.AfterProposed
	if after.On() {
		d.AfterDays = after.Days
		d.AfterSince = after.Since.In(now.Location()).Format("Mon 2 Jan, 15:04")
		d.AfterDue = len(after.Due(items, now))
	}
	return d
}

// postmortemDefaultSkip is one posted action left as it was.
type postmortemDefaultSkip struct {
	File string `json:"file"`
	ID   string `json:"id"`
	Why  string `json:"why"`
}

// postmortemDefaulted is what a default run did.
type postmortemDefaulted struct {
	OK      bool                    `json:"ok"`
	Tag     string                  `json:"tag"`
	Refused int                     `json:"refused"`
	Posts   int                     `json:"posts"`
	Skipped []postmortemDefaultSkip `json:"skipped"`
	// CommentErr is why an issue's trail line failed; the retros' lines
	// are the record.
	CommentErr string `json:"comment_error,omitempty"`
}

// handlePostmortemDefaults serves POST postmortems/defaults {items: [{file,
// id, hash}], words}.
func (s *Server) handlePostmortemDefaults(w http.ResponseWriter, r *http.Request, proj *tracker.Project) {
	if !s.fromOwner(r) {
		writeJSONStatus(w, http.StatusForbidden, map[string]string{"error": postmortemRefused})
		return
	}
	var body struct {
		Items []postmortemDefaultItem `json:"items"`
		Words string                  `json:"words"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Items) == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "nothing to answer: {items: [{file, id, hash}], words}"})
		return
	}
	now := time.Now()
	res := s.defaultPostmortems(proj, body.Items, tracker.OwnerAuthor, body.Words, postmortem.DefaultRunTag(now, false), now)
	log.Printf("postmortem: %s: the owner's defaults refused %d action(s) of %d post-mortem(s), skipped %d", proj.Slug, res.Refused, res.Posts, len(res.Skipped))
	writeJSONStatus(w, http.StatusOK, res)
}

// defaultPostmortems refuses each item by default when it is still in the
// queue, open, not fixed and says what it said; any other action stays as
// it is. A file is looked up in the queue, never used as a path.
func (s *Server) defaultPostmortems(proj *tracker.Project, items []postmortemDefaultItem, author, words, tag string, now time.Time) postmortemDefaulted {
	res := postmortemDefaulted{Tag: tag, Skipped: []postmortemDefaultSkip{}}
	queue, _ := openPostmortems(proj, now)
	open := map[string]postmortem.Item{}
	for _, it := range queue {
		open[it.Key()] = it
	}
	done := map[string][]string{}
	retros := map[string]string{}
	posts := map[string]bool{}
	for _, m := range items {
		id := strings.ToUpper(strings.TrimSpace(m.ID))
		it, ok := open[m.File+"#"+id]
		err := postmortem.ErrNotOpen
		if ok {
			_, err = postmortem.Default(it, m.Hash, author, words, tag, now)
		}
		if err != nil {
			res.Skipped = append(res.Skipped, postmortemDefaultSkip{File: m.File, ID: id, Why: err.Error()})
			continue
		}
		res.Refused++
		posts[it.Path] = true
		done[it.Issue] = append(done[it.Issue], it.ID)
		retros[it.Issue] = retroRef(proj, it.Path)
	}
	res.Posts = len(posts)
	res.OK = len(res.Skipped) == 0
	what, trail := "refused by default", map[string]any{}
	if author != tracker.OwnerAuthor {
		what = "refused by the timed default"
	}
	s.postmortemTrail(proj, done, retros, what, author, trail)
	if e, ok := trail["comment_error"].(string); ok {
		res.CommentErr = e
	}
	return res
}

// handlePostmortemDefaultAfter serves POST postmortems/default-after {days}.
func (s *Server) handlePostmortemDefaultAfter(w http.ResponseWriter, r *http.Request, proj *tracker.Project) {
	if !s.fromOwner(r) {
		writeJSONStatus(w, http.StatusForbidden, map[string]string{"error": postmortemRefused})
		return
	}
	var body struct {
		Days *int `json:"days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Days == nil || *body.Days < 0 || *body.Days > postmortem.AfterMax {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("days is 1 to %d, or 0 to turn it off", postmortem.AfterMax)})
		return
	}
	st, err := postmortem.SetAfter(ciRootFor(proj), proj.Slug, *body.Days, tracker.OwnerAuthor, time.Now())
	if err != nil {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("postmortem: %s: the owner set the timed default to %d day(s)", proj.Slug, st.Days)
	writeJSONStatus(w, http.StatusOK, st)
}

// postmortemDefaultsDone is the line after the click, from the reload's
// query; "" when there is none.
func postmortemDefaultsDone(refused, posts, skipped string) string {
	n, err := strconv.Atoi(refused)
	if err != nil || n < 0 {
		return ""
	}
	m, _ := strconv.Atoi(posts)
	k, _ := strconv.Atoi(skipped)
	line := fmt.Sprintf("Refused %s by default on %s ✓", plural(n, "action", "actions"), plural(max(m, 0), "post-mortem", "post-mortems"))
	if k > 0 {
		return line + fmt.Sprintf(" · %d skipped: changed, answered or fixed since the page loaded", k)
	}
	return line + " · 0 skipped"
}
