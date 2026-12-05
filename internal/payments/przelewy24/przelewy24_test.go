package przelewy24

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/payments"
	"github.com/kacperwerema/dark-factory/internal/payments/paymentstest"
)

// clock is a time the test moves.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// rig is the adapter on the stub, in a state dir a restart keeps.
type rig struct {
	t       testing.TB
	s       *stub
	c       *clock
	dir     string
	logs    *bytes.Buffer
	values  map[string]string
	webhook string
	p       *Provider
}

func newRig(t testing.TB, webhook string, more ...string) *rig {
	t.Helper()
	r := &rig{t: t, s: newStub(t), c: &clock{now: time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)}, dir: t.TempDir(), logs: &bytes.Buffer{}, webhook: webhook}
	r.values = map[string]string{"merchant_id": "12345", "api_key": r.s.key, "crc": r.s.crc}
	for i := 0; i < len(more); i += 2 {
		r.values[more[i]] = more[i+1]
	}
	t.Cleanup(r.s.wg.Wait) // before the state dir goes
	r.restart()
	return r
}

func (r *rig) restart() {
	r.t.Helper()
	p, err := Open(payments.Settings{Mode: "sandbox", Values: r.values, PublicURL: "https://kit.example", WebhookURL: r.webhook, StateDir: r.dir})
	if err != nil {
		r.t.Fatal(err)
	}
	p.Transport, p.Now, p.Log = r.s, r.c.Now, log.New(r.logs, "", 0)
	r.p = p
}

func (r *rig) provider() payments.Provider {
	if r.p.opt.recurring {
		return CardRenewed{r.p}
	}
	return r.p
}

func order(ref string, amount int64) payments.CheckoutRequest {
	return payments.CheckoutRequest{
		Mode: payments.ModeOneOff, Reference: ref,
		Items:      []payments.Item{{Name: "Plan", Quantity: 1, UnitPrice: payments.Money{Amount: amount, Currency: "PLN"}}},
		Customer:   payments.Customer{Email: "buyer@example.com", Country: "PL"},
		SuccessURL: "https://app.example/paid", CancelURL: "https://app.example/cancelled",
	}
}

func subscription(ref string, amount int64) payments.CheckoutRequest {
	q := order(ref, amount)
	q.Mode, q.Interval = payments.ModeSubscription, payments.IntervalMonth
	return q
}

func (r *rig) checkout(q payments.CheckoutRequest) payments.Checkout {
	r.t.Helper()
	co, err := r.p.CreateCheckout(context.Background(), q)
	if err != nil {
		r.t.Fatal(err)
	}
	return co
}

// notify parses what P24 sends for a payment made now.
func (r *rig) paid(co payments.Checkout) ([]payments.Event, error) {
	x := r.s.pay(co.PaymentID, 154)
	return r.p.ParseWebhook(nil, r.s.note(x, x.amount, x.amount))
}

func (r *rig) mustPay(co payments.Checkout) payments.Event {
	r.t.Helper()
	evs, err := r.paid(co)
	if err != nil || len(evs) != 1 {
		r.t.Fatalf("paid: %v, %v", evs, err)
	}
	return evs[0]
}

func (r *rig) pending() []payments.Event {
	r.t.Helper()
	evs, err := r.p.Pending(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	return evs
}

// driver is the buyer and P24's clock for the contract.
type driver struct{ r *rig }

func (d driver) Pay(t testing.TB, co payments.Checkout) {
	x := d.r.s.pay(co.PaymentID, 154)
	d.r.s.post(x.urlStatus, d.r.s.note(x, x.amount, x.amount))
}

// Decline is a buyer who never pays: P24 reports nothing.
func (d driver) Decline(testing.TB, payments.Checkout) { d.r.c.add(41 * time.Minute) }

func (d driver) Renew(t testing.TB, id string) { t.Fatal("P24 renews nothing by itself") }

func (d driver) Unsign(t testing.TB, w paymentstest.Webhook) paymentstest.Webhook {
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(w.Body))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		t.Fatal(err)
	}
	delete(m, "sign")
	w.Body, _ = json.Marshal(m)
	return w
}

