// Package przelewy24 is the Przelewy24 (P24) adapter of the payments kit, on
// P24's sandbox only: the host is a constant, and mode: live is refused until
// the owner's step (docs/payments.md#przelewy24).
//
// It is written from P24's own public documents, read 2026-11-24:
//
//	R  https://developers.przelewy24.pl/index.php?en=           (REST 1.0.18)
//	X  https://developers.przelewy24.pl/extended/index.php?en=  (extended)
//
// What they don't say is listed in docs/payments.md#przelewy24 as not
// confirmed, and the code doesn't depend on it where it can avoid that.
package przelewy24

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kacperwerema/dark-factory/internal/payments"
)

// Name is the adapter's registered name.
const Name = "przelewy24"

// host is P24's test environment (R, Development environments). There is no
// setting for another one.
const host = "https://sandbox.przelewy24.pl"

// Timings.
const (
	defaultTimeLimit = 30 // minutes
	// expirySlack is how long after its time limit an unpaid checkout is
	// looked up and reported as failed.
	expirySlack = 10 * time.Minute
	callTimeout = 20 * time.Second
	// verifyDays bounds how long an unverified notification is tried again.
	verifyDays = 7
)

// recurringCard is the one value of the recurring setting.
const recurringCard = "card"

func init() {
	payments.Register(payments.Registration{
		Name:     Name,
		Secrets:  []string{"api_key", "crc"},
		Required: []string{"merchant_id", "api_key", "crc"},
		Live:     false, // the owner's step: an account, keys, a go-live decision
		RenewedBy: func(s map[string]string) payments.RenewalsBy {
			if s["recurring"] == recurringCard {
				return payments.RenewalsApp
			}
			return payments.RenewalsProvider
		},
		Check: func(s map[string]string) []payments.Problem {
			_, ps := parse(s)
			return ps
		},
		New: open,
	})
}

type options struct {
	merchantID, posID int64
	timeLimit         int // minutes
	language          string
	recurring         bool
}

var languages = []string{"bg", "cs", "de", "en", "es", "fr", "hr", "hu", "it", "nl", "pl", "pt", "se", "sk", "ro"}

// parse reads the settings that aren't keys.
func parse(s map[string]string) (options, []payments.Problem) {
	o := options{timeLimit: defaultTimeLimit, language: "pl"}
	var ps []payments.Problem
	bad := func(f, format string, a ...any) {
		ps = append(ps, payments.Problem{Field: f, Msg: fmt.Sprintf(format, a...)})
	}
	id := func(f string) int64 {
		n, err := strconv.ParseInt(s[f], 10, 64)
		if err != nil || n <= 0 {
			bad(f, "wants the number from the P24 panel, got %q", s[f])
		}
		return n
	}
	if s["merchant_id"] != "" { // a missing one is Required's to report
		o.merchantID = id("merchant_id")
	}
	o.posID = o.merchantID
	if s["pos_id"] != "" {
		o.posID = id("pos_id")
	}
	if v := s["time_limit"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 99 {
			bad("time_limit", "wants 1 to 99 minutes, got %q", v)
		}
		o.timeLimit = n
	}
	if v := s["language"]; v != "" {
		if !slices.Contains(languages, v) {
			bad("language", "wants one of %v, got %q", languages, v)
		}
		o.language = v
	}
	switch s["recurring"] {
	case "":
	case recurringCard:
		o.recurring = true
	case "blik":
		bad("recurring", "blik is not built: P24 makes its alias only from a BLIK code typed on the merchant's own page, and turns it on only on request (docs/payments.md#przelewy24)")
	default:
		bad("recurring", "wants card or nothing, got %q", s["recurring"])
	}
	known := []string{"merchant_id", "pos_id", "api_key", "crc", "time_limit", "language", "recurring"}
	for k := range s {
		if !slices.Contains(known, k) {
			bad(k, "unknown; przelewy24's settings are %s", strings.Join(known, ", "))
		}
	}
	slices.SortFunc(ps, func(a, b payments.Problem) int { return strings.Compare(a.Field, b.Field) })
	return o, ps
}

// open is the registration's New.
func open(s payments.Settings) (payments.Provider, error) {
	p, err := Open(s)
	if err != nil {
		return nil, err
	}
	if p.opt.recurring {
		return CardRenewed{p}, nil
	}
	return p, nil
}

