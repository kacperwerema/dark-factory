package directpost

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Stand-in ids: never a real page, account or board.
const (
	fakePage  = "1000000000000001"
	fakeIG    = "1700000000000002"
	fakeAppID = "fake-app-id-123"
	fakeAppSc = "fake-app-secret-1234567890"
)

// writePNG writes a small PNG with transparency, so the JPEG conversion
// has something to flatten.
func writePNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for x := 0; x < 8; x++ {
		img.Set(x, x, color.NRGBA{R: 200, A: 128})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// carouselPlan writes a week plan with one three-slide carousel item per
// network, each slide's image under images/ beside it.
func carouselPlan(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for i := 1; i <= 3; i++ {
		writePNG(t, filepath.Join(dir, "images", "soup-"+itoa(i)+".png"))
	}
	body := "# Week 49\n\n"
	for n, net := range []string{"Facebook", "Instagram", "Pinterest"} {
		body += "## " + itoa(n+1) + ". " + net + ", 2026-12-02 18:00 +01:00: Winter soups\n" +
			"- **Images:** `soup-1.png` … `-3.png`\n" +
			"- **Alt (slide 1):** \"A pot of soup on a stove\"\n" +
			"- **Alt (slide 2):** \"Chopped leeks on a board\"\n" +
			"- **Alt (slide 3):** \"A bowl of soup with bread\"\n" +
			"- **Link:** https://example.com/soups?utm_source=" + strings.ToLower(net) + "\n" +
			"- **Title:** Three winter soups\n" +
			"- **Board:** \"Recipes\"\n\n" +
			"```text\nThree soups for a cold week. #soup\n```\n\n"
	}
	p := filepath.Join(dir, "posts.md")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// recorder keeps each Progress line, to show no token reached one.
type recorder struct {
	mu    sync.Mutex
	lines []string
}

func (r *recorder) add(s string) { r.mu.Lock(); r.lines = append(r.lines, s); r.mu.Unlock() }

func mustItem(t *testing.T, plan string, n int) Item {
	t.Helper()
	items, err := ParsePlan(plan, filepath.Dir(plan), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	it, err := FindItem(items, n)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func multipartFields(t *testing.T, r *http.Request) (map[string]string, []byte, string) {
	t.Helper()
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		t.Fatalf("not multipart: %v", err)
	}
	fields := map[string]string{}
	for k, v := range r.MultipartForm.Value {
		fields[k] = v[0]
	}
	fh := r.MultipartForm.File["source"]
	if len(fh) != 1 {
		t.Fatalf("no source file part: %v", r.MultipartForm.File)
	}
	f, _ := fh[0].Open()
	data, _ := io.ReadAll(f)
	return fields, data, fh[0].Filename
}

func TestSocialPostConnectorsPublishACarousel(t *testing.T) {
	plan := carouselPlan(t)
	wantAlts := []string{"A pot of soup on a stove", "Chopped leeks on a board", "A bowl of soup with bread"}
	secrets := map[string]string{MetaPageToken: fakePageToken, PinterestToken: fakePin}

	t.Run("facebook", func(t *testing.T) {
		s := newStand(t)
		var alts []string
		n := 0
		s.on("POST /v24.0/"+fakePage+"/photos", func(w http.ResponseWriter, r *http.Request) {
			f, data, name := multipartFields(t, r)
			if f["published"] != "false" || f["temporary"] != "true" {
				t.Errorf("a carousel's photo must go up unpublished: %v", f)
			}
			if !bytes.HasPrefix(data, []byte("\x89PNG")) || !strings.HasSuffix(name, ".png") {
				t.Errorf("facebook takes the PNG as it is, got %q", name)
			}
			alts = append(alts, f["alt_text_custom"])
			n++
			reply(w, 200, map[string]string{"id": "photo-" + itoa(n)})
		})
		s.on("POST /v24.0/"+fakePage+"/feed", func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			if r.Form.Get("message") != "Three soups for a cold week. #soup" {
				t.Errorf("message = %q", r.Form.Get("message"))
			}
			for i := 0; i < 3; i++ {
				want := `{"media_fbid":"photo-` + itoa(i+1) + `"}`
				if got := r.Form.Get("attached_media[" + itoa(i) + "]"); got != want {
					t.Errorf("attached_media[%d] = %q, want %q", i, got, want)
				}
			}
			reply(w, 200, map[string]string{"id": fakePage + "_42"})
		})
		s.on("GET /v24.0/"+fakePage+"_42", func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, map[string]string{"permalink_url": "https://www.facebook.com/stand/posts/42"})
		})
		c := client(s, Facebook, secrets, map[string]string{AccountPageID: fakePage})
		rec := &recorder{}
		c.Progress = rec.add
		res, err := c.PublishItem(context.Background(), mustItem(t, plan, 1), false)
		if err != nil {
			t.Fatal(err)
		}
		if res.ID != fakePage+"_42" || res.URL != "https://www.facebook.com/stand/posts/42" {
			t.Errorf("result = %+v", res)
		}
		if strings.Join(alts, "|") != strings.Join(wantAlts, "|") {
			t.Errorf("alts on the wire = %q, want %q", alts, wantAlts)
		}
		noToken(t, rec.lines, fakePageToken)
	})

	t.Run("instagram", func(t *testing.T) {
		s := newStand(t)
		s.on("GET /v24.0/"+fakeIG+"/content_publishing_limit", func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, map[string]any{"data": []any{map[string]any{"quota_usage": 3, "config": map[string]any{"quota_total": 100}}}})
		})
		photos := 0
		s.on("POST /v24.0/"+fakePage+"/photos", func(w http.ResponseWriter, r *http.Request) {
			f, data, name := multipartFields(t, r)
			if f["published"] != "false" {
				t.Errorf("instagram's image must go up as an unpublished page photo: %v", f)
			}
			if !bytes.HasPrefix(data, []byte{0xFF, 0xD8}) || !strings.HasSuffix(name, ".jpg") {
				t.Errorf("instagram needs a JPEG: got %q starting %x", name, data[:4])
			}
			photos++
			reply(w, 200, map[string]string{"id": "photo-" + itoa(photos)})
		})
		for i := 1; i <= 3; i++ {
			id := "photo-" + itoa(i)
			s.on("GET /v24.0/"+id, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("fields") != "images" {
					t.Errorf("fields = %q", r.URL.Query().Get("fields"))
				}
				reply(w, 200, map[string]any{"images": []any{
					map[string]any{"source": "https://cdn.stand/small-" + id + ".jpg", "width": 320},
					map[string]any{"source": "https://cdn.stand/" + id + ".jpg", "width": 1080},
				}})
			})
		}
		var children []string
		var carousel url.Values
		s.on("POST /v24.0/"+fakeIG+"/media", func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			if r.Form.Get("media_type") == "CAROUSEL" {
				carousel = r.Form
				reply(w, 200, map[string]string{"id": "box-carousel"})
				return
			}
			i := len(children)
			if r.Form.Get("is_carousel_item") != "true" || r.Form.Get("caption") != "" {
				t.Errorf("slide %d: a carousel item, no caption: %v", i+1, r.Form)
			}
			if got := r.Form.Get("image_url"); got != "https://cdn.stand/photo-"+itoa(i+1)+".jpg" {
				t.Errorf("slide %d: image_url = %q, want the widest", i+1, got)
			}
			if got := r.Form.Get("alt_text"); got != wantAlts[i] {
				t.Errorf("slide %d: alt_text = %q", i+1, got)
			}
			id := "box-" + itoa(i+1)
			children = append(children, id)
			reply(w, 200, map[string]string{"id": id})
		})
		for _, id := range []string{"box-1", "box-2", "box-3", "box-carousel"} {
			s.on("GET /v24.0/"+id, func(w http.ResponseWriter, r *http.Request) {
				reply(w, 200, map[string]string{"status_code": "FINISHED"})
			})
		}
		s.on("POST /v24.0/"+fakeIG+"/media_publish", func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			if r.Form.Get("creation_id") != "box-carousel" {
				t.Errorf("publishes %q, want the carousel container", r.Form.Get("creation_id"))
			}
			reply(w, 200, map[string]string{"id": "ig-media-9"})
		})
		s.on("GET /v24.0/ig-media-9", func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, map[string]string{"permalink": "https://www.instagram.com/p/stand9/"})
		})
		c := client(s, Instagram, secrets, map[string]string{AccountIGUserID: fakeIG, AccountPageID: fakePage})
		rec := &recorder{}
		c.Progress = rec.add
		res, err := c.PublishItem(context.Background(), mustItem(t, plan, 2), false)
		if err != nil {
			t.Fatal(err)
		}
		if res.ID != "ig-media-9" || res.URL != "https://www.instagram.com/p/stand9/" {
			t.Errorf("result = %+v", res)
		}
		if carousel.Get("children") != "box-1,box-2,box-3" || carousel.Get("caption") != "Three soups for a cold week. #soup" {
			t.Errorf("carousel container = %v", carousel)
		}
		noToken(t, rec.lines, fakePageToken)
	})

	t.Run("pinterest", func(t *testing.T) {
		s := newStand(t)
		s.on("GET /v5/boards", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+fakePin {
				t.Errorf("no bearer token")
			}
			reply(w, 200, map[string]any{"items": []any{map[string]string{"id": "b-1", "name": "Ideas"}, map[string]string{"id": "b-2", "name": "Recipes"}}})
		})
		s.on("POST /v5/pins", func(w http.ResponseWriter, r *http.Request) {
			var pin struct {
				BoardID     string `json:"board_id"`
				Title       string `json:"title"`
				Description string `json:"description"`
				Link        string `json:"link"`
				AltText     string `json:"alt_text"`
				Media       struct {
					Type  string `json:"source_type"`
					Items []struct {
						ContentType string `json:"content_type"`
						Data        string `json:"data"`
					} `json:"items"`
				} `json:"media_source"`
			}
			if err := json.NewDecoder(r.Body).Decode(&pin); err != nil {
				t.Fatal(err)
			}
			if pin.BoardID != "b-2" || pin.Title != "Three winter soups" || pin.AltText != wantAlts[0] || !strings.Contains(pin.Link, "utm_source=pinterest") {
				t.Errorf("pin = %+v", pin)
			}
			if pin.Media.Type != "multiple_image_base64" || len(pin.Media.Items) != 3 {
				t.Fatalf("a carousel pin of 3, got %s with %d", pin.Media.Type, len(pin.Media.Items))
			}
			for i, it := range pin.Media.Items {
				data, _ := base64.StdEncoding.DecodeString(it.Data)
				if it.ContentType != "image/png" || !bytes.HasPrefix(data, []byte("\x89PNG")) {
					t.Errorf("item %d: %s", i+1, it.ContentType)
				}
			}
			reply(w, 201, map[string]string{"id": "pin-77"})
		})
		c := client(s, Pinterest, secrets, nil)
		rec := &recorder{}
		c.Progress = rec.add
		res, err := c.PublishItem(context.Background(), mustItem(t, plan, 3), false)
		if err != nil {
			t.Fatal(err)
		}
		if res.ID != "pin-77" || res.URL != "https://www.pinterest.com/pin/pin-77/" {
			t.Errorf("result = %+v", res)
		}
		noToken(t, rec.lines, fakePin)
	})
}

