package directpost

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A week plan is the approved posts file a social draft writes: one item
// per "## " heading, each one post on one network at one time.
//
//	## 3. Instagram, 2026-12-02 18:00: Winter soups
//	- **Images:** `soup-1.png`, `soup-2.png`, `soup-3.png`   (or `soup-1.png` … `-3.png`)
//	- **Alt (slide 1):** "A pot of soup on a stove"
//	- **Alt (slide 2):** "…"
//	- **Link:** https://example.com/soups?utm_source=instagram
//	- **Title:** Winter soups                (Pinterest)
//	- **Board:** "Recipes"                   (Pinterest; else account: board)
//	```text
//	The post's text, exactly as approved.
//	```
//
// A bare image name is under images/ beside the plan; a path with a slash
// is from the project's root. The time is this machine's zone unless the
// heading names an offset (2026-12-02 18:00 +01:00).

// Item is one post of a week plan.
type Item struct {
	// Plan is the plan file; N the item's number in it.
	Plan    string
	N       int
	Network string // facebook, instagram or pinterest
	At      time.Time
	Topic   string
	// Images are the image files, resolved; Alts each one's alt text.
	Images []string
	Alts   []string
	Text   string
	Link   string
	Title  string
	Board  string
}

// Ref is how the item is named: plan.md#3.
func (it Item) Ref() string { return fmt.Sprintf("%s#%d", filepath.Base(it.Plan), it.N) }

// Carousel says the item has more than one image.
func (it Item) Carousel() bool { return len(it.Images) > 1 }

var (
	itemHead   = regexp.MustCompile(`^## (\d+)\. (Facebook|Instagram|Pinterest), (\d{4}-\d{2}-\d{2}) (\d{1,2}):(\d{2})(?: (Z|UTC|[+-]\d{2}:?\d{2}))?: (.+)$`)
	itemField  = regexp.MustCompile(`^\s*[-*]?\s*\*\*([^*:]+):\*\*\s*(.*)$`)
	slideAlt   = regexp.MustCompile(`(?i)^alt \(?slide (\d+)\)?$`)
	backticked = regexp.MustCompile("`([^`]+)`")
	fence      = regexp.MustCompile("(?m)^```")
	rangeEnd   = regexp.MustCompile(`^-(\d+)(\.\w+)$`)
	rangeStart = regexp.MustCompile(`^(.*-)(\d+)(\.\w+)$`)
	imageExt   = regexp.MustCompile(`(?i)\.(png|jpe?g)$`)
)

// ParsePlan reads every item of a week plan. root resolves image paths
// with a slash; loc is the zone of a time without an offset.
func ParsePlan(file, root string, loc *time.Location) ([]Item, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if loc == nil {
		loc = time.Local
	}
	var items []Item
	var cur *Item
	var body []string
	flush := func() error {
		if cur == nil {
			return nil
		}
		if err := fillItem(cur, body, file, root); err != nil {
			return err
		}
		items = append(items, *cur)
		cur, body = nil, nil
		return nil
	}
	inFence := false
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
		}
		if !inFence {
			if m := itemHead.FindStringSubmatch(line); m != nil {
				if err := flush(); err != nil {
					return nil, err
				}
				at, err := itemTime(m[3], m[4], m[5], m[6], loc)
				if err != nil {
					return nil, fmt.Errorf("%s: %q: %v", filepath.Base(file), line, err)
				}
				n, _ := strconv.Atoi(m[1])
				cur = &Item{Plan: file, N: n, Network: strings.ToLower(m[2]), At: at, Topic: strings.TrimSpace(m[7])}
				continue
			}
			if strings.HasPrefix(line, "## ") || strings.TrimSpace(line) == "---" {
				if err := flush(); err != nil {
					return nil, err
				}
				continue
			}
		}
		if cur != nil {
			body = append(body, line)
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return items, nil
}

// FindItem is item n of the plan.
func FindItem(items []Item, n int) (Item, error) {
	var nums []string
	for _, it := range items {
		if it.N == n {
			return it, nil
		}
		nums = append(nums, strconv.Itoa(it.N))
	}
	if len(nums) == 0 {
		return Item{}, fmt.Errorf("the plan has no items (a heading is \"## <n>. <Facebook|Instagram|Pinterest>, <YYYY-MM-DD HH:MM>: <topic>\")")
	}
	return Item{}, fmt.Errorf("the plan has no item %d (it has %s)", n, strings.Join(nums, ", "))
}

// ParseItemRef splits plan.md#3 into the file and the number.
func ParseItemRef(ref string) (string, int, error) {
	file, num, ok := strings.Cut(ref, "#")
	n, err := strconv.Atoi(num)
	if !ok || file == "" || err != nil || n < 1 {
		return "", 0, fmt.Errorf("--item %q: want <plan.md>#<n>, the item's number from its heading", ref)
	}
	return file, n, nil
}

