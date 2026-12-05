package payments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kacperwerema/dark-factory/internal/jsonfile"
)

// Renewals the kit runs (docs/payments.md#renewals): for a provider that
// doesn't charge a subscription's next period by itself. Each subscription
// is one file. An attempt is on disk before its charge is sent, and its key
// follows from the subscription, the period and the attempt, so a restart
// neither loses a charge nor sends a second one.

// RenewalsConfig is payments.yaml's renewals: block.
type RenewalsConfig struct {
	// RetryDays are the retries, in days after the first try; 3 and 6 by
	// default. An unapproved BLIK charge may stay pending 72 hours.
	RetryDays []int `yaml:"retry_days"`
	// GraceDays after the first try an unpaid subscription ends; 9 by default.
	GraceDays int `yaml:"grace_days"`
}

func (rc *RenewalsConfig) defaults() {
	if rc.RetryDays == nil {
		rc.RetryDays = []int{3, 6}
	}
	if rc.GraceDays == 0 {
		rc.GraceDays = 9
	}
}

func (rc RenewalsConfig) problems() []Problem {
	rc.defaults()
	var ps []Problem
	last := 0
	for _, d := range rc.RetryDays {
		if d <= last {
			ps = append(ps, Problem{"renewals.retry_days", fmt.Sprintf("wants ascending days of 1 or more, got %v", rc.RetryDays)})
			break
		}
		last = d
	}
	if rc.GraceDays <= last || rc.GraceDays > 27 {
		ps = append(ps, Problem{"renewals.grace_days", fmt.Sprintf("wants more than the last retry (%d) and at most 27 (a month's period), got %d", last, rc.GraceDays)})
	}
	return ps
}

// End reasons (Subscription.EndReason).
const (
	EndCancelled           = "cancelled"
	EndCancelledAtProvider = "cancelled_at_provider"
	EndPaymentFailed       = "payment_failed"
	// EndPaymentUnresolved: the grace ended while a charge was unresolved.
	EndPaymentUnresolved = "payment_unresolved"
	EndMandateExpired    = "mandate_expired"
)

// UnresolvedAfter is how long a renewal charge may stay neither paid nor
// failed at the provider before the subscription shows it as unresolved: an
// unapproved BLIK charge may stay pending 72 hours. Unresolved is not
// failed: the provider may still take the money, so no other charge is sent
// for the period until it says paid or failed.
const UnresolvedAfter = 72 * time.Hour

// Attempt states.
const (
	attemptStarted = "started" // on disk; the outcome is unknown
	attemptPending = "pending" // the provider has it; the buyer or bank has not answered
	attemptPaid    = "paid"
	attemptFailed  = "failed"
	attemptClosed  = "closed" // never reached the provider, and never will
)