func noToken(t *testing.T, lines []string, token string) {
	t.Helper()
	if len(lines) == 0 {
		t.Errorf("no progress lines")
	}
	for _, l := range lines {
		if strings.Contains(l, token) {
			t.Errorf("a progress line holds the token: %q", l)
		}
	}
}

func TestFacebookOneImagePostAndSchedule(t *testing.T) {
	plan := carouselPlan(t)
	it := mustItem(t, plan, 1)
	it.Images, it.Alts = it.Images[:1], it.Alts[:1]
	s := newStand(t)
	s.on("POST /v24.0/"+fakePage+"/photos", func(w http.ResponseWriter, r *http.Request) {
		f, _, _ := multipartFields(t, r)
		if f["message"] == "" || f["alt_text_custom"] != "A pot of soup on a stove" || f["published"] != "" {
			t.Errorf("one image goes up published with its message: %v", f)
		}
		reply(w, 200, map[string]string{"id": "photo-1", "post_id": fakePage + "_7"})
	})
	s.on("GET /v24.0/"+fakePage+"_7", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]string{"permalink_url": "/stand/posts/7"})
	})
	c := client(s, FacebookReels, map[string]string{MetaPageToken: fakePageToken}, map[string]string{AccountPageID: fakePage})
	res, err := c.PublishItem(context.Background(), it, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.URL != "https://www.facebook.com/stand/posts/7" {
		t.Errorf("url = %q", res.URL)
	}

	// Scheduled: the photo goes up unpublished and the feed post carries the time.
	s.on("POST /v24.0/"+fakePage+"/photos", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]string{"id": "photo-2"})
	})
	s.on("POST /v24.0/"+fakePage+"/feed", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("published") != "false" || r.Form.Get("scheduled_publish_time") != itoa(int(it.At.Unix())) {
			t.Errorf("schedule = %v", r.Form)
		}
		reply(w, 200, map[string]string{"id": fakePage + "_8"})
	})
	s.on("GET /v24.0/"+fakePage+"_8", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]string{"permalink_url": "https://www.facebook.com/stand/posts/8"})
	})
	res, err = c.PublishItem(context.Background(), it, true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Scheduled.Equal(it.At) {
		t.Errorf("scheduled = %v, want %v", res.Scheduled, it.At)
	}
}