// Open builds the adapter from its settings. With recurring: card use
// CardRenewed{p} as the payments.Provider.
func Open(s payments.Settings) (*Provider, error) {
	if s.Mode != "sandbox" {
		return nil, fmt.Errorf("mode %q: the adapter works on P24's sandbox only", s.Mode)
	}
	o, ps := parse(s.Values)
	if len(ps) > 0 {
		return nil, fmt.Errorf("%s", ps[0])
	}
	for _, k := range []string{"merchant_id", "api_key", "crc"} {
		if s.Values[k] == "" {
			return nil, fmt.Errorf("%s: missing", k)
		}
	}
	if s.StateDir == "" {
		return nil, fmt.Errorf("no state dir: the adapter writes each transaction down before it registers it")
	}
	st, err := openState(s.StateDir)
	if err != nil {
		return nil, err
	}
	return &Provider{
		Now: time.Now, Log: log.Default(), Transport: http.DefaultTransport,
		opt: o, apiKey: s.Values["api_key"], crc: s.Values["crc"],
		publicURL: s.PublicURL, webhookURL: s.WebhookURL, st: st,
		methodOf: map[int64]payments.Method{},
	}, nil
}

// Provider is the adapter.
type Provider struct {
	// Now is the clock.
	Now func() time.Time
	Log *log.Logger
	// Transport carries every call to P24; tests put a stub here.
	Transport http.RoundTripper

	opt                   options
	apiKey, crc           string
	publicURL, webhookURL string
	st                    *state

	mu       sync.Mutex
	methodOf map[int64]payments.Method // P24's method id → ours
}

func (p *Provider) Name() string { return Name }

func (p *Provider) now() time.Time { return p.Now().UTC() }

// channels are the bits of P24's channel field (R, transaction/register).
// Cards are 4096, not 1: 1 adds Apple Pay and Google Pay.
var channels = map[payments.Method]int{
	payments.MethodBankTransfer: 2,
	payments.MethodPayByLink:    64,
	payments.MethodCard:         4096,
	payments.MethodBLIK:         8192,
}

func (p *Provider) Capabilities() payments.Capabilities {
	c := payments.Capabilities{
		Methods:    []payments.Method{payments.MethodCard, payments.MethodBLIK, payments.MethodPayByLink, payments.MethodBankTransfer},
		Modes:      []payments.Mode{payments.ModeOneOff},
		Currencies: []string{"PLN"},
		Refunds:    true,
	}
	if p.opt.recurring {
		c.Modes = append(c.Modes, payments.ModeSubscription)
		c.Renewals = payments.RenewalsApp
	}
	return c
}

// hexHash is a fixed 32 hex characters for the parts.
func hexHash(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:16])
}

