package standin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/payments"
	"github.com/kacperwerema/dark-factory/internal/payments/paymentstest"
	"github.com/kacperwerema/dark-factory/internal/payments/standin"
)

// rkit is the kit on a provider that doesn't start renewals, with a clock
// the test moves for the schedule (signatures keep the real one).
type rkit struct {
	*kit
	a   standin.AppRenewed
	mu  sync.Mutex
	now time.Time
}

func (k *rkit) clock() time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.now
}

func (k *rkit) set(t time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.now = t
}

func (k *rkit) restart() {
	k.t.Helper()
	k.kit.restart()
	r, err := payments.NewRenewals(k.a, nil, k.state)
	if err != nil {
		k.t.Fatal(err)
	}
	r.Now = k.clock
	k.svc.Provider, k.svc.Renewals = k.a, r
	k.sw.h = k.svc.Handler()
}

func (k *rkit) tick(at time.Time) {
	k.set(at)
	k.svc.Tick(context.Background())
}

func (k *rkit) sub(id string) payments.Subscription {
	k.t.Helper()
	var s payments.Subscription
	if code := k.api("GET", "/v1/subscriptions/"+id, nil, &s); code != 200 {
		k.t.Fatalf("GET subscription: %d", code)
	}
	return s
}

func (k *rkit) want(id string, st payments.SubscriptionState, charges, renewed, pastDue, unpaid int) {
	k.t.Helper()
	if got := k.sub(id).State; got != st {
		k.t.Errorf("state = %s, want %s", got, st)
	}
	if got := k.a.Charges(); got != charges {
		k.t.Errorf("%d charge(s) at the provider, want %d", got, charges)
	}
	for typ, n := range map[payments.EventType]int{
		payments.EventSubscriptionRenewed: renewed, payments.EventSubscriptionPastDue: pastDue, payments.EventSubscriptionUnpaid: unpaid,
	} {
		if got := k.app.count(typ); got != n {
			k.t.Errorf("the app got %s %d time(s), want %d", typ, got, n)
		}
	}
	if n := k.app.count(payments.EventPaymentPaid); n != 1 {
		k.t.Errorf("the app got payment.paid %d times, want the checkout's one", n)
	}
}

// subscribed is a kit with one monthly subscription paid on 31 Jan 2026.
func subscribed(t *testing.T) (*rkit, string, time.Time) {
	t.Helper()
	k := &rkit{kit: newKit(t), now: time.Date(2026, 1, 31, 10, 0, 0, 0, time.UTC)}
	k.a = standin.NewAppRenewed("test-webhook-secret", k.url+"/v1/webhooks/standin")
	k.a.PublicURL = k.url
	k.p = k.a.Provider
	k.restart()
	req := order("sub-1", 2900)
	req.Mode, req.Interval = payments.ModeSubscription, payments.IntervalMonth
	co := k.checkout(req)
	if s := k.sub(co.SubscriptionID); s.State != payments.SubscriptionPending {
		t.Fatalf("before paying: %s", s.State)
	}
	k.buyer(co, "pay", payments.MethodBLIK)
	// The stand-in stamps the real time: pin the anchor to the test's clock.
	path := filepath.Join(k.state, "subscriptions", co.SubscriptionID+".json")
	var rec map[string]any
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	due := time.Date(2026, 2, 28, 10, 0, 0, 0, time.UTC)
	rec["anchor"], rec["paid_until"], rec["next_charge_at"] = k.now, due, due
	data, _ = json.Marshal(rec)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return k, co.SubscriptionID, due
}

func days(t time.Time, n int) time.Time { return t.AddDate(0, 0, n) }