func TestPostErrorIsRedacted(t *testing.T) {
	plan := carouselPlan(t)
	s := newStand(t)
	s.on("GET /v5/boards", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"items": []any{map[string]string{"id": "b-2", "name": "Recipes"}}})
	})
	s.on("POST /v5/pins", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 401, map[string]any{"code": 2, "message": "token " + fakePin + " is not valid"})
	})
	c := client(s, Pinterest, map[string]string{PinterestToken: fakePin}, nil)
	_, err := c.PublishItem(context.Background(), mustItem(t, plan, 3), false)
	if err == nil || strings.Contains(err.Error(), fakePin) || !strings.Contains(err.Error(), "***") {
		t.Fatalf("err = %v", err)
	}
}

func TestParsePlanItems(t *testing.T) {
	dir := t.TempDir()
	plan := filepath.Join(dir, "plan.md")
	body := "## 1. Instagram, 2026-12-02 9:05: One\n- **Images:** `a.png`\n- **Alt:** “Only one”\n```\nHello\n```\n" +
		"## Notes\nnot an item\n" +
		"## 2. Pinterest, 2026-12-03 10:00 Z: Two\n- **Images:** `media/x.jpg`, `/abs/y.jpg`\n- **Alt slide 2:** 'Second'\n- **Link:** <https://example.com/a>\n```text\nPin text\n## 9. Facebook, 2026-12-03 10:00: inside a fence\n```\n"
	if err := os.WriteFile(plan, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	warsaw := time.FixedZone("W", 3600)
	items, err := ParsePlan(plan, "/root", warsaw)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2 (a heading inside a fence is text)", len(items))
	}
	a, b := items[0], items[1]
	if a.N != 1 || a.Network != Instagram || !a.At.Equal(time.Date(2026, 12, 2, 8, 5, 0, 0, time.UTC)) || a.Text != "Hello" || a.Alts[0] != "Only one" {
		t.Errorf("item 1 = %+v", a)
	}
	if a.Images[0] != filepath.Join(dir, "images", "a.png") {
		t.Errorf("a bare name is under images/: %q", a.Images[0])
	}
	if b.Images[0] != "/root/media/x.jpg" || b.Images[1] != "/abs/y.jpg" {
		t.Errorf("paths = %q", b.Images)
	}
	if b.Alts[0] != "" || b.Alts[1] != "Second" || b.Link != "https://example.com/a" || !b.At.Equal(time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("item 2 = %+v", b)
	}
	if !strings.Contains(b.Text, "inside a fence") {
		t.Errorf("text = %q", b.Text)
	}
	if _, err := FindItem(items, 5); err == nil || !strings.Contains(err.Error(), "1, 2") {
		t.Errorf("FindItem(5) = %v", err)
	}
	if f, n, err := ParseItemRef("posts.md#3"); err != nil || f != "posts.md" || n != 3 {
		t.Errorf("ParseItemRef = %q %d %v", f, n, err)
	}
	if _, _, err := ParseItemRef("posts.md"); err == nil {
		t.Error("a ref without #n is refused")
	}
}