type attempt struct {
	Key       string     `json:"key"`
	Period    int        `json:"period"`
	State     string     `json:"state"`
	PaymentID string     `json:"payment_id,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	SettledAt *time.Time `json:"settled_at,omitempty"`
}

func (a attempt) open() bool { return a.State == attemptStarted || a.State == attemptPending }

// subRecord is a subscription on disk.
type subRecord struct {
	Subscription
	// Anchor is when the first payment went through: every due date counts
	// from it, so month ends don't drift.
	Anchor *time.Time `json:"anchor,omitempty"`
	// Period is the last paid one; the checkout paid period 0.
	Period   int       `json:"period"`
	Attempts []attempt `json:"attempts,omitempty"`
	// Outbox is what the app has not accepted yet, oldest first.
	Outbox []Event `json:"outbox,omitempty"`
	// Revoke: the provider still has to be told that it ended.
	Revoke bool `json:"revoke,omitempty"`
}

func (r *subRecord) ended() bool {
	return r.State == SubscriptionCancelled || r.State == SubscriptionUnpaid
}

func (r *subRecord) openAttempt() *attempt {
	for i := range r.Attempts {
		if r.Attempts[i].open() {
			return &r.Attempts[i]
		}
	}
	return nil
}

// graceOver: the failed period's grace has ended, so nothing more is charged
// for it, a retry already planned included.
func (r *subRecord) graceOver(now time.Time) bool {
	return r.State == SubscriptionPastDue && r.GraceUntil != nil && !now.Before(*r.GraceUntil)
}

// tries lists a period's attempts that were sent.
func (r *subRecord) tries(period int) []attempt {
	var out []attempt
	for _, a := range r.Attempts {
		if a.Period == period && a.State != attemptClosed {
			out = append(out, a)
		}
	}
	return out
}

// Renewals is the schedule of every subscription the kit renews.
type Renewals struct {
	Charger MandateCharger
	// Dir holds one <subscription id>.json each.
	Dir       string
	RetryDays []int
	GraceDays int
	// Now is the schedule's clock; time.Now by default.
	Now func() time.Time
	// PollEvery is how often a pending charge is looked up, beside its webhook.
	PollEvery time.Duration
	// CallTimeout bounds one call to the provider.
	CallTimeout time.Duration

	mu     sync.Mutex // the records
	tickMu sync.Mutex // one Tick at a time
	// charging is held over a charge call, per subscription: a cancel waits
	// for it, so none is sent after the cancel is on disk.
	charging sync.Map
	polled   sync.Map // charge key → time.Time
}

// NewRenewals is the schedule for p, nil when p's provider renews by itself.
func NewRenewals(p Provider, rc *RenewalsConfig, stateDir string) (*Renewals, error) {
	by := p.Capabilities().Renewals
	switch by {
	case "", RenewalsProvider:
		if rc != nil {
			return nil, fmt.Errorf("renewals: %s runs renewals itself, so the block does nothing: remove it", p.Name())
		}
		return nil, nil
	case RenewalsApp:
	default:
		return nil, fmt.Errorf("provider %s: renewals %q is not provider or app", p.Name(), by)
	}
	ch, ok := p.(MandateCharger)
	if !ok {
		return nil, fmt.Errorf("provider %s says renewals: app but has no MandateCharger (docs/payments.md#renewals)", p.Name())
	}
	var c RenewalsConfig
	if rc != nil {
		c = *rc
	}
	c.defaults()
	return &Renewals{
		Charger: ch, Dir: filepath.Join(stateDir, "subscriptions"), RetryDays: c.RetryDays, GraceDays: c.GraceDays,
		PollEvery: 15 * time.Minute, CallTimeout: 30 * time.Second,
	}, nil
}

func (r *Renewals) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *Renewals) path(id string) string {
	return filepath.Join(r.Dir, unsafeName.ReplaceAllString(id, "_")+".json")
}

// load reads a record; the caller holds r.mu. A file that doesn't parse is
// an error, never an empty record: it would be written over.
func (r *Renewals) load(id string) (*subRecord, error) {
	data, err := os.ReadFile(r.path(id))
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("subscription %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	var rec subRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, fmt.Errorf("subscription %s: %s: %w", id, r.path(id), err)
	}
	if rec.ID != id {
		return nil, fmt.Errorf("subscription %s: %s holds %s", id, r.path(id), rec.ID)
	}
	return &rec, nil
}

func (r *Renewals) save(rec *subRecord) error {
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return err
	}
	return jsonfile.Write(r.path(rec.ID), rec, 0o600)
}

// update loads id, runs f and saves when f says so, all under r.mu.
func (r *Renewals) update(id string, f func(*subRecord) bool) (Subscription, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, err := r.load(id)
	if err != nil {
		return Subscription{}, err
	}
	if f(rec) {
		if err := r.save(rec); err != nil {
			return Subscription{}, err
		}
	}
	return rec.Subscription, nil
}

// Subscription is where a subscription stands.
func (r *Renewals) Subscription(id string) (Subscription, error) {
	return r.update(id, func(*subRecord) bool { return false })
}

// open records a subscription at its checkout; a repeated checkout keeps
// the first record.
func (r *Renewals) open(req CheckoutRequest, co Checkout, consentID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.load(co.SubscriptionID); !errors.Is(err, ErrNotFound) {
		return err
	}
	return r.save(&subRecord{Subscription: Subscription{
		ID: co.SubscriptionID, State: SubscriptionPending, Price: req.Total(), Interval: req.Interval,
		Reference: req.Reference, ConsentID: consentID,
	}})
}

// Due is when period n of a subscription anchored at t starts: n months or
// years later at the same time of day, on the month's last day when it has
// no such day.
func Due(anchor time.Time, iv Interval, n int) time.Time {
	t := anchor.UTC()
	months := n
	if iv == IntervalYear {
		months = 12 * n
	}
	first := time.Date(t.Year(), t.Month(), 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC).AddDate(0, months, 0)
	if last := first.AddDate(0, 1, -1).Day(); t.Day() > last {
		return first.AddDate(0, 0, last-1)
	}
	return first.AddDate(0, 0, t.Day()-1)
}

func at(t time.Time) *time.Time { return &t }

// observe reads a provider event before it goes to the app. absorbed: it is
// about a charge the kit started or a cancel, so the kit sends its own event
// (in id's outbox) instead.
func (r *Renewals) observe(ev *Event) (id string, absorbed bool, err error) {
	if p := ev.Payment; p != nil && p.ChargeKey != "" {
		switch ev.Type {
		case EventPaymentPaid, EventPaymentFailed, EventSubscriptionRenewed:
			id = keySubscription(p.ChargeKey)
			err := r.settle(id, p.ChargeKey, *p)
			if errors.Is(err, ErrNotFound) {
				return "", false, nil // no such charge on disk: the app hears of the money as it came
			}
			return id, true, err
		}
		return "", false, nil
	}
	if ev.Subscription == nil {
		return "", false, nil
	}
	id = ev.Subscription.ID
	switch ev.Type {
	case EventPaymentPaid:
		sub, err := r.activate(ev)
		if err != nil {
			return "", false, err
		}
		ev.Subscription = &sub
	case EventSubscriptionCancelled:
		_, err := r.end(id, SubscriptionCancelled, EndCancelledAtProvider)
		if errors.Is(err, ErrNotFound) {
			return "", false, nil // not one of ours: the app hears it as it came
		}
		return id, true, err
	}
	return id, false, nil
}

// activate starts the schedule on the first payment; a repeat changes nothing.
func (r *Renewals) activate(ev *Event) (Subscription, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, err := r.load(ev.Subscription.ID)
	if errors.Is(err, ErrNotFound) {
		s := *ev.Subscription
		s.State = SubscriptionPending
		rec, err = &subRecord{Subscription: s}, nil
	}
	if err != nil {
		return Subscription{}, err
	}
	if rec.Anchor != nil {
		return rec.Subscription, nil
	}
	paid := ev.Occurred
	if paid.IsZero() {
		paid = r.now()
	}
	rec.Anchor = at(paid.UTC())
	if rec.Mandate = ev.Subscription.Mandate; rec.Mandate == nil {
		rec.Mandate = &Mandate{ID: rec.ID}
	}
	next := Due(*rec.Anchor, rec.Interval, 1)
	rec.PaidUntil = at(next)
	if rec.State == SubscriptionPending { // a cancelled one stays cancelled
		rec.State, rec.NextChargeAt = SubscriptionActive, at(next)
	}
	return rec.Subscription, r.save(rec)
}

// end stops a subscription for good; one that already ended stays as it is.
func (r *Renewals) end(id string, st SubscriptionState, reason string) (Subscription, error) {
	return r.update(id, func(rec *subRecord) bool {
		if rec.ended() {
			return false
		}
		r.endRecord(rec, st, reason)
		return true
	})
}

func (r *Renewals) endRecord(rec *subRecord, st SubscriptionState, reason string) {
	rec.State, rec.EndReason, rec.NextChargeAt, rec.GraceUntil = st, reason, nil, nil
	rec.Revoke = reason != EndCancelledAtProvider
	typ, id := EventSubscriptionCancelled, "kit-cancelled-"+rec.ID
	if st == SubscriptionUnpaid {
		typ, id = EventSubscriptionUnpaid, "kit-unpaid-"+rec.ID
	}
	r.queue(rec, typ, id, nil)
}

func (r *Renewals) queue(rec *subRecord, typ EventType, id string, p *Payment) {
	s := rec.Subscription
	rec.Outbox = append(rec.Outbox, Event{ID: id, Type: typ, Occurred: r.now(), Reference: rec.Reference, Subscription: &s, Payment: p})
}

// chargeKey names attempt n of a period. Deterministic: the same attempt
// always asks the provider for the same charge.
func chargeKey(id string, period, n int) string { return fmt.Sprintf("%s/%d/%d", id, period, n) }

// keySubscription is the subscription a charge key names.
func keySubscription(key string) string {
	for range 2 {
		i := strings.LastIndexByte(key, '/')
		if i < 0 {
			return key
		}
		key = key[:i]
	}
	return key
}

// settle takes a charge's outcome from the call, the webhook or the lookup.
// The first outcome counts and a repeat is ignored, except that paid is
// never dropped: money that moved is always reported.
func (r *Renewals) settle(id, key string, p Payment) error {
	known := false
	_, err := r.update(id, func(rec *subRecord) bool {
		var a *attempt
		for i := range rec.Attempts {
			if rec.Attempts[i].Key == key {
				a = &rec.Attempts[i]
			}
		}
		known = a != nil
		if a == nil || a.State == attemptPaid {
			return false
		}
		now := r.now()
		p.ChargeKey, p.SubscriptionID = key, rec.ID
		switch p.State {
		case PaymentPaid, PaymentPartiallyRefunded, PaymentRefunded:
			a.State, a.PaymentID, a.SettledAt = attemptPaid, p.ID, at(now)
			rec.UnresolvedSince = nil
			if a.Period > rec.Period {
				rec.Period = a.Period
				rec.PaidUntil = at(Due(*rec.Anchor, rec.Interval, a.Period+1))
			}
			if !rec.ended() {
				rec.State, rec.GraceUntil, rec.NextChargeAt = SubscriptionActive, nil, rec.PaidUntil
			}
			// With the state as it is: renewed on a cancelled one tells the
			// app that a charge was already under way.
			r.queue(rec, EventSubscriptionRenewed, "kit-renewed-"+key, &p)
		case PaymentFailed:
			if !a.open() {
				return false
			}
			a.State, a.PaymentID, a.SettledAt = attemptFailed, p.ID, at(now)
			rec.UnresolvedSince = nil
			if rec.ended() {
				return true
			}
			r.pastDue(rec, a.Period, now)
			r.queue(rec, EventSubscriptionPastDue, "kit-pastdue-"+key, &p)
		default:
			if a.State == attemptPending && a.PaymentID == p.ID || !a.open() {
				return false
			}
			a.State, a.PaymentID = attemptPending, p.ID
		}
		return true
	})
	if err == nil && !known {
		return fmt.Errorf("charge %s: %w", key, ErrNotFound)
	}
	return err
}

// pastDue plans the next retry after a period's try failed, or none after
// the last. Days count from the first try. A retry whose day has passed
// (a charge that stayed pending, a kit that was down) waits one more day.
func (r *Renewals) pastDue(rec *subRecord, period int, now time.Time) {
	tries := rec.tries(period)
	base := tries[0].StartedAt
	rec.State = SubscriptionPastDue
	rec.GraceUntil = at(base.AddDate(0, 0, r.GraceDays))
	rec.NextChargeAt = nil
	if n := len(tries); n <= len(r.RetryDays) {
		next := base.AddDate(0, 0, r.RetryDays[n-1])
		if !next.After(now) {
			next = now.AddDate(0, 0, 1)
		}
		if next.Before(*rec.GraceUntil) { // a later one would never be sent
			rec.NextChargeAt = at(next)
		}
	}
}

// begin writes the next attempt to disk when one is due, and returns the
// charge to send: nil when there is nothing to do. The check that the
// subscription may be charged and the write are one step.
func (r *Renewals) begin(id string, logf func(string, ...any)) (*ChargeRequest, error) {
	var out *ChargeRequest
	_, err := r.update(id, func(rec *subRecord) bool {
		now := r.now()
		if rec.ended() || rec.Anchor == nil {
			return false
		}
		if o := rec.openAttempt(); o != nil {
			return r.waiting(rec, o, now)
		}
		if rec.graceOver(now) {
			r.endRecord(rec, SubscriptionUnpaid, EndPaymentFailed)
			return true
		}
		if rec.NextChargeAt == nil {
			return false
		}
		if now.Before(*rec.NextChargeAt) {
			return false
		}
		if e := rec.Mandate.ExpiresAt; e != nil && !now.Before(*e) {
			r.endRecord(rec, SubscriptionUnpaid, EndMandateExpired)
			return true
		}
		period := rec.Period + 1
		if rec.State == SubscriptionPastDue {
			period = rec.Attempts[len(rec.Attempts)-1].Period
		} else {
			for !now.Before(Due(*rec.Anchor, rec.Interval, period+1)) {
				logf("subscription %s: period %d (due %s) was missed and is not charged", id, period, Due(*rec.Anchor, rec.Interval, period).Format(time.DateOnly))
				period++
			}
		}
		a := attempt{Key: chargeKey(id, period, len(rec.tries(period))+1), Period: period, State: attemptStarted, StartedAt: now}
		rec.Attempts = append(rec.Attempts, a)
		out = r.request(rec, a.Key)
		return true
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// waiting is a tick while a charge is open: nothing else is sent. Past
// UnresolvedAfter the subscription shows it as unresolved, past_due with
// the grace from the period's first try; at the grace's end it is unpaid.
// The charge is still looked up, and a late outcome is settled.
func (r *Renewals) waiting(rec *subRecord, o *attempt, now time.Time) bool {
	changed := false
	if rec.UnresolvedSince == nil && !now.Before(o.StartedAt.Add(UnresolvedAfter)) {
		rec.UnresolvedSince = at(o.StartedAt)
		if rec.State != SubscriptionPastDue {
			rec.State = SubscriptionPastDue
			rec.GraceUntil = at(rec.tries(o.Period)[0].StartedAt.AddDate(0, 0, r.GraceDays))
		}
		rec.NextChargeAt = nil
		var p *Payment
		if o.PaymentID != "" {
			p = &Payment{ID: o.PaymentID, State: PaymentPending, Amount: rec.Price, Reference: rec.Reference, SubscriptionID: rec.ID, ChargeKey: o.Key}
		}
		r.queue(rec, EventSubscriptionUnresolved, "kit-unresolved-"+o.Key, p)
		changed = true
	}
	if rec.UnresolvedSince != nil && rec.graceOver(now) {
		r.endRecord(rec, SubscriptionUnpaid, EndPaymentUnresolved)
		changed = true
	}
	return changed
}

func (r *Renewals) request(rec *subRecord, key string) *ChargeRequest {
	return &ChargeRequest{SubscriptionID: rec.ID, MandateID: rec.Mandate.ID, Amount: rec.Price, Reference: rec.Reference, Key: key}
}

func (r *Renewals) chargeLock(id string) func() {
	m, _ := r.charging.LoadOrStore(id, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// charge sends q and settles its answer; an error leaves the attempt open
// and the next tick looks it up.
func (r *Renewals) charge(ctx context.Context, q *ChargeRequest) error {
	// A stopping kit lets the call end: its outcome is worth more than the wait.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.CallTimeout)
	defer cancel()
	p, err := r.Charger.ChargeMandate(ctx, *q)
	if err != nil {
		return fmt.Errorf("charge %s: outcome unknown: %w", q.Key, err)
	}
	return r.settle(q.SubscriptionID, q.Key, p)
}

// resolve settles an attempt whose outcome isn't known yet: looked up by
// key, and sent again under the same key only when the provider never got
// it and the subscription may still be charged.
func (r *Renewals) resolve(ctx context.Context, id string) error {
	var a attempt
	var q *ChargeRequest
	over := false // ended, or its grace has: it may not be charged any more
	if _, err := r.update(id, func(rec *subRecord) bool {
		if o := rec.openAttempt(); o != nil {
			a, q, over = *o, r.request(rec, o.Key), rec.ended() || rec.graceOver(r.now())
		}
		return false
	}); err != nil || q == nil {
		return err
	}
	if a.State == attemptPending {
		if t, ok := r.polled.Load(a.Key); ok && r.now().Sub(t.(time.Time)) < r.PollEvery {
			return nil
		}
		r.polled.Store(a.Key, r.now())
	}
	lctx, cancel := context.WithTimeout(ctx, r.CallTimeout)
	p, err := r.Charger.ChargeByKey(lctx, a.Key)
	cancel()
	switch {
	case err == nil:
		return r.settle(id, a.Key, p)
	case !errors.Is(err, ErrNotFound):
		return fmt.Errorf("look up charge %s: %w", a.Key, err)
	case a.State == attemptPending:
		return fmt.Errorf("charge %s: pending as %s, but the provider doesn't know its key", a.Key, a.PaymentID)
	case over:
		_, err := r.update(id, func(rec *subRecord) bool {
			if o := rec.openAttempt(); o != nil && o.Key == a.Key && o.State == attemptStarted {
				o.State = attemptClosed
				return true
			}
			return false
		})
		return err
	}
	return r.charge(ctx, q)
}

func (r *Renewals) ids() ([]string, error) {
	es, err := os.ReadDir(r.Dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range es {
		if filepath.Ext(e.Name()) != ".json" {
			continue
		}
		var rec struct {
			ID string `json:"id"`
		}
		data, err := os.ReadFile(filepath.Join(r.Dir, e.Name()))
		if err != nil || json.Unmarshal(data, &rec) != nil || rec.ID == "" {
			ids = append(ids, strings.TrimSuffix(e.Name(), ".json")) // load reports it
			continue
		}
		ids = append(ids, rec.ID)
	}
	return ids, nil
}

// Tick hands the app the events the adapter holds, then does what is due for
// every subscription; a problem with one is logged and the next is still done.
func (s *Service) Tick(ctx context.Context) {
	s.drain(ctx)
	r := s.Renewals
	if r == nil {
		return
	}
	r.tickMu.Lock()
	defer r.tickMu.Unlock()
	ids, err := r.ids()
	if err != nil {
		s.logf("renewals: %v", err)
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if err := s.tickOne(ctx, id); err != nil {
			s.logf("renewals: %v", err)
		}
		s.flush(ctx, id)
		s.revoke(ctx, id)
	}
}

func (s *Service) tickOne(ctx context.Context, id string) error {
	r := s.Renewals
	defer r.chargeLock(id)()
	if err := r.resolve(ctx, id); err != nil {
		return err
	}
	q, err := r.begin(id, s.logf)
	if err != nil || q == nil {
		return err
	}
	return r.charge(ctx, q)
}

// flush sends id's outbox to the app, in order; what the app doesn't take
// stays for the next tick.
func (s *Service) flush(ctx context.Context, id string) {
	r := s.Renewals
	var box []Event
	if _, err := r.update(id, func(rec *subRecord) bool { box = rec.Outbox; return false }); err != nil {
		return // tickOne reported it
	}
	for _, ev := range box {
		if _, err := s.send(ctx, ev); err != nil {
			s.logf("renewals: event %s not delivered yet: %v", ev.ID, err)
			return
		}
		if _, err := r.update(id, func(rec *subRecord) bool {
			for i := range rec.Outbox {
				if rec.Outbox[i].ID == ev.ID {
					rec.Outbox = append(rec.Outbox[:i], rec.Outbox[i+1:]...)
					return true
				}
			}
			return false
		}); err != nil {
			s.logf("renewals: event %s delivered, not taken off: %v", ev.ID, err)
			return
		}
	}
}

// revoke tells the provider that an ended subscription's mandate ends too;
// the kit has already stopped charging it.
func (s *Service) revoke(ctx context.Context, id string) {
	r := s.Renewals
	due := false
	if _, err := r.update(id, func(rec *subRecord) bool { due = rec.Revoke; return false }); err != nil || !due {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, r.CallTimeout)
	_, err := s.Provider.CancelSubscription(cctx, id)
	cancel()
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.logf("renewals: subscription %s ended here, the provider wasn't told yet: %v", id, err)
		return
	}
	if _, err := r.update(id, func(rec *subRecord) bool { rec.Revoke = false; return true }); err != nil {
		s.logf("renewals: %v", err)
	}
}

// cancelRenewals cancels a subscription the kit renews: on disk first, so
// nothing is charged after it whatever the provider answers.
func (s *Service) cancelRenewals(ctx context.Context, id string) (Subscription, error) {
	unlock := s.Renewals.chargeLock(id)
	sub, err := s.Renewals.end(id, SubscriptionCancelled, EndCancelled)
	unlock()
	if err != nil {
		return sub, err
	}
	s.flush(ctx, id)
	s.revoke(ctx, id)
	return sub, nil
}

// RunTicks ticks every d until ctx ends, when there is anything to do on one:
// renewals the kit runs, or an adapter that holds events.
func (s *Service) RunTicks(ctx context.Context, d time.Duration) {
	if _, holds := s.Provider.(PendingEvents); !holds && s.Renewals == nil {
		return
	}
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