// TestRenewalLifecycle: renewed on the due date, retried when it fails and
// then unpaid, never charged once it ended.
func TestRenewalLifecycle(t *testing.T) {
	t.Run("renews on each due date, once", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.tick(due.Add(-time.Minute))
		k.want(id, payments.SubscriptionActive, 0, 0, 0, 0)
		k.tick(due)
		k.tick(due.Add(time.Minute))
		k.want(id, payments.SubscriptionActive, 1, 1, 0, 0)
		e := lastEvent(t, k.app, payments.EventSubscriptionRenewed)
		if e.Payment == nil || e.Payment.State != payments.PaymentPaid || e.Payment.Amount.Amount != 2900 || e.Invoice == nil || e.Reference != "sub-1" {
			t.Errorf("subscription.renewed = %+v, payment %+v", e, e.Payment)
		}
		march := time.Date(2026, 3, 31, 10, 0, 0, 0, time.UTC)
		if s := k.sub(id); s.NextChargeAt == nil || !s.NextChargeAt.Equal(march) || !s.PaidUntil.Equal(march) {
			t.Errorf("after February the next is %v, want 31 March (no drift)", s.NextChargeAt)
		}
		k.tick(march.Add(-time.Minute))
		k.want(id, payments.SubscriptionActive, 1, 1, 0, 0)
		k.tick(march)
		k.want(id, payments.SubscriptionActive, 2, 2, 0, 0)
	})
	t.Run("a failed renewal retries, then is unpaid", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.a.Next(standin.Declined, standin.Declined, standin.Declined)
		k.tick(due)
		k.want(id, payments.SubscriptionPastDue, 1, 0, 1, 0)
		e := lastEvent(t, k.app, payments.EventSubscriptionPastDue)
		if e.Payment == nil || e.Payment.FailureReason == "" || e.Subscription.NextChargeAt == nil || !e.Subscription.NextChargeAt.Equal(days(due, 3)) {
			t.Errorf("past_due = %+v / %+v", e.Payment, e.Subscription)
		}
		k.tick(days(due, 2))
		k.want(id, payments.SubscriptionPastDue, 1, 0, 1, 0)
		k.tick(days(due, 3))
		k.tick(days(due, 6))
		k.want(id, payments.SubscriptionPastDue, 3, 0, 3, 0)
		k.tick(days(due, 8))
		k.want(id, payments.SubscriptionPastDue, 3, 0, 3, 0)
		k.tick(days(due, 9))
		k.want(id, payments.SubscriptionUnpaid, 3, 0, 3, 1)
		k.tick(days(due, 70))
		k.want(id, payments.SubscriptionUnpaid, 3, 0, 3, 1)
		if s := k.sub(id); s.EndReason != payments.EndPaymentFailed {
			t.Errorf("end_reason = %q", s.EndReason)
		}
	})
	t.Run("a retry that pays makes it active on the old dates", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.a.Next(standin.Declined)
		k.tick(due)
		k.tick(days(due, 3))
		k.want(id, payments.SubscriptionActive, 2, 1, 1, 0)
		if s := k.sub(id); s.NextChargeAt.Day() != 31 || s.GraceUntil != nil {
			t.Errorf("after the retry: next %v, grace %v", s.NextChargeAt, s.GraceUntil)
		}
	})
	t.Run("pending 72 hours", func(t *testing.T) {
		for _, approve := range []bool{true, false} {
			k, id, due := subscribed(t)
			k.a.Next(standin.Pending)
			k.tick(due)
			k.tick(days(due, 3).Add(-time.Minute)) // under UnresolvedAfter
			k.want(id, payments.SubscriptionActive, 1, 0, 0, 0)
			pay, err := k.a.ChargeByKey(context.Background(), id+"/1/1")
			if err != nil {
				t.Fatal(err)
			}
			if approve {
				k.a.Approve(pay.ID)
				k.want(id, payments.SubscriptionActive, 1, 1, 0, 0)
				continue
			}
			k.set(days(due, 3)) // timed out on the retry day: the retry waits one more
			k.a.TimeOut(pay.ID)
			k.want(id, payments.SubscriptionPastDue, 1, 0, 1, 0)
			k.tick(days(due, 3).Add(time.Minute))
			k.want(id, payments.SubscriptionPastDue, 1, 0, 1, 0)
			k.tick(days(due, 4))
			k.want(id, payments.SubscriptionActive, 2, 1, 1, 0)
		}
	})
	t.Run("pending past 72 hours is unresolved, never charged again", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.a.Next(standin.Pending)
		k.tick(due)
		k.tick(days(due, 3))
		k.want(id, payments.SubscriptionPastDue, 1, 0, 0, 0)
		s := k.sub(id)
		if k.app.count(payments.EventSubscriptionUnresolved) != 1 || s.UnresolvedSince == nil || !s.UnresolvedSince.Equal(due) ||
			s.GraceUntil == nil || !s.GraceUntil.Equal(days(due, 9)) || s.NextChargeAt != nil {
			t.Errorf("at 72 hours: %d unresolved, since %v, grace %v, next %v", k.app.count(payments.EventSubscriptionUnresolved), s.UnresolvedSince, s.GraceUntil, s.NextChargeAt)
		}
		for _, d := range []int{4, 6, 7} { // the retry days pass
			k.tick(days(due, d))
		}
		k.want(id, payments.SubscriptionPastDue, 1, 0, 0, 0)
		k.tick(days(due, 9).Add(-time.Second))
		k.want(id, payments.SubscriptionPastDue, 1, 0, 0, 0)
		k.tick(days(due, 9))
		k.want(id, payments.SubscriptionUnpaid, 1, 0, 0, 1)
		if s := k.sub(id); s.EndReason != payments.EndPaymentUnresolved || k.app.count(payments.EventSubscriptionUnresolved) != 1 {
			t.Errorf("end_reason = %q, %d unresolved", s.EndReason, k.app.count(payments.EventSubscriptionUnresolved))
		}
		// Paid after the grace: settled once, reported on the ended
		// subscription, and nothing more is charged.
		pay, err := k.a.ChargeByKey(context.Background(), id+"/1/1")
		if err != nil {
			t.Fatal(err)
		}
		if err := k.a.Approve(pay.ID); err != nil {
			t.Fatal(err)
		}
		k.tick(days(due, 10))
		k.tick(days(due, 40))
		k.want(id, payments.SubscriptionUnpaid, 1, 1, 0, 1)
		if e := lastEvent(t, k.app, payments.EventSubscriptionRenewed); e.Subscription.State != payments.SubscriptionUnpaid || e.Payment.ID != pay.ID {
			t.Errorf("renewed: %s, payment %s", e.Subscription.State, e.Payment.ID)
		}
	})
	t.Run("a charge that failed while unresolved retries on the plan", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.a.Next(standin.Pending)
		k.tick(due)
		k.tick(days(due, 4))
		pay, err := k.a.ChargeByKey(context.Background(), id+"/1/1")
		if err != nil {
			t.Fatal(err)
		}
		k.a.TimeOut(pay.ID)
		k.want(id, payments.SubscriptionPastDue, 1, 0, 1, 0)
		// Day 3 has passed: the retry is a day after the failure.
		if s := k.sub(id); s.UnresolvedSince != nil || s.NextChargeAt == nil || !s.NextChargeAt.Equal(days(due, 5)) {
			t.Errorf("after the failure: unresolved since %v, next %v", s.UnresolvedSince, s.NextChargeAt)
		}
		k.tick(days(due, 5))
		k.want(id, payments.SubscriptionActive, 2, 1, 1, 0)
	})
	t.Run("a planned retry is not charged after the grace", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.a.Next(standin.Declined)
		k.tick(due)
		k.want(id, payments.SubscriptionPastDue, 1, 0, 1, 0)
		k.restart() // down from day 0 to day 12: the day 3 and day 6 retries never ran
		k.tick(days(due, 12))
		k.want(id, payments.SubscriptionUnpaid, 1, 0, 1, 1)
		if s := k.sub(id); s.EndReason != payments.EndPaymentFailed {
			t.Errorf("end_reason = %q", s.EndReason)
		}
		k.tick(days(due, 13))
		k.want(id, payments.SubscriptionUnpaid, 1, 0, 1, 1)
	})
	t.Run("the grace's last moment still charges, its end does not", func(t *testing.T) {
		for _, c := range []struct {
			at      time.Duration
			state   payments.SubscriptionState
			charges int
			renewed int
			unpaid  int
		}{{-time.Second, payments.SubscriptionActive, 2, 1, 0}, {0, payments.SubscriptionUnpaid, 1, 0, 1}} {
			k, id, due := subscribed(t)
			k.a.Next(standin.Declined)
			k.tick(due)
			k.tick(days(due, 9).Add(c.at))
			k.want(id, c.state, c.charges, c.renewed, 1, c.unpaid)
		}
	})
	t.Run("no retry is planned past the grace", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.a.Next(standin.Pending)
		k.tick(due)
		pay, err := k.a.ChargeByKey(context.Background(), id+"/1/1")
		if err != nil {
			t.Fatal(err)
		}
		k.set(days(due, 8).Add(time.Hour)) // its retry would be on day 9 + 1 h
		k.a.TimeOut(pay.ID)
		if s := lastEvent(t, k.app, payments.EventSubscriptionPastDue).Subscription; s.NextChargeAt != nil {
			t.Errorf("past_due names a retry on %v, after the grace until %v", s.NextChargeAt, s.GraceUntil)
		}
		k.tick(days(due, 9))
		k.want(id, payments.SubscriptionUnpaid, 1, 0, 1, 1)
	})
	t.Run("a retry that never left is not sent after the grace", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.a.Next(standin.Declined, standin.Down)
		k.tick(due)
		k.tick(days(due, 3)) // on disk, the provider never got it
		k.restart()
		k.tick(days(due, 12))
		k.want(id, payments.SubscriptionUnpaid, 1, 0, 1, 1)
	})
	t.Run("an expired mandate is not charged", func(t *testing.T) {
		k, id, due := subscribed(t)
		path := filepath.Join(k.state, "subscriptions", id+".json")
		data, _ := os.ReadFile(path)
		exp, _ := json.Marshal(due)
		data = []byte(strings.Replace(string(data), `"mandate":{`, `"mandate":{"expires_at":`+string(exp)+`,`, 1))
		os.WriteFile(path, data, 0o600)
		k.tick(due)
		k.want(id, payments.SubscriptionUnpaid, 0, 0, 0, 1)
		if s := k.sub(id); s.EndReason != payments.EndMandateExpired {
			t.Errorf("end_reason = %q", s.EndReason)
		}
	})
}

