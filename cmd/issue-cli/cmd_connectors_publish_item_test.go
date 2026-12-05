package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/directpost"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Stand-in Pinterest values: never real keys.
const (
	fakePinToken  = "fake-pinterest-token-77aa"
	fakePinAppID  = "fake-pin-app-1"
	fakePinSecret = "fake-pin-app-secret-88bb"
)

// pinStandIn answers Pinterest's board and pin calls and the OAuth code
// exchange.
type pinStandIn struct {
	*httptest.Server
	mu   sync.Mutex
	pins int
}

func newPinStandIn(t *testing.T) *pinStandIn {
	s := &pinStandIn{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v5/oauth/token":
			_ = r.ParseForm()
			if u, p, _ := r.BasicAuth(); u != fakePinAppID || p != fakePinSecret || r.Form.Get("code") != "the-code" {
				w.WriteHeader(401)
				json.NewEncoder(w).Encode(map[string]any{"code": 1, "message": "bad client"})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "new-pin-access-123456", "refresh_token": "new-pin-refresh-123456", "expires_in": 86400 * 30, "scope": "user_accounts:read,boards:read,boards:write,pins:read,pins:write"})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+fakePinToken {
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]any{"code": 2, "message": "Authentication failed for " + r.Header.Get("Authorization")})
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v5/boards":
			json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]string{"id": "b-9", "name": "Recipes"}}})
		case "POST /v5/pins":
			s.mu.Lock()
			s.pins++
			s.mu.Unlock()
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(map[string]string{"id": "pin-5"})
		default:
			w.WriteHeader(404)
			json.NewEncoder(w).Encode(map[string]any{"code": 3, "message": "unknown " + r.URL.Path})
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// itemFixture is publishFixture's Marketing with a Pinterest publisher
// too, and a week plan with a carousel for Pinterest (item 1) and one for
// Instagram (item 2).
func itemFixture(t *testing.T) (root string, pin *pinStandIn, plan string) {
	t.Helper()
	root, _, _, _ = publishFixture(t)
	pin = newPinStandIn(t)
	cfg := os.Getenv("ISSUE_VIEWER_CONFIG")
	b, _ := os.ReadFile(cfg)
	mustWrite(t, cfg, string(b)+`          - name: pinterest
            kind: tool
            publish: pinterest
            url: `+pin.URL+`
            secrets:
              PINTEREST_ACCESS_TOKEN: keychain:test-pinterest-token
              PINTEREST_REFRESH_TOKEN: keychain:test-pinterest-refresh
              PINTEREST_APP_ID: env:ACME_PIN_APP
              PINTEREST_APP_SECRET: env:ACME_PIN_SECRET
            optional: [PINTEREST_REFRESH_TOKEN, PINTEREST_APP_ID, PINTEREST_APP_SECRET]
            account: {board: "Recipes"}
            sends: true
            needs_approved_output: true
`)
	t.Setenv("ACME_PIN_APP", fakePinAppID)
	t.Setenv("ACME_PIN_SECRET", fakePinSecret)
	oldValue := tracker.SecretValue
	tracker.SecretValue = func(ref tracker.SecretRef) (string, bool) {
		if ref.String() == "keychain:test-pinterest-token" {
			return fakePinToken, true
		}
		return oldValue(ref)
	}
	t.Cleanup(func() { tracker.SecretValue = oldValue })

	dir := filepath.Join(root, "posts")
	if err := os.MkdirAll(filepath.Join(dir, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		var buf bytes.Buffer
		_ = png.Encode(&buf, image.NewGray(image.Rect(0, 0, 4, 4)))
		mustWrite(t, filepath.Join(dir, "images", fmt.Sprintf("tip-%d.png", i)), buf.String())
	}
	at := time.Now().Add(-5 * time.Minute).Format("2006-01-02 15:04")
	item := func(n int, net string) string {
		return fmt.Sprintf("## %d. %s, %s: Two tips\n- **Images:** `tip-1.png`, `tip-2.png`\n- **Alt (slide 1):** \"First tip\"\n- **Alt (slide 2):** \"Second tip\"\n- **Title:** Two tips\n- **Link:** https://example.com/tips?utm_source=%s\n\n```text\nTwo tips for the week.\n```\n\n", n, net, at, strings.ToLower(net))
	}
	plan = filepath.Join(dir, "posts.md")
	mustWrite(t, plan, "# Week plan\n\n"+item(1, "Pinterest")+item(2, "Instagram"))
	return root, pin, plan
}

// TestDirectPublishItemThroughTheCLI: publish --item dry-runs a carousel
// with its slides and holds, refuses --send before the stamp, publishes
// for the owner, logs it by the item's hash and never twice, and refuses
// an item for another network.
func TestDirectPublishItemThroughTheCLI(t *testing.T) {
	root, pin, plan := itemFixture(t)
	t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "seo/page")
	pub := []string{"connector", "exec", "marketing/pinterest", "--", "publish", "--item", plan + "#1"}

	out, err := runCLI(t, pub...)
	if err != nil {
		t.Fatalf("dry run: %s", out)
	}
	for _, want := range []string{
		"route: direct, pinterest through connector marketing/pinterest",
		"item: posts.md#1, carousel of 2, pinterest at",
		`2. tip-2.png, alt: "Second tip"`,
		"note: Pinterest takes one alt text per pin",
		`pinterest: board "Recipes" found`,
		`issue seo/page is at "backlog": it sends only at "publish"`,
		"dry run: nothing was sent",
	} {
		assertContains(t, out, want)
	}
	if out, err = runCLI(t, append(pub, "--send")...); err == nil || !strings.Contains(out, "not sent") {
		t.Fatalf("--send before the stamp: %v\n%s", err, out)
	}
	if pin.pins != 0 {
		t.Fatal("a pin went out before the stamp")
	}

	owner := []string{"connector", "exec", "marketing/pinterest", "--as-owner", "--", "publish", "--item", plan + "#1", "--send"}
	t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "")
	out, err = runCLI(t, owner...)
	if err != nil {
		t.Fatalf("the owner's send: %s", out)
	}
	assertContains(t, out, "published: https://www.pinterest.com/pin/pin-5/")
	assertContains(t, out, "issue-cli output publish <id> --url https://www.pinterest.com/pin/pin-5/")
	if strings.Contains(out, fakePinToken) {
		t.Fatalf("the key was printed:\n%s", out)
	}
	sent := directpost.LoadSent(filepath.Join(root, "issues"))
	if len(sent) != 1 || sent[0].File != "posts.md#1" || sent[0].SHA256 == "" {
		t.Fatalf("published log: %+v", sent)
	}
	if out, err = runCLI(t, owner...); err == nil || !strings.Contains(out, "this item already went out through marketing/pinterest") {
		t.Fatalf("a second send: %v\n%s", err, out)
	}

	out, _ = runCLI(t, "connector", "exec", "marketing/pinterest", "--as-owner", "--", "publish", "--item", plan+"#2")
	assertContains(t, out, "item 2 is for instagram; this connector publishes to pinterest")

	out, _ = runCLI(t, "connector", "exec", "marketing/instagram", "--as-owner", "--", "publish", "--item", plan+"#2")
	assertContains(t, out, "account: page_id is empty")

	if out, err = runCLI(t, "connector", "exec", "marketing/pinterest", "--as-owner", "--", "publish", "--item", plan+"#1", "--file", "x.mp4"); err == nil || !strings.Contains(out, "give one") {
		t.Fatalf("--item with --file: %v\n%s", err, out)
	}
}