func randomHex() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func webURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// CreateCheckout registers a transaction and returns P24's panel for it.
func (p *Provider) CreateCheckout(ctx context.Context, r payments.CheckoutRequest) (payments.Checkout, error) {
	if err := r.Validate(p.Capabilities()); err != nil {
		return payments.Checkout{}, err
	}
	methods := r.Methods
	if r.Mode == payments.ModeSubscription {
		for _, m := range methods {
			if m != payments.MethodCard {
				return payments.Checkout{}, fmt.Errorf("methods: a subscription is paid by card here, not %s: only a card can be charged again without the buyer", m)
			}
		}
		methods = []payments.Method{payments.MethodCard}
	}
	email := strings.TrimSpace(r.Customer.Email)
	if email == "" || len(email) > 50 {
		return payments.Checkout{}, fmt.Errorf("customer.email: P24 wants the buyer's email, at most 50 characters")
	}
	if !webURL(r.SuccessURL) || !webURL(r.CancelURL) {
		return payments.Checkout{}, fmt.Errorf("success_url and cancel_url: want http(s) URLs")
	}
	if r.IdempotencyKey != "" {
		defer p.st.lock("key " + r.IdempotencyKey)()
		if rec, ok := p.st.byKey(r.IdempotencyKey); ok && rec.Token != "" {
			if rec.Amount != r.Total() || rec.Reference != r.Reference {
				return payments.Checkout{}, fmt.Errorf("idempotency_key: already used for %s, %s", rec.Reference, rec.Amount)
			}
			// Only a subscription has an interval, so this compares the mode too.
			if rec.Interval != r.Interval {
				return payments.Checkout{}, fmt.Errorf("idempotency_key: already used for %s with another mode or interval", rec.Reference)
			}
			rec, stands, err := p.stands(ctx, rec.Session)
			if err != nil {
				return payments.Checkout{}, fmt.Errorf("idempotency_key: not known yet whether its first checkout was paid, so no second one is opened: %w", err)
			}
			if stands {
				return rec.checkout(), nil
			}
		}
		// No token, so the buyer never got that one, or it can't be paid any
		// more: a new session, and what P24 does with a repeated sessionId (not confirmed) doesn't matter.
	}
	rec := record{
		Session: "p24-" + randomHex(), Key: r.IdempotencyKey, Amount: r.Total(), Reference: r.Reference,
		Email: email, Country: strings.ToUpper(r.Customer.Country), Interval: r.Interval,
		SuccessURL: r.SuccessURL, CancelURL: r.CancelURL,
		CreatedAt: p.now(), ExpiresAt: p.now().Add(time.Duration(p.opt.timeLimit) * time.Minute),
	}
	if r.Mode == payments.ModeSubscription {
		rec.SubscriptionID = "sub-" + rec.Session
	}
	// R, transaction/register: save the session and the amount first.
	if err := p.st.save(rec); err != nil {
		return payments.Checkout{}, err
	}
	var names []string
	for _, it := range r.Items {
		names = append(names, fmt.Sprintf("%d x %s", it.Quantity, it.Name))
	}
	ch := 0
	if len(methods) == 0 {
		methods = p.Capabilities().Methods
	}
	for _, m := range methods {
		ch |= channels[m]
	}
	tok, err := p.register(ctx, rec, map[string]any{
		"description":   clip(strings.Join(names, ", "), 1024),
		"channel":       ch,
		"timeLimit":     p.opt.timeLimit,
		"waitForResult": true,
	})
	if err != nil {
		return payments.Checkout{}, err
	}
	rec.Token = tok
	if err := p.st.save(rec); err != nil {
		return payments.Checkout{}, err
	}
	return rec.checkout(), nil
}

// stands says whether a checkout is still open, or was paid. One past its time
// is asked about at P24 first: the buyer may have paid it, its notification
// lost, and a second one would charge them twice.
func (p *Provider) stands(ctx context.Context, session string) (record, bool, error) {
	defer p.st.lock(session)()
	rec, _ := p.st.get(session)
	ok := func(r record) bool {
		return r.Notified != nil || r.Verified != nil || (r.Failed == nil && p.now().Before(r.ExpiresAt))
	}
	if ok(rec) {
		return rec, true, nil
	}
	rec, err := p.resolve(ctx, rec, true)
	return rec, ok(rec), err
}

// register sends transaction/register for rec; more adds fields.
func (p *Provider) register(ctx context.Context, rec record, more map[string]any) (string, error) {
	country := rec.Country
	if country == "" {
		country = "PL"
	}
	body := map[string]any{
		"merchantId": p.opt.merchantID, "posId": p.opt.posID, "sessionId": rec.Session,
		"amount": rec.Amount.Amount, "currency": rec.Amount.Currency,
		"email": rec.Email, "country": country, "language": p.opt.language,
		"urlReturn": p.publicURL + returnPath + rec.Session, "urlStatus": p.webhookURL,
		"sign": sign(
			field{"sessionId", rec.Session}, field{"merchantId", p.opt.merchantID},
			field{"amount", rec.Amount.Amount}, field{"currency", rec.Amount.Currency}, field{"crc", p.crc}),
	}
	for k, v := range more {
		body[k] = v
	}
	var out struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := p.call(ctx, http.MethodPost, "/transaction/register", body, &out); err != nil {
		return "", err
	}
	if out.Data.Token == "" {
		return "", fmt.Errorf("P24 transaction/register: no token in the answer")
	}
	return out.Data.Token, nil
}