// TestCancelledNeverCharges: after a cancel, from the API, the buyer's page
// or the provider, nothing more is charged.
func TestCancelledNeverCharges(t *testing.T) {
	cancelled := func(k *rkit, id string, charges, pastDue int) {
		k.t.Helper()
		for m := 1; m < 6; m++ {
			k.tick(time.Date(2026, time.Month(2+m), 28, 12, 0, 0, 0, time.UTC))
		}
		k.want(id, payments.SubscriptionCancelled, charges, 0, pastDue, 0)
		if n := k.app.count(payments.EventSubscriptionCancelled); n != 1 {
			k.t.Errorf("the app got subscription.cancelled %d times, want 1", n)
		}
	}
	t.Run("before the due date", func(t *testing.T) {
		k, id, _ := subscribed(t)
		if code := k.api("POST", "/v1/subscriptions/"+id+"/cancel", nil, nil); code != 200 {
			t.Fatalf("cancel: %d", code)
		}
		cancelled(k, id, 0, 0)
	})
	t.Run("while past due", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.a.Next(standin.Declined)
		k.tick(due)
		k.api("POST", "/v1/subscriptions/"+id+"/cancel", nil, nil)
		cancelled(k, id, 1, 1)
	})
	t.Run("at the provider", func(t *testing.T) {
		k, id, _ := subscribed(t)
		if _, err := k.a.CancelSubscription(context.Background(), id); err != nil {
			t.Fatal(err)
		}
		cancelled(k, id, 0, 0)
		if s := k.sub(id); s.EndReason != payments.EndCancelledAtProvider {
			t.Errorf("end_reason = %q", s.EndReason)
		}
	})
	t.Run("on the buyer's page", func(t *testing.T) {
		k, _, _ := subscribed(t)
		f, err := payments.NewConsentFlow(payments.ConsentConfig{}, "", k.state, k.url, []byte("test-link-key"))
		if err != nil {
			t.Fatal(err)
		}
		k.svc.Consent = f
		k.sw.h = k.svc.Handler()
		req := withConsent(order("sub-2", 1900), true)
		req.Mode, req.Interval = payments.ModeSubscription, payments.IntervalMonth
		co := k.checkout(req)
		if s := k.sub(co.SubscriptionID); s.ConsentID != co.ID {
			t.Errorf("consent_id = %q, want the checkout's %q", s.ConsentID, co.ID)
		}
		u := strings.Split(f.CancelURL(co.SubscriptionID), "?t=")
		if code, _ := post(t, u[0], map[string][]string{"t": {u[1]}}); code != 200 {
			t.Fatalf("cancel page: %d", code)
		}
		if s := k.sub(co.SubscriptionID); s.State != payments.SubscriptionCancelled {
			t.Errorf("state = %s", s.State)
		}
		if e := lastEvent(t, k.app, payments.EventSubscriptionCancelled); e.Confirmation == nil {
			t.Error("subscription.cancelled carries no receipt")
		}
	})
	t.Run("an attempt on disk that never left is not sent after a cancel", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.a.Next(standin.Down)
		k.tick(due)
		k.want(id, payments.SubscriptionActive, 0, 0, 0, 0)
		calls := len(k.a.Calls())
		k.api("POST", "/v1/subscriptions/"+id+"/cancel", nil, nil)
		k.restart()
		cancelled(k, id, 0, 0)
		if n := len(k.a.Calls()); n != calls {
			t.Errorf("%d charge call(s) after the cancel", n-calls)
		}
	})
	t.Run("a due date left on a cancelled record is not charged", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.api("POST", "/v1/subscriptions/"+id+"/cancel", nil, nil)
		path := filepath.Join(k.state, "subscriptions", id+".json")
		var rec map[string]any
		data, _ := os.ReadFile(path)
		json.Unmarshal(data, &rec)
		rec["next_charge_at"] = due
		data, _ = json.Marshal(rec)
		os.WriteFile(path, data, 0o600)
		cancelled(k, id, 0, 0)
		if n := len(k.a.Calls()); n != 0 {
			t.Errorf("%d charge call(s) for a cancelled subscription", n)
		}
	})
	t.Run("a charge taken before the cancel is reported", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.a.Next(standin.Lost)
		k.tick(due)
		k.api("POST", "/v1/subscriptions/"+id+"/cancel", nil, nil)
		k.tick(due.Add(time.Minute))
		k.want(id, payments.SubscriptionCancelled, 1, 1, 0, 0)
		if e := lastEvent(t, k.app, payments.EventSubscriptionRenewed); e.Subscription.State != payments.SubscriptionCancelled {
			t.Errorf("the late renewal says %s", e.Subscription.State)
		}
	})
	t.Run("cancels and ticks at once", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.set(due)
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if i%2 == 0 {
					k.svc.Tick(context.Background())
				} else {
					k.api("POST", "/v1/subscriptions/"+id+"/cancel", nil, nil)
				}
			}()
		}
		wg.Wait()
		n := k.a.Charges()
		if n > 1 || k.app.count(payments.EventSubscriptionRenewed) != n {
			t.Errorf("%d charges, %d renewed", n, k.app.count(payments.EventSubscriptionRenewed))
		}
		k.tick(days(due, 90))
		if k.a.Charges() != n {
			t.Error("charged after the cancel")
		}
	})
}