// TestPinterestTokenLoginIsTheOwnersAndStoresToKeychain: a worker is
// refused; the owner's sign-in trades the callback's code and writes both
// tokens to their keychain: references, printing neither.
func TestPinterestTokenLoginIsTheOwnersAndStoresToKeychain(t *testing.T) {
	itemFixture(t)
	t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "seo/page")
	if out, err := runCLI(t, "connector", "exec", "marketing/pinterest", "--", "token", "login"); err == nil || !strings.Contains(out, "it is the owner's, in their own shell") {
		t.Fatalf("a worker's token login: %v\n%s", err, out)
	}
	t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "")

	stored := map[string]string{}
	oldWrite, oldOpen, oldListen := tracker.SecretWrite, openConsent, loginListen
	t.Cleanup(func() { tracker.SecretWrite, openConsent, loginListen = oldWrite, oldOpen, oldListen })
	tracker.SecretWrite = func(ref tracker.SecretRef, v string) error { stored[ref.String()] = v; return nil }
	var ln net.Listener
	loginListen = func(int) (net.Listener, error) {
		var err error
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		return ln, err
	}
	openConsent = func(consent string) error {
		u, _ := url.Parse(consent)
		go func() {
			res, err := http.Get("http://" + ln.Addr().String() + "/callback?code=the-code&state=" + url.QueryEscape(u.Query().Get("state")))
			if err == nil {
				res.Body.Close()
			}
		}()
		return nil
	}
	out, err := runCLI(t, "connector", "exec", "marketing/pinterest", "--as-owner", "--", "token", "login")
	if err != nil {
		t.Fatalf("token login: %s", out)
	}
	assertContains(t, out, "Pinterest's consent page: https://www.pinterest.com/oauth/?")
	assertContains(t, out, "stored the new PINTEREST_ACCESS_TOKEN in keychain:test-pinterest-token")
	assertContains(t, out, "stored the new PINTEREST_REFRESH_TOKEN in keychain:test-pinterest-refresh")
	if stored["keychain:test-pinterest-token"] != "new-pin-access-123456" || stored["keychain:test-pinterest-refresh"] != "new-pin-refresh-123456" {
		t.Fatalf("stored = %v", stored)
	}
	for _, secret := range []string{"new-pin-access-123456", "new-pin-refresh-123456", fakePinSecret} {
		if strings.Contains(out, secret) {
			t.Fatalf("a key was printed:\n%s", out)
		}
	}

	if out, err := runCLI(t, "connector", "exec", "marketing/instagram", "--as-owner", "--", "token", "login"); err == nil || !strings.Contains(out, "Pinterest's OAuth sign-in") {
		t.Fatalf("token login on instagram: %v\n%s", err, out)
	}
}