// transaction is what transaction/by/sessionId says.
type transaction struct {
	OrderID  int64  `json:"orderId"`
	Status   int    `json:"status"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	Method   int64  `json:"paymentMethod"`
}

// The statuses of a transaction (R, transaction/by/sessionId). 1, the buyer's
// advance payment, is money we have not verified.
const (
	txNone     = 0
	txAdvance  = 1
	txPaid     = 2
	txReturned = 3
)

func (p *Provider) lookup(ctx context.Context, session string) (transaction, error) {
	var out struct {
		Data transaction `json:"data"`
	}
	err := p.call(ctx, http.MethodGet, "/transaction/by/sessionId/"+url.PathEscape(session), nil, &out)
	return out.Data, err
}

// verify confirms a payment at P24, for our amount, not the notification's.
func (p *Provider) verify(ctx context.Context, rec record, orderID int64) error {
	var out struct {
		Data struct {
			Status string `json:"status"`
		} `json:"data"`
	}
	err := p.call(ctx, http.MethodPut, "/transaction/verify", map[string]any{
		"merchantId": p.opt.merchantID, "posId": p.opt.posID, "sessionId": rec.Session,
		"amount": rec.Amount.Amount, "currency": rec.Amount.Currency, "orderId": orderID,
		"sign": sign(
			field{"sessionId", rec.Session}, field{"orderId", orderID}, field{"amount", rec.Amount.Amount},
			field{"currency", rec.Amount.Currency}, field{"crc", p.crc}),
	}, &out)
	if err != nil {
		return err
	}
	if out.Data.Status != "success" {
		return fmt.Errorf("P24 transaction/verify: status %q", out.Data.Status)
	}
	return nil
}

// method names P24's payment method id; empty when the list can't be read or
// has no neutral name for it (instalments, PayPo).
func (p *Provider) method(ctx context.Context, id int64) payments.Method {
	if id == 0 {
		return ""
	}
	p.mu.Lock()
	m, ok := p.methodOf[id]
	p.mu.Unlock()
	if ok {
		return m
	}
	var out struct {
		Data []struct {
			ID    int64  `json:"id"`
			Group string `json:"group"`
		} `json:"data"`
	}
	if err := p.call(ctx, http.MethodGet, "/payment/methods/en", nil, &out); err != nil {
		p.Log.Printf("%s: payment methods not read, the payment goes without its method: %v", Name, err)
		return ""
	}
	groups := map[string]payments.Method{
		"Blik": payments.MethodBLIK, "Credit Card": payments.MethodCard,
		"FastTransfers": payments.MethodPayByLink, "eTransfer": payments.MethodPayByLink,
		"TraditionalTransfer": payments.MethodBankTransfer, "Wallet": payments.MethodWallet,
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range out.Data {
		p.methodOf[x.ID] = groups[x.Group]
	}
	p.methodOf[id] = p.methodOf[id] // an id not in the list isn't asked for again
	return p.methodOf[id]
}

// Payment is where a payment stands. Paid means verified; what is refunded is
// asked of P24, since the panel can refund too.
func (p *Provider) Payment(ctx context.Context, id string) (payments.Payment, error) {
	rec, ok := p.st.get(id)
	if !ok || (rec.Token == "" && rec.Failed == nil) {
		return payments.Payment{}, fmt.Errorf("payment %s: %w", id, payments.ErrNotFound)
	}
	pay := rec.payment()
	if rec.Verified == nil {
		return pay, nil
	}
	rs, err := p.refundsAt(ctx, rec.OrderID)
	if err != nil {
		return payments.Payment{}, err
	}
	var done int64
	for _, r := range rs {
		if r.Status == refundDone {
			done += r.Amount
		}
	}
	return rec.paid(done), nil
}

// CancelSubscription forgets the buyer's card: P24's documents list no call
// that ends a card reference. A second cancel answers the same.
func (p *Provider) CancelSubscription(_ context.Context, id string) (payments.Subscription, error) {
	rec, ok := p.st.bySubscription(id)
	if !ok {
		return payments.Subscription{}, fmt.Errorf("subscription %s: %w", id, payments.ErrNotFound)
	}
	defer p.st.lock(rec.Session)()
	rec, _ = p.st.get(rec.Session)
	rec.CardRef, rec.CardEnded = "", true
	if err := p.st.save(rec); err != nil {
		return payments.Subscription{}, err
	}
	return payments.Subscription{
		ID: id, State: payments.SubscriptionCancelled, Price: rec.Amount, Interval: rec.Interval, Reference: rec.Reference,
	}, nil
}

func isNotFound(err error) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}
