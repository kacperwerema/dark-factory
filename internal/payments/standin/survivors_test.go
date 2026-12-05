package standin_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/payments"
	"github.com/kacperwerema/dark-factory/internal/payments/standin"
)

// The tests for planted bugs the suite let through (report o-20261125-169a,
// P16, P18 and P27); what they expect is docs/payments.md's.

// docRoutes are the bearer routes docs/payments.md names: the API table's,
// without the webhook, and the consent texts'; true for a read route.
func docRoutes(t *testing.T) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "payments.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	_, rule, ok := strings.Cut(doc, "the read routes, ")
	rule, _, ok2 := strings.Cut(rule, ", also take the `read_token`")
	if !ok || !ok2 {
		t.Fatal("docs/payments.md no longer lists the read routes")
	}
	out := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^\\| `((?:GET|POST|PUT|DELETE|PATCH) /v1/[^`]+)`").FindAllStringSubmatch(doc, -1) {
		if !strings.Contains(m[1], "/v1/webhooks/") {
			out[m[1]] = strings.Contains(rule, "`"+m[1]+"`")
		}
	}
	if !strings.Contains(doc, "`GET /v1/consent/texts?lang=pl` (the read token is enough)") {
		t.Error("docs/payments.md no longer says what reads the consent texts")
	}
	out["GET /v1/consent/texts"] = true
	return out
}

// TestEmptyBearerRefused: every /v1/ route but the webhook wants a bearer, and
// neither an absent nor an empty one is it, with or without a read token
// (P18). The header goes to the handler as it is: net/http trims "Bearer " to
// "Bearer" on the wire, so a client in this test could not send an empty one.
func TestEmptyBearerRefused(t *testing.T) {
	routes := docRoutes(t)
	reads := 0
	for _, read := range routes {
		if read {
			reads++
		}
	}
	if reads < 4 || len(routes)-reads < 3 {
		t.Fatalf("the docs' routes were not read: %v", routes)
	}
	const readToken = "test-read-token"
	k, _ := consentKit(t)
	for _, rt := range []string{"", readToken} {
		k.svc.ReadToken = []byte(rt)
		if rt == "" {
			k.svc.ReadToken = nil
		}
		h := k.svc.Handler()
		for route, read := range routes {
			method, path, _ := strings.Cut(route, " ")
			path = strings.ReplaceAll(path, "<id>", "none")
			ask := func(auth ...string) int {
				r := httptest.NewRequest(method, path, strings.NewReader("{}"))
				if len(auth) > 0 {
					r.Header["Authorization"] = auth
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				return w.Code
			}
			for name, code := range map[string]int{
				"no header": ask(), "an empty header": ask(""), "an empty bearer": ask("Bearer "), "no space": ask("Bearer"),
				"two spaces": ask("Bearer  "), "two headers": ask("Bearer ", "Bearer "+token), "no scheme": ask(token),
				"a wrong token": ask("Bearer " + token + "x"), "a token's start": ask("Bearer " + token[:4]),
			} {
				if code != http.StatusUnauthorized {
					t.Errorf("read token %q, %s, %s: %d, want 401", rt, route, name, code)
				}
			}
			passed := func(code int) bool {
				return code != http.StatusUnauthorized && code != http.StatusForbidden
			}
			if code := ask("Bearer " + token); !passed(code) {
				t.Errorf("read token %q, %s, the api token: %d", rt, route, code)
			}
			code, want := ask("Bearer "+readToken), http.StatusForbidden
			switch {
			case rt == "":
				want = http.StatusUnauthorized
			case read:
				if !passed(code) {
					t.Errorf("%s, the read token: %d", route, code)
				}
				continue
			}
			if code != want {
				t.Errorf("read token %q, %s, bearer %q: %d, want %d", rt, route, readToken, code, want)
			}
		}
	}
}

// oneID is a provider that names a subscription and its first payment alike,
// so that only the link's kind tells the two signatures apart.
type oneID struct{ *standin.Provider }

func (p oneID) CreateCheckout(ctx context.Context, r payments.CheckoutRequest) (payments.Checkout, error) {
	co, err := p.Provider.CreateCheckout(ctx, r)
	co.PaymentID, co.SubscriptionID = "same-1", "same-1"
	return co, err
}

// TestLinkSignatureIsForOnePage: a wrong signature is 404, and the withdraw
// link's is a wrong one on the cancel page, as the cancel link's is on the
// withdrawal page: an order's withdrawal must not cancel, nor a cancel
// withdraw (P16).
func TestLinkSignatureIsForOnePage(t *testing.T) {
	k, _ := consentKit(t)
	k.svc.Provider = oneID{k.p}
	k.sw.h = k.svc.Handler()
	q := withConsent(order("s-1", 2900), false)
	q.Mode, q.Interval = payments.ModeSubscription, payments.IntervalMonth
	co := k.checkout(q)
	sig := func(link string) string {
		u, err := url.Parse(link)
		if err != nil || u.Query().Get("t") == "" {
			t.Fatalf("no signature in %q", link)
		}
		return u.Query().Get("t")
	}
	withdraw, cancel := sig(co.WithdrawURL), sig(co.CancelSubscriptionURL)
	for _, c := range []struct{ page, own, others string }{
		{"/withdraw/same-1", withdraw, cancel}, {"/cancel/same-1", cancel, withdraw},
	} {
		for _, p := range []string{c.page, c.page + "/form"} {
			if code, _ := get(t, k.url+p+"?t="+c.own); code == http.StatusNotFound {
				t.Errorf("GET %s with its own signature: 404", p)
			}
			if code, _ := get(t, k.url+p+"?t="+c.others); code != http.StatusNotFound {
				t.Errorf("GET %s with the other page's signature: %d, want 404", p, code)
			}
		}
		form := url.Values{"t": {c.others}, "name": {"A"}, "email": {"a@example.com"}}
		if code, _ := post(t, k.url+c.page, form); code != http.StatusNotFound {
			t.Errorf("POST %s with the other page's signature: %d, want 404", c.page, code)
		}
	}
	if evs := k.app.got(); len(evs) != 0 {
		t.Errorf("the refused links sent %d event(s)", len(evs))
	}
	if _, err := os.Stat(filepath.Join(k.state, "withdrawals")); err == nil {
		t.Error("a refused link recorded a withdrawal")
	}
}

// gate holds each charge on its way to the provider until open is closed, and
// notes what the kit had on disk when the charge went out.
type gate struct {
	standin.AppRenewed
	held, open chan struct{}
	atSend     func()
}

func (g gate) ChargeMandate(ctx context.Context, r payments.ChargeRequest) (payments.Payment, error) {
	g.held <- struct{}{}
	<-g.open
	g.atSend()
	return g.AppRenewed.ChargeMandate(ctx, r)
}

// TestCancelWaitsForAChargeUnderWay: no charge is sent after a cancel is
// written down, so a cancel that meets a charge between its record and its
// call waits for it: one charge, reported, and none after (P27).
func TestCancelWaitsForAChargeUnderWay(t *testing.T) {
	k, id, due := subscribed(t)
	var atSend []payments.SubscriptionState
	g := gate{AppRenewed: k.a, held: make(chan struct{}, 8), open: make(chan struct{}),
		atSend: func() { atSend = append(atSend, k.sub(id).State) }}
	k.svc.Renewals.Charger = g
	k.set(due)
	ticked := make(chan struct{})
	go func() { defer close(ticked); k.svc.Tick(context.Background()) }()
	<-g.held

	const cancels = 4
	done := make(chan int, cancels)
	h := k.svc.Handler()
	for range cancels {
		go func() {
			r := httptest.NewRequest("POST", "/v1/subscriptions/"+id+"/cancel", nil)
			r.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			done <- w.Code
		}()
	}
	answered := 0
	// Only a wrong kit answers in this time, so a slow machine can't fail it.
	select {
	case <-done:
		answered++
		t.Error("the cancel was answered while a charge was about to be sent")
	case <-time.After(300 * time.Millisecond):
	}
	if st := k.sub(id).State; st != payments.SubscriptionActive {
		t.Errorf("with a charge about to be sent the subscription is already %s", st)
	}
	close(g.open)
	<-ticked
	for ; answered < cancels; answered++ {
		if code := <-done; code != http.StatusOK {
			t.Errorf("cancel: %d", code)
		}
	}
	if !slices.Equal(atSend, []payments.SubscriptionState{payments.SubscriptionActive}) {
		t.Errorf("charges went out with the subscription %v, want one, active", atSend)
	}
	k.want(id, payments.SubscriptionCancelled, 1, 1, 0, 0)
	for m := 1; m < 4; m++ {
		k.tick(due.AddDate(0, m, 5))
	}
	k.want(id, payments.SubscriptionCancelled, 1, 1, 0, 0)
	if n := k.app.count(payments.EventSubscriptionCancelled); n != 1 {
		t.Errorf("the app got subscription.cancelled %d times", n)
	}
}