// TestRenewalSurvivesRestart: at each point a restart can hit, the renewal
// is charged once and the app hears of it once.
func TestRenewalSurvivesRestart(t *testing.T) {
	cases := []struct {
		name   string
		before func(*rkit)
		after  func(*rkit, string)
	}{
		{"before the due date", nil, nil},
		{"the call never arrived", func(k *rkit) { k.a.Next(standin.Down) }, nil},
		{"taken, the answer and the webhook lost", func(k *rkit) { k.a.Next(standin.Lost) }, nil},
		{"pending", func(k *rkit) { k.a.Next(standin.Pending) }, func(k *rkit, id string) {
			pay, err := k.a.ChargeByKey(context.Background(), id+"/1/1")
			if err != nil {
				k.t.Fatal(err)
			}
			k.a.Approve(pay.ID)
		}},
		{"paid, the app down", func(k *rkit) { k.app.fail = 1 }, nil},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k, id, due := subscribed(t)
			if c.before != nil {
				c.before(k)
			}
			if i > 0 {
				k.tick(due)
			}
			k.restart()
			k.tick(due.Add(time.Minute))
			if c.after != nil {
				c.after(k, id)
			}
			k.restart()
			k.tick(due.Add(time.Hour))
			k.want(id, payments.SubscriptionActive, 1, 1, 0, 0)
			keys := map[string]bool{}
			for _, key := range k.a.Calls() {
				keys[key] = true
			}
			if len(keys) != 1 {
				t.Errorf("the period was charged under %d keys: %v", len(keys), k.a.Calls())
			}
		})
	}
	t.Run("a repeated webhook after a restart", func(t *testing.T) {
		k, id, due := subscribed(t)
		k.tick(due)
		k.restart()
		ds := k.a.Deliveries()
		if code, err := k.a.Redeliver(ds[len(ds)-1].Event.ID); code != http.StatusOK || err != nil {
			t.Fatalf("redelivery: %d %v", code, err)
		}
		k.want(id, payments.SubscriptionActive, 1, 1, 0, 0)
	})
	t.Run("down over several periods charges one", func(t *testing.T) {
		k, id, _ := subscribed(t)
		k.restart()
		k.tick(time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC))
		k.tick(time.Date(2026, 5, 11, 10, 0, 0, 0, time.UTC))
		k.want(id, payments.SubscriptionActive, 1, 1, 0, 0)
		if s := k.sub(id); !s.PaidUntil.Equal(time.Date(2026, 5, 31, 10, 0, 0, 0, time.UTC)) {
			t.Errorf("paid until %v", s.PaidUntil)
		}
	})
	t.Run("a torn record is kept and the others still renew", func(t *testing.T) {
		k, id, due := subscribed(t)
		bad := filepath.Join(k.state, "subscriptions", "sub_bad.json")
		os.WriteFile(bad, []byte(`{"id":"sub_bad",`), 0o600)
		k.tick(due)
		k.want(id, payments.SubscriptionActive, 1, 1, 0, 0)
		if data, _ := os.ReadFile(bad); string(data) != `{"id":"sub_bad",` {
			t.Errorf("the torn record was written over: %s", data)
		}
	})
}