func TestP24Contract(t *testing.T) {
	for name, more := range map[string][]string{"one-off": nil, "recurring card": {"recurring", "card"}} {
		t.Run(name, func(t *testing.T) {
			var r *rig
			paymentstest.Contract(t, func(t testing.TB, hook string) (payments.Provider, paymentstest.Driver) {
				r = newRig(t, hook, more...)
				return r.provider(), driver{r}
			})
			r.s.wg.Wait()
		})
	}
}

// TestSign: the signed text is the one P24 documents, its slashes and Unicode
// as they are.
func TestSign(t *testing.T) {
	got := sign(field{"sessionId", "a/b ż\"\n<&>"}, field{"merchantId", int64(9000000001)}, field{"3ds", true}, field{"crc", "k"})
	want := sha512.Sum384([]byte(`{"sessionId":"a/b ż\"\n<&>","merchantId":9000000001,"3ds":true,"crc":"k"}`))
	if got != hex.EncodeToString(want[:]) {
		t.Errorf("sign = %s", got)
	}
}

// TestWrongSignatureOrAmountRefused: a wrong or missing sign, a changed
// amount and a correctly signed notification that isn't for our transaction
// are refused, and nothing is verified.
func TestWrongSignatureOrAmountRefused(t *testing.T) {
	r := newRig(t, "https://kit.example/v1/webhooks/przelewy24")
	co := r.checkout(order("order-1", 4999))
	x := r.s.pay(co.PaymentID, 154)
	good := r.s.note(x, 4999, 4999)
	edit := func(k string, v any) []byte {
		var m map[string]json.RawMessage
		json.Unmarshal(good, &m)
		m[k], _ = json.Marshal(v)
		b, _ := json.Marshal(m)
		return b
	}
	for name, c := range map[string]struct {
		body []byte
		sig  bool // refused as a signature, else as not ours
	}{
		"wrong sign":            {edit("sign", strings.Repeat("0", 96)), true},
		"empty sign":            {edit("sign", ""), true},
		"changed amount":        {edit("amount", 1), true},
		"changed origin amount": {edit("originAmount", 1), true},
		"changed currency":      {edit("currency", "EUR"), true},
		"changed order":         {edit("orderId", 7), true},
		"changed session":       {edit("sessionId", "p24-other"), true},
		"amount as a string":    {edit("amount", "4999"), true},
		"not JSON":              {[]byte("p24_amount=4999"), true},
		"empty":                 {[]byte("{}"), true},
		"signed, less paid":     {r.s.note(x, 1, 4999), false},
		"signed, other origin":  {r.s.note(x, 4999, 1), false},
		"signed, both changed":  {r.s.note(x, 1, 1), false},
		"signed, other shop":    {r.s.noteFor(999, x.session, 4999, 4999, x.order, 154), false},
		"signed, not ours":      {r.s.noteFor(r.s.merchant, "p24-unknown", 4999, 4999, x.order, 154), false},
		"another crc": {func() []byte {
			o := newStub(t)
			o.crc = "another"
			return o.note(x, 4999, 4999)
		}(), true},
	} {
		evs, err := r.p.ParseWebhook(nil, c.body)
		if err == nil || len(evs) > 0 {
			t.Errorf("%s: accepted: %v", name, evs)
		}
		if errors.Is(err, payments.ErrSignature) != c.sig {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := r.s.count("/transaction/verify"); n != 0 {
		t.Errorf("%d verify call(s) for refused notifications", n)
	}
	if evs := r.pending(); len(evs) != 0 {
		t.Errorf("a refused notification left events: %v", evs)
	}
	if evs, err := r.p.ParseWebhook(nil, good); err != nil || evs[0].Payment.Method != payments.MethodBLIK || r.s.tx(co.PaymentID).status != 2 {
		t.Errorf("the real one: %v, %v", evs, err)
	}
}

// TestNoEventBeforeVerify: the app hears of a payment only once P24 verified
// it, whatever happens to the call.
func TestNoEventBeforeVerify(t *testing.T) {
	for _, fault := range []string{"down", "lost", "400", "500"} {
		t.Run(fault, func(t *testing.T) {
			r := newRig(t, "https://kit.example/hook")
			co := r.checkout(order("order-1", 4999))
			r.s.fault("/transaction/verify", fault)
			if fault == "lost" {
				// P24 has it as paid, so the lookup says so.
				if ev := r.mustPay(co); ev.Type != payments.EventPaymentPaid || r.s.tx(co.PaymentID).status != 2 {
					t.Errorf("a lost verify answer: %+v", ev)
				}
				return
			}
			if evs, err := r.paid(co); err == nil || len(evs) > 0 {
				t.Fatalf("not verified, yet: %v", evs)
			}
			if pay, _ := r.p.Payment(context.Background(), co.PaymentID); pay.State != payments.PaymentPending {
				t.Errorf("not verified, yet %s", pay.State)
			}
			if evs := r.pending(); len(evs) != 0 {
				t.Errorf("tried again at once: %v", evs)
			}
			r.restart()
			r.c.add(2 * time.Minute)
			if evs := r.pending(); len(evs) != 1 || evs[0].Type != payments.EventPaymentPaid || r.s.tx(co.PaymentID).status != 2 {
				t.Errorf("after two minutes: %v", evs)
			}
		})
	}
}

// app is the project's app; it answers 500 while down.
type app struct {
	mu     sync.Mutex
	down   bool
	events []payments.Event
	raw    bytes.Buffer
}

func (a *app) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.down {
		http.Error(w, "down", 500)
		return
	}
	var ev payments.Event
	json.Unmarshal(body, &ev)
	a.events = append(a.events, ev)
	a.raw.Write(body)
}

func (a *app) set(down bool) { a.mu.Lock(); a.down = down; a.mu.Unlock() }

func (a *app) types() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, e := range a.events {
		out = append(out, string(e.Type))
	}
	return strings.Join(out, " ")
}