func itemTime(day, hh, mm, zone string, loc *time.Location) (time.Time, error) {
	if len(hh) == 1 {
		hh = "0" + hh
	}
	s := day + " " + hh + ":" + mm
	switch zone {
	case "":
		return time.ParseInLocation("2006-01-02 15:04", s, loc)
	case "Z", "UTC":
		return time.ParseInLocation("2006-01-02 15:04", s, time.UTC)
	}
	if !strings.Contains(zone, ":") {
		zone = zone[:3] + ":" + zone[3:]
	}
	return time.Parse("2006-01-02 15:04 -07:00", s+" "+zone)
}

func fillItem(it *Item, body []string, file, root string) error {
	alts := map[int]string{}
	firstAlt := ""
	var names []string
	text := strings.Join(body, "\n")
	for _, line := range body {
		m := itemField.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key, val := strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
		switch k := strings.ToLower(key); {
		case k == "images" || k == "image":
			names = imageNames(val)
		case k == "alt":
			firstAlt = unquote(val)
		case slideAlt.MatchString(key):
			n, _ := strconv.Atoi(slideAlt.FindStringSubmatch(key)[1])
			alts[n] = unquote(val)
		case k == "link":
			it.Link = firstURL(val)
		case k == "title":
			it.Title = unquote(val)
		case k == "board":
			it.Board = unquote(val)
		}
	}
	it.Text = firstFence(text)
	dir := filepath.Join(filepath.Dir(file), "images")
	for i, n := range names {
		it.Images = append(it.Images, imagePath(dir, root, n))
		alt := alts[i+1]
		if i == 0 && alt == "" {
			alt = firstAlt
		}
		it.Alts = append(it.Alts, alt)
	}
	return nil
}

// imageNames are the backticked image files of an Images: line;
// `a-1.png` … `-5.png` is a range.
func imageNames(line string) []string {
	var names []string
	for _, m := range backticked.FindAllStringSubmatch(line, -1) {
		names = append(names, strings.TrimSpace(m[1]))
	}
	if len(names) == 2 {
		if e := rangeEnd.FindStringSubmatch(names[1]); e != nil {
			if s := rangeStart.FindStringSubmatch(names[0]); s != nil && s[3] == e[2] {
				from, _ := strconv.Atoi(s[2])
				to, _ := strconv.Atoi(e[1])
				if to >= from && to-from < 50 {
					var out []string
					for i := from; i <= to; i++ {
						out = append(out, s[1]+strconv.Itoa(i)+s[3])
					}
					return out
				}
			}
		}
	}
	return names
}

func imagePath(dir, root, name string) string {
	switch {
	case filepath.IsAbs(name):
		return name
	case strings.HasPrefix(name, "~/"):
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, name[2:])
		}
	case strings.Contains(name, "/"):
		return filepath.Join(root, name)
	}
	return filepath.Join(dir, name)
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	for _, q := range [][2]string{{`"`, `"`}, {"“", "”"}, {"„", "”"}, {"`", "`"}, {"'", "'"}} {
		if strings.HasPrefix(s, q[0]) && strings.HasSuffix(s, q[1]) && len(s) >= len(q[0])+len(q[1]) {
			return strings.TrimSpace(s[len(q[0]) : len(s)-len(q[1])])
		}
	}
	return s
}

func firstURL(s string) string {
	if m := backticked.FindStringSubmatch(s); m != nil && strings.HasPrefix(m[1], "http") {
		return m[1]
	}
	for _, f := range strings.Fields(s) {
		f = strings.Trim(f, "<>()[]")
		if strings.HasPrefix(f, "https://") || strings.HasPrefix(f, "http://") {
			return f
		}
	}
	return ""
}

func firstFence(s string) string {
	locs := fence.FindAllStringIndex(s, 2)
	if len(locs) < 2 {
		return ""
	}
	start := locs[0][1]
	if nl := strings.IndexByte(s[start:], '\n'); nl >= 0 {
		start += nl + 1
	}
	if start > locs[1][0] {
		return ""
	}
	return strings.TrimSpace(s[start:locs[1][0]])
}

// Limits on an image post.
const (
	InstagramCarouselMax = 10
	PinterestCarouselMax = 5
	PinterestCarouselMin = 2
	PinterestAltMax      = 500
)