func TestAppRenewedContract(t *testing.T) {
	paymentstest.Contract(t, func(_ testing.TB, webhookURL string) (payments.Provider, paymentstest.Driver) {
		a := standin.NewAppRenewed("contract-secret", webhookURL)
		return a, stDriver{a.Provider}
	})
}

// TestRenewalsConfigured: the setting picks who renews, and a renewals:
// block is checked.
func TestRenewalsConfigured(t *testing.T) {
	t.Setenv("RK_A", "a")
	t.Setenv("RK_B", "b")
	t.Setenv("RK_C", "c")
	conf := func(by string, rc *payments.RenewalsConfig) payments.Config {
		return payments.Config{Provider: "standin", Mode: "sandbox", Listen: "127.0.0.1:1", PublicURL: "http://127.0.0.1:1", EventsURL: "http://127.0.0.1:2/ev",
			Invoice: "none", StateDir: t.TempDir(), Renewals: rc,
			Secrets:          map[string]string{"api_token": "env:RK_A", "events_secret": "env:RK_B"},
			ProviderSettings: map[string]string{"webhook_secret": "env:RK_C", "renewals": by}}
	}
	svc, err := payments.Open(conf("app", &payments.RenewalsConfig{RetryDays: []int{2}, GraceDays: 5}))
	if err != nil || svc.Renewals == nil || svc.Renewals.GraceDays != 5 {
		t.Fatalf("renewals: app: %v", err)
	}
	if svc, err := payments.Open(conf("provider", nil)); err != nil || svc.Renewals != nil {
		t.Errorf("renewals: provider: %v, %v", svc, err)
	}
	for name, c := range map[string]payments.Config{
		"a block the provider makes useless": conf("provider", &payments.RenewalsConfig{}),
		"retries out of order":               conf("app", &payments.RenewalsConfig{RetryDays: []int{5, 2}, GraceDays: 9}),
		"grace before the last retry":        conf("app", &payments.RenewalsConfig{RetryDays: []int{3, 6}, GraceDays: 6}),
		"grace over a month":                 conf("app", &payments.RenewalsConfig{GraceDays: 40}),
	} {
		if ps := c.Validate(); len(ps) != 1 || !strings.HasPrefix(ps[0].Field, "renewals") {
			t.Errorf("%s: %v, want one renewals problem", name, ps)
		}
	}
	if _, err := payments.Open(conf("bank", nil)); err == nil {
		t.Error("renewals: bank was accepted")
	}
}