// kit is the whole service on the adapter.
type kit struct {
	*rig
	app  *app
	svc  *payments.Service
	srv  *httptest.Server
	apps *httptest.Server
	h    http.Handler
}

func newKit(t *testing.T, more ...string) *kit {
	k := &kit{app: &app{}}
	k.apps = httptest.NewServer(k.app)
	t.Cleanup(k.apps.Close)
	k.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { k.h.ServeHTTP(w, r) }))
	t.Cleanup(k.srv.Close)
	k.rig = newRig(t, k.srv.URL+"/v1/webhooks/przelewy24", more...)
	k.serve()
	return k
}

func (k *kit) serve() {
	k.t.Helper()
	store, err := payments.OpenFileStore(filepath.Join(k.dir, "handled.jsonl"))
	if err != nil {
		k.t.Fatal(err)
	}
	p := k.provider()
	k.svc = &payments.Service{Provider: p, Store: store, EventsURL: k.apps.URL, Invoicer: payments.NoInvoice{}, APIToken: []byte("tok"), EventsSecret: []byte("ev")}
	if k.svc.Renewals, err = payments.NewRenewals(p, nil, k.dir); err != nil {
		k.t.Fatal(err)
	}
	if k.svc.Renewals != nil {
		k.svc.Renewals.Now = k.c.Now
	}
	k.h = k.svc.Handler()
}

// reboot is a new process on the same state, the old one's requests done.
func (k *kit) reboot() { k.s.wg.Wait(); k.restart(); k.serve() }
func (k *kit) tick()   { k.svc.Tick(context.Background()); k.s.wg.Wait() }