// ItemProblems is what would hold item it on platform before any call:
// the images, their alt text, the text's limits, the fields it needs.
// notes are things to look at that don't hold it.
func ItemProblems(platform string, it Item, account map[string]string) (holds, notes []string) {
	net := Network(platform)
	if it.Network != net {
		holds = append(holds, fmt.Sprintf("item %d is for %s; this connector publishes to %s", it.N, it.Network, net))
	}
	if len(it.Images) == 0 && net != Facebook {
		holds = append(holds, "no image (- **Images:** `<file>`): "+net+" posts need one")
	}
	for i, f := range it.Images {
		name := filepath.Base(f)
		if !imageExt.MatchString(f) {
			holds = append(holds, fmt.Sprintf("%s is not a .png or .jpg", name))
		} else if st, err := os.Stat(f); err != nil || st.IsDir() {
			holds = append(holds, fmt.Sprintf("no image file %s", f))
		}
		if strings.TrimSpace(it.Alts[i]) == "" {
			if it.Carousel() {
				holds = append(holds, fmt.Sprintf("slide %d (%s) has no alt text: add - **Alt (slide %d):** \"…\"", i+1, name, i+1))
			} else {
				holds = append(holds, "the image has no alt text: add - **Alt:** \"…\"")
			}
		}
	}
	if strings.TrimSpace(it.Text) == "" {
		holds = append(holds, "no text: the post's text goes in a ``` block under its heading")
	}
	n := utf8.RuneCountInString(it.Text)
	switch net {
	case Instagram:
		if n > InstagramCaptionMax {
			holds = append(holds, fmt.Sprintf("the text has %d characters (Instagram: at most %d)", n, InstagramCaptionMax))
		}
		if h := len(hashtag.FindAllString(it.Text, -1)); h > InstagramHashtagsMax {
			holds = append(holds, fmt.Sprintf("the text has %d hashtags (Instagram: at most %d)", h, InstagramHashtagsMax))
		}
		if len(it.Images) > InstagramCarouselMax {
			holds = append(holds, fmt.Sprintf("%d slides (Instagram: at most %d in a carousel)", len(it.Images), InstagramCarouselMax))
		}
	case Pinterest:
		t := utf8.RuneCountInString(it.Title)
		switch {
		case t == 0:
			holds = append(holds, "no pin title (- **Title:** …)")
		case t > PinterestTitleMax:
			holds = append(holds, fmt.Sprintf("the title has %d characters (Pinterest: at most %d)", t, PinterestTitleMax))
		}
		if n > PinterestDescMax {
			holds = append(holds, fmt.Sprintf("the text has %d characters (Pinterest's description: at most %d)", n, PinterestDescMax))
		}
		for i, a := range it.Alts {
			if utf8.RuneCountInString(a) > PinterestAltMax {
				holds = append(holds, fmt.Sprintf("slide %d's alt text is over %d characters (Pinterest)", i+1, PinterestAltMax))
			}
		}
		if len(it.Images) > PinterestCarouselMax {
			holds = append(holds, fmt.Sprintf("%d images (Pinterest: at most %d in a carousel pin)", len(it.Images), PinterestCarouselMax))
		}
		if it.Board == "" && strings.TrimSpace(account[AccountBoard]) == "" {
			holds = append(holds, "no board (- **Board:** \"…\", or account: board: in the connector)")
		}
		if it.Carousel() {
			notes = append(notes, "Pinterest takes one alt text per pin: slide 1's goes with it")
		}
	}
	if it.Link != "" && !strings.Contains(it.Link, "utm_source=") {
		notes = append(notes, "the link has no utm_source: its visits won't show as from "+net)
	}
	return holds, notes
}

// Timing is how a send treats the item's time.
type Timing struct {
	// Now sends before the item's time; LateOK more than a day after it;
	// Schedule has Facebook publish it at its time.
	Now, LateOK, Schedule bool
}

// How early and late a send may be, and Facebook's schedule window.
const (
	SendEarly       = 30 * time.Minute
	SendLate        = 24 * time.Hour
	ScheduleMinimum = 10 * time.Minute
	ScheduleMaximum = 30 * 24 * time.Hour
)

// TimeHolds is why it can't go out at now with t.
func TimeHolds(platform string, it Item, now time.Time, t Timing) []string {
	ahead := it.At.Sub(now)
	at := it.At.Format("2006-01-02 15:04 MST")
	if t.Schedule {
		if Network(platform) != Facebook {
			return []string{"--schedule is Facebook's only: Instagram's and Pinterest's APIs don't schedule, so send at the item's time"}
		}
		if ahead < ScheduleMinimum || ahead > ScheduleMaximum {
			return []string{fmt.Sprintf("Facebook schedules from 10 minutes to 30 days ahead; the item is at %s", at)}
		}
		return nil
	}
	switch {
	case t.Now:
		return nil
	case ahead > SendEarly:
		return []string{fmt.Sprintf("too early: the item is at %s (--now sends at once; Facebook can --schedule it)", at)}
	case -ahead > SendLate && !t.LateOK:
		return []string{fmt.Sprintf("more than a day late: the item was at %s (--late-ok if the owner still wants it)", at)}
	}
	return nil
}

// ItemHash keys the item in the published log: its network, text, alt
// texts and the images' bytes, so the same post is never sent twice and
// a changed one is a new post.
func ItemHash(it Item) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00", it.Network, it.Text, it.Title, it.Link)
	for i, f := range it.Images {
		sum, err := FileHash(f)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%s\x00", sum, it.Alts[i])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