// TestDocsNameWhoRenews: docs/payments.md says who starts a renewal for
// each provider, each row with its source.
func TestDocsNameWhoRenews(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "payments.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, sec, ok := strings.Cut(string(data), "## Renewals\n")
	if !ok {
		t.Fatal("docs/payments.md has no ## Renewals")
	}
	sec, _, _ = strings.Cut(sec, "\n## ")
	for row, want := range map[string][]string{
		"| Przelewy24, recurring BLIK |": {"merchant", "https://developers.przelewy24.pl/"},
		"| Przelewy24, card |":           {"merchant", "https://developers.przelewy24.pl/"},
		"| Tpay, recurring BLIK |":       {"merchant", "https://docs-api.tpay.com/"},
		"| `standin` |":                  {"`renewals`"},
	} {
		_, line, ok := strings.Cut(sec, row)
		line, _, _ = strings.Cut(line, "\n")
		for _, w := range want {
			if !ok || !strings.Contains(line, w) {
				t.Errorf("the renewals row %q lacks %q", row, w)
			}
		}
	}
}

// TestRestartedStandinReusesNoID: the stand-in forgets its state with the
// process and the kit's state_dir doesn't, so a new run must not hand out an
// id the kit has a record of.
func TestRestartedStandinReusesNoID(t *testing.T) {
	t.Setenv("RK_A", "a")
	t.Setenv("RK_B", "b")
	t.Setenv("RK_C", "c")
	c := payments.Config{Provider: "standin", Mode: "sandbox", Listen: "127.0.0.1:1", PublicURL: "http://127.0.0.1:1", EventsURL: "http://127.0.0.1:2/ev",
		Invoice: "none", StateDir: t.TempDir(),
		Secrets:          map[string]string{"api_token": "env:RK_A", "events_secret": "env:RK_B"},
		ProviderSettings: map[string]string{"webhook_secret": "env:RK_C", "renewals": "app"}}
	seen := map[string]bool{}
	for range 2 {
		svc, err := payments.Open(c)
		if err != nil {
			t.Fatal(err)
		}
		req := order("o", 2900)
		req.Mode, req.Interval = payments.ModeSubscription, payments.IntervalMonth
		co, err := svc.Provider.CreateCheckout(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if seen[co.SubscriptionID] || seen[co.PaymentID] {
			t.Errorf("a new run handed out %s / %s again", co.SubscriptionID, co.PaymentID)
		}
		seen[co.SubscriptionID], seen[co.PaymentID] = true, true
		time.Sleep(2 * time.Millisecond) // a run starts in a later millisecond
	}
}