// post is P24 sending a notification; it returns the kit's status.
func (k *kit) post(body []byte) int {
	k.t.Helper()
	resp, err := http.Post(k.webhook, "application/json", bytes.NewReader(body))
	if err != nil {
		k.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (k *kit) open(q payments.CheckoutRequest) payments.Checkout {
	k.t.Helper()
	b, _ := json.Marshal(q)
	req, _ := http.NewRequest("POST", k.srv.URL+"/v1/checkouts", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		k.t.Fatal(err)
	}
	defer resp.Body.Close()
	var co payments.Checkout
	json.NewDecoder(resp.Body).Decode(&co)
	if resp.StatusCode != 201 {
		k.t.Fatalf("checkout: %d", resp.StatusCode)
	}
	return co
}

// TestVerifiedPaymentReachesTheAppOnce: P24 stops re-sending once a payment
// is verified, so an app or a kit that is down then costs nothing.
func TestVerifiedPaymentReachesTheAppOnce(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart %v", restart), func(t *testing.T) {
			k := newKit(t)
			co := k.open(order("order-1", 4999))
			x := k.s.pay(co.PaymentID, 154)
			body := k.s.note(x, 4999, 4999)
			k.app.set(true)
			if code := k.post(body); code != http.StatusBadGateway {
				t.Errorf("the app is down, the kit answered %d", code)
			}
			if restart {
				k.reboot()
			}
			k.tick()
			if got := k.app.types(); got != "" {
				t.Fatalf("a down app got %q", got)
			}
			k.app.set(false)
			k.tick()
			k.tick()
			k.post(body)
			k.reboot()
			k.tick()
			k.post(body)
			if got := k.app.types(); got != "payment.paid" {
				t.Errorf("the app got %q, want one payment.paid", got)
			}
			if n := k.s.count("/transaction/verify"); n != 1 {
				t.Errorf("%d verify calls", n)
			}
		})
	}
	t.Run("written down before the next call", func(t *testing.T) {
		r := newRig(t, "https://kit.example/hook")
		co := r.checkout(order("order-1", 4999))
		checked := false
		r.s.on = map[string]func(){"/payment/methods/en": func() {
			// A kit that dies here starts again from this state.
			st, err := openState(r.dir)
			if err != nil {
				t.Error(err)
				return
			}
			rec, _ := st.get(co.PaymentID)
			checked = len(rec.Outbox) == 1 && rec.Outbox[0].Type == payments.EventPaymentPaid && rec.Verified != nil
		}}
		ev := r.mustPay(co)
		if !checked {
			t.Error("verified, but the event was not on disk before the next call")
		}
		if evs := r.pending(); len(evs) != 1 || evs[0].ID != ev.ID {
			t.Errorf("not delivered yet: %v", evs)
		}
		if err := r.p.Delivered(ev.ID); err != nil {
			t.Fatal(err)
		}
		r.restart()
		if evs := r.pending(); len(evs) != 0 {
			t.Errorf("delivered, yet held: %v", evs)
		}
	})
	t.Run("ten at once", func(t *testing.T) {
		k := newKit(t)
		x := k.s.pay(k.open(order("order-1", 4999)).PaymentID, 154)
		body := k.s.note(x, 4999, 4999)
		for range 10 {
			k.s.post(k.webhook, body)
		}
		k.tick()
		if got := k.app.types(); got != "payment.paid" || k.s.count("/transaction/verify") != 1 {
			t.Errorf("the app got %q, %d verify calls", got, k.s.count("/transaction/verify"))
		}
	})
}

// TestUnpaidCheckout: P24 reports nothing for one, so the kit does after the
// time limit; money that comes later is still reported.
func TestUnpaidCheckout(t *testing.T) {
	k := newKit(t)
	co := k.open(order("order-1", 4999))
	k.c.add(39 * time.Minute)
	k.tick()
	if got := k.app.types(); got != "" {
		t.Errorf("before the limit: %q", got)
	}
	k.s.fault("/transaction/by/sessionId", "down")
	k.c.add(2 * time.Minute)
	k.tick()
	if got := k.app.types(); got != "" {
		t.Errorf("an unanswered lookup is not a failure: %q", got)
	}
	k.c.add(2 * time.Minute)
	k.tick()
	k.tick()
	if got := k.app.types(); got != "payment.failed" {
		t.Errorf("after the limit: %q", got)
	}
	x := k.s.pay(co.PaymentID, 154)
	k.post(k.s.note(x, 4999, 4999))
	if got := k.app.types(); got != "payment.failed payment.paid" {
		t.Errorf("paid after the limit: %q", got)
	}
	if pay, _ := k.p.Payment(context.Background(), co.PaymentID); pay.State != payments.PaymentPaid {
		t.Errorf("paid after the limit: %s", pay.State)
	}

	t.Run("a notification that never came", func(t *testing.T) {
		k := newKit(t)
		co := k.open(order("order-2", 4999))
		k.s.pay(co.PaymentID, 154)
		k.c.add(41 * time.Minute)
		k.tick()
		if got := k.app.types(); got != "payment.paid" || k.s.tx(co.PaymentID).status != 2 {
			t.Errorf("the app got %q", got)
		}
	})
}