func TestItemHoldsBeforeAnyCall(t *testing.T) {
	plan := carouselPlan(t)
	it := mustItem(t, plan, 2)
	it.Alts[1] = ""
	it.Link = "https://example.com/soups"
	holds, notes := ItemProblems(Instagram, it, nil)
	if !hasLine(holds, "slide 2 (soup-2.png) has no alt text") {
		t.Errorf("holds = %q", holds)
	}
	if !hasLine(notes, "no utm_source") {
		t.Errorf("notes = %q", notes)
	}
	if holds, _ := ItemProblems(Pinterest, it, nil); !hasLine(holds, "item 2 is for instagram; this connector publishes to pinterest") {
		t.Errorf("wrong network: %q", holds)
	}
	pin := mustItem(t, plan, 3)
	pin.Title, pin.Board = "", ""
	if holds, _ := ItemProblems(Pinterest, pin, nil); !hasLine(holds, "no pin title") || !hasLine(holds, "no board") {
		t.Errorf("pinterest holds = %q", holds)
	}
	// A hold stops PublishItem before any call: the client has no host.
	c := &Client{Platform: Instagram, HTTP: &http.Client{Transport: loopbackOnly{}}}
	if _, err := c.PublishItem(context.Background(), it, false); err == nil || !strings.Contains(err.Error(), "not sent") {
		t.Errorf("err = %v", err)
	}
}