// TestRefusesLive: the stand-in and P24 refuse mode: live, by config and by
// the adapter, and no setting names another host.
func TestRefusesLive(t *testing.T) {
	c := payments.Config{Provider: Name, Mode: "live", Listen: "127.0.0.1:1", PublicURL: "https://pay.example", EventsURL: "https://app.example/ev", Invoice: "none",
		Secrets:          map[string]string{"api_token": "keychain:a", "events_secret": "keychain:b"},
		ProviderSettings: map[string]string{"merchant_id": "1", "api_key": "keychain:c", "crc": "keychain:d"}}
	if ps := c.Validate(); len(ps) != 1 || ps[0].Field != "mode" || !strings.Contains(ps[0].Msg, "no live side") {
		t.Errorf("mode: live: %v, want one mode problem", ps)
	}
	if _, err := payments.Open(c); err == nil {
		t.Error("Open took mode: live")
	}
	for _, mode := range []string{"live", ""} {
		if _, err := open(payments.Settings{Mode: mode, Values: map[string]string{"merchant_id": "1", "api_key": "k", "crc": "c"}, StateDir: t.TempDir()}); err == nil {
			t.Errorf("the adapter took mode %q", mode)
		}
	}
	c.Mode = "sandbox"
	for k, v := range map[string]string{"base_url": "https://secure.przelewy24.pl", "recurring": "blik", "time_limit": "100", "merchant_id": "x", "language": "xx"} {
		was, had := c.ProviderSettings[k]
		c.ProviderSettings[k] = v
		if ps := c.Validate(); len(ps) != 1 || ps[0].Field != "provider_settings."+k {
			t.Errorf("%s: %s: %v", k, v, ps)
		}
		delete(c.ProviderSettings, k)
		if had {
			c.ProviderSettings[k] = was
		}
	}
	if ps := c.Validate(); len(ps) != 0 {
		t.Errorf("sandbox: %v", ps)
	}
	c.ProviderSettings["crc"] = "pasted-crc"
	if ps := c.Validate(); len(ps) != 1 || strings.Contains(ps[0].Msg, "pasted-crc") {
		t.Errorf("a pasted key: %v", ps)
	}
}

// TestRegister: what the buyer's transaction is registered as.
func TestRegister(t *testing.T) {
	r := newRig(t, "https://kit.example/hook")
	q := order("order-1", 4999)
	q.Methods = []payments.Method{payments.MethodBLIK, payments.MethodPayByLink}
	q.IdempotencyKey = "k-1"
	co := r.checkout(q)
	x := r.s.tx(co.PaymentID)
	if x.channel != 8192+64 || x.timeLimit != 30 || x.urlReturn != "https://kit.example/przelewy24/return/"+co.PaymentID || x.urlStatus != "https://kit.example/hook" {
		t.Errorf("registered %+v", x)
	}
	if co.URL != "https://sandbox.przelewy24.pl/trnRequest/"+x.token {
		t.Errorf("url %s", co.URL)
	}
	r.restart()
	if again := r.checkout(q); again.ID != co.ID || again.URL != co.URL {
		t.Errorf("the same key after a restart: %+v", again)
	}
	q.Items[0].UnitPrice.Amount = 1
	if _, err := r.p.CreateCheckout(context.Background(), q); err == nil {
		t.Error("the same key for another amount")
	}

	// Registered, the answer lost: a new session, since nobody has the first.
	q = order("order-2", 100)
	q.IdempotencyKey = "k-2"
	r.s.fault("/transaction/register", "lost")
	if _, err := r.p.CreateCheckout(context.Background(), q); err == nil {
		t.Fatal("a checkout without a token")
	}
	co2 := r.checkout(q)
	if co2.URL == "" {
		t.Error("the retry opened nothing")
	}
	r.c.add(2 * time.Hour)
	for _, ev := range r.pending() {
		if ev.Reference == "order-2" && ev.Payment.ID != co2.PaymentID {
			t.Errorf("an event for a checkout nobody had: %+v", ev)
		}
	}

	bad := map[string]func(*payments.CheckoutRequest){
		"no email":     func(q *payments.CheckoutRequest) { q.Customer.Email = "" },
		"euro":         func(q *payments.CheckoutRequest) { q.Items[0].UnitPrice.Currency = "EUR" },
		"wallet":       func(q *payments.CheckoutRequest) { q.Methods = []payments.Method{payments.MethodWallet} },
		"script url":   func(q *payments.CheckoutRequest) { q.SuccessURL = "javascript:alert(1)" },
		"subscription": func(q *payments.CheckoutRequest) { *q = subscription("s", 100) },
	}
	for name, f := range bad {
		q := order("order-3", 100)
		f(&q)
		if _, err := r.p.CreateCheckout(context.Background(), q); err == nil {
			t.Errorf("%s: opened", name)
		}
	}
	rc := newRig(t, "https://kit.example/hook", "recurring", "card")
	q = subscription("sub-1", 2900)
	q.Methods = []payments.Method{payments.MethodBLIK}
	if _, err := rc.p.CreateCheckout(context.Background(), q); err == nil {
		t.Error("a BLIK subscription was opened")
	}
	q.Methods = nil
	if x := rc.s.tx(rc.checkout(q).PaymentID); x.channel != 4096 {
		t.Errorf("a subscription's channel = %d, want cards only", x.channel)
	}
}