func TestItemTimeHolds(t *testing.T) {
	at := time.Date(2026, 12, 2, 18, 0, 0, 0, time.UTC)
	it := Item{At: at, Network: Facebook}
	cases := []struct {
		platform string
		now      time.Time
		t        Timing
		want     string
	}{
		{Instagram, at.Add(-2 * time.Hour), Timing{}, "too early"},
		{Instagram, at.Add(-2 * time.Hour), Timing{Now: true}, ""},
		{Instagram, at.Add(-20 * time.Minute), Timing{}, ""},
		{Instagram, at.Add(30 * time.Hour), Timing{}, "more than a day late"},
		{Instagram, at.Add(30 * time.Hour), Timing{LateOK: true}, ""},
		{Instagram, at.Add(-2 * time.Hour), Timing{Schedule: true}, "Facebook's only"},
		{Facebook, at.Add(-2 * time.Hour), Timing{Schedule: true}, ""},
		{Facebook, at.Add(-5 * time.Minute), Timing{Schedule: true}, "10 minutes to 30 days"},
	}
	for _, c := range cases {
		got := strings.Join(TimeHolds(c.platform, it, c.now, c.t), "; ")
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s %v %+v: %q, want %q", c.platform, c.now.Sub(at), c.t, got, c.want)
		}
	}
}

func TestItemHashChangesWithTheItem(t *testing.T) {
	plan := carouselPlan(t)
	it := mustItem(t, plan, 2)
	a, err := ItemHash(it)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := ItemHash(it)
	it.Alts[2] = "another alt"
	c, _ := ItemHash(it)
	if a != b || a == c {
		t.Errorf("hash: same item %v, changed alt %v", a == b, a != c)
	}
}

func TestPinterestLoginStoresTokens(t *testing.T) {
	s := newStand(t)
	s.on("POST /v5/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		user, pass, ok := r.BasicAuth()
		if !ok || user != fakeAppID || pass != fakeAppSc {
			t.Errorf("the app's id and secret go in a Basic header")
		}
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "code-1" || !strings.HasPrefix(r.Form.Get("redirect_uri"), "http://localhost:") {
			t.Errorf("exchange form = %v", r.Form)
		}
		reply(w, 200, map[string]any{"access_token": "fresh-access-1234567", "refresh_token": "fresh-refresh-1234567", "expires_in": 2592000, "scope": "boards:read,pins:read,pins:write,user_accounts:read"})
	})
	c := client(s, Pinterest, map[string]string{PinterestAppID: fakeAppID, PinterestAppSecret: fakeAppSc}, nil)
	c.Now = func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cb := "http://" + ln.Addr().String() + "/callback"
	shown := make(chan string, 1)
	go func() {
		consent := <-shown
		u, _ := url.Parse(consent)
		q := u.Query()
		if q.Get("client_id") != fakeAppID || !strings.Contains(q.Get("scope"), "pins:write") {
			t.Errorf("consent = %s", consent)
		}
		hc := &http.Client{Transport: loopbackOnly{}}
		res, err := hc.Get(cb + "?code=code-1&state=" + url.QueryEscape(q.Get("state")))
		if err != nil {
			t.Error(err)
			return
		}
		res.Body.Close()
	}()
	got, err := c.PinterestLogin(context.Background(), Login{Listener: ln, Show: func(u string) { shown <- u }, Wait: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if got.Fresh[PinterestToken] != "fresh-access-1234567" || got.Fresh[PinterestRefreshTok] != "fresh-refresh-1234567" {
		t.Errorf("fresh = %v", got.Fresh)
	}
	if strings.Join(got.Missing, ",") != "boards:write" {
		t.Errorf("missing = %v", got.Missing)
	}
	if c.Redact("x fresh-access-1234567 y") != "x *** y" {
		t.Errorf("the new token is redacted from here on")
	}
}

func TestPinterestLoginRefusesAWrongState(t *testing.T) {
	c := &Client{Platform: Pinterest, Secrets: map[string]string{PinterestAppID: fakeAppID, PinterestAppSecret: fakeAppSc}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cb := "http://" + ln.Addr().String() + "/callback"
	_, err = c.PinterestLogin(context.Background(), Login{Listener: ln, Wait: 10 * time.Second, Show: func(string) {
		go func() {
			res, err := (&http.Client{Transport: loopbackOnly{}}).Get(cb + "?code=x&state=not-it")
			if err == nil {
				res.Body.Close()
			}
		}()
	}})
	if err == nil || !strings.Contains(err.Error(), "state") {
		t.Fatalf("err = %v", err)
	}
}

func hasLine(lines []string, sub string) bool {
	for _, l := range lines {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}