// TestNothingSecretLeaves: the keys, the buyer's email and the card reference
// are in no event and no log line, and the state is the owner's only.
func TestNothingSecretLeaves(t *testing.T) {
	k, co := subscribed(t)
	k.s.fault("/card/charge", "500")
	k.c.add(31 * 24 * time.Hour)
	k.tick()
	k.tick()
	k.p.Payment(context.Background(), co.PaymentID)
	out := k.app.raw.String() + k.logs.String()
	for _, secret := range []string{k.s.key, k.s.crc, "CARDREF", "buyer@example.com"} {
		if strings.Contains(out, secret) {
			t.Errorf("%q left the adapter", secret)
		}
	}
	es, err := os.ReadDir(filepath.Join(k.dir, Name))
	if err != nil || len(es) == 0 {
		t.Fatalf("state: %v", err)
	}
	for _, e := range es {
		if fi, _ := e.Info(); fi.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v", e.Name(), fi.Mode().Perm())
		}
	}
}

// TestReturnPage: the one urlReturn sends the buyer to the checkout's own
// URLs and nowhere else.
func TestReturnPage(t *testing.T) {
	k := newKit(t)
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	back := func(path string) (int, string) {
		resp, err := noFollow.Get(k.srv.URL + returnPath + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("Location")
	}
	co := k.open(order("order-1", 4999))
	if code, to := back(co.PaymentID + "?to=https://evil.example"); code != 303 || to != "https://app.example/cancelled" {
		t.Errorf("not paid: %d %s", code, to)
	}
	k.s.fault("/transaction/by/sessionId", "down")
	if code, to := back(co.PaymentID); code != 200 || to != "" {
		t.Errorf("not known: %d %s", code, to)
	}
	k.s.pay(co.PaymentID, 154)
	if code, to := back(co.PaymentID); code != 303 || to != "https://app.example/paid" {
		t.Errorf("paid, not notified: %d %s", code, to)
	}
	if code, _ := back("p24-unknown"); code != 404 {
		t.Errorf("unknown: %d", code)
	}
	if k.app.types() != "" {
		t.Errorf("a return page sent %q", k.app.types())
	}
}

// TestDocsOwnerStepsAndNotConfirmed: docs/payments.md has the owner's setup
// steps and the facts P24's documents don't confirm.
func TestDocsOwnerStepsAndNotConfirmed(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "payments.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, sec, _ := strings.Cut(string(data), "\n## Przelewy24\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	part := func(h string) string {
		_, p, ok := strings.Cut(sec, "\n### "+h+"\n")
		if !ok {
			t.Errorf("docs/payments.md#przelewy24 has no ### %s", h)
		}
		p, _, _ = strings.Cut(p, "\n### ")
		return p
	}
	for h, want := range map[string][]string{
		"What the owner does":              {"SANDBOX account", "`merchant_id`", "`api_key`", "`crc`", "security add-generic-password", "IP address", "`public_url`", "/v1/webhooks/przelewy24", "payments-kit check", "`recurring: card`"},
		"Left out":                         {"Recurring BLIK", "chargeByCode"},
		"Not confirmed by P24's documents": {"trnRequest", "worked sign", "`sessionId`", "`originAmount`", "`channel`", "refund notification", "`card/charge`", "card reference", "sandbox account"},
	} {
		p := part(h)
		for _, w := range want {
			if !strings.Contains(p, w) {
				t.Errorf("### %s lacks %q", h, w)
			}
		}
	}
	for _, src := range []string{"https://developers.przelewy24.pl/index.php?en=", "https://developers.przelewy24.pl/extended/index.php?en="} {
		if !strings.Contains(sec, src) {
			t.Errorf("the section doesn't cite %s", src)
		}
	}
}
