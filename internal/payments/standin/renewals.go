package standin

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/kacperwerema/dark-factory/internal/payments"
)

// AppRenewed is the stand-in as a provider that doesn't start renewals
// (renewals: app): the kit charges the buyer's mandate.
type AppRenewed struct{ *Provider }

// NewAppRenewed is New with renewals: app.
func NewAppRenewed(secret, webhookURL string) AppRenewed {
	return AppRenewed{New(secret, webhookURL)}.init()
}

func (a AppRenewed) init() AppRenewed {
	a.appRenewals = true
	return a
}

// Outcome is what the next charge does; paid when none is queued.
type Outcome string

const (
	Paid     Outcome = "paid"
	Declined Outcome = "declined"
	// Pending waits for Approve or TimeOut, as a BLIK charge on the buyer's
	// confirmation does.
	Pending Outcome = "pending"
	// Lost takes the charge, then loses the answer and the webhook.
	Lost Outcome = "lost"
	// Down never gets the charge and answers an error.
	Down Outcome = "down"
)

var outcomes = []Outcome{Paid, Declined, Pending, Lost, Down}

func (a AppRenewed) Capabilities() payments.Capabilities {
	c := a.Provider.Capabilities()
	c.Renewals = payments.RenewalsApp
	return c
}

// Next queues what the coming charges do.
func (a AppRenewed) Next(os ...Outcome) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.next = append(a.next, os...)
}

// Calls lists the key of every ChargeMandate call, repeats included.
func (a AppRenewed) Calls() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.calls)
}

// Charges is how many charges the stand-in took, whatever became of them.
func (a AppRenewed) Charges() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.charges)
}

// ChargeMandate charges a mandate once per key. A mandate that ended is a
// decline.
func (a AppRenewed) ChargeMandate(_ context.Context, r payments.ChargeRequest) (payments.Payment, error) {
	p := a.Provider
	p.mu.Lock()
	p.calls = append(p.calls, r.Key)
	if id, ok := p.charges[r.Key]; ok {
		pay := *p.paymentsBy[id]
		p.mu.Unlock()
		return pay, nil
	}
	o := Paid
	if len(p.next) > 0 {
		o, p.next = p.next[0], p.next[1:]
	}
	if o == Down {
		p.mu.Unlock()
		return payments.Payment{}, fmt.Errorf("the stand-in is down")
	}
	pay := &payments.Payment{ID: p.id("pay"), State: payments.PaymentPending, Amount: r.Amount, Method: payments.MethodBLIK, Reference: r.Reference, SubscriptionID: r.SubscriptionID, ChargeKey: r.Key}
	p.paymentsBy[pay.ID] = pay
	p.charges[r.Key] = pay.ID
	sub := p.subs[r.SubscriptionID]
	if sub == nil || sub.State != payments.SubscriptionActive || sub.Mandate == nil || sub.Mandate.ID != r.MandateID {
		o = Declined
	}
	var d *Delivery
	switch o {
	case Paid, Lost:
		d = p.settleCharge(pay, payments.PaymentPaid, "")
	case Declined:
		d = p.settleCharge(pay, payments.PaymentFailed, "declined by the stand-in")
	}
	out := *pay
	p.mu.Unlock()
	if o == Lost {
		return payments.Payment{}, fmt.Errorf("the stand-in took the charge and lost its answer")
	}
	if d != nil {
		p.send(d)
	}
	return out, nil
}

// settleCharge ends a charge and records its webhook; the caller holds p.mu.
func (p *Provider) settleCharge(pay *payments.Payment, st payments.PaymentState, reason string) *Delivery {
	pay.State, pay.FailureReason = st, reason
	typ := payments.EventPaymentPaid
	if st == payments.PaymentFailed {
		typ = payments.EventPaymentFailed
	}
	cp := *pay
	return p.record(payments.Event{ID: p.id("evt"), Type: typ, Provider: Name, Occurred: p.now().UTC(), Reference: pay.Reference, Payment: &cp})
}

func (a AppRenewed) ChargeByKey(_ context.Context, key string) (payments.Payment, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	id, ok := a.charges[key]
	if !ok {
		return payments.Payment{}, fmt.Errorf("charge %s: %w", key, payments.ErrNotFound)
	}
	return *a.paymentsBy[id], nil
}

// Approve is the buyer confirming a pending charge in the bank app.
func (a AppRenewed) Approve(paymentID string) error {
	return a.answer(paymentID, payments.PaymentPaid, "")
}

// TimeOut is a pending charge nobody confirmed in time.
func (a AppRenewed) TimeOut(paymentID string) error {
	return a.answer(paymentID, payments.PaymentFailed, "not confirmed in time")
}

func (a AppRenewed) answer(id string, st payments.PaymentState, reason string) error {
	p := a.Provider
	p.mu.Lock()
	pay, ok := p.paymentsBy[id]
	if !ok || pay.ChargeKey == "" || pay.State != payments.PaymentPending {
		p.mu.Unlock()
		return fmt.Errorf("charge %s is not pending", id)
	}
	d := p.settleCharge(pay, st, reason)
	p.mu.Unlock()
	p.send(d)
	return nil
}

// mountCharges serves the controls of renewals: app.
func (p *Provider) mountCharges(mux *http.ServeMux) {
	a := AppRenewed{p}
	mux.HandleFunc("POST /standin/charges/next", func(w http.ResponseWriter, r *http.Request) {
		o := Outcome(r.FormValue("outcome"))
		if !slices.Contains(outcomes, o) {
			http.Error(w, fmt.Sprintf("outcome: wants one of %v", outcomes), http.StatusUnprocessableEntity)
			return
		}
		a.Next(o)
		writeJSON(w, map[string]Outcome{"next": o})
	})
	answer := func(f func(string) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if err := f(r.PathValue("id")); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			writeJSON(w, map[string]string{"payment_id": r.PathValue("id")})
		}
	}
	mux.HandleFunc("POST /standin/charges/{id}/approve", answer(a.Approve))
	mux.HandleFunc("POST /standin/charges/{id}/timeout", answer(a.TimeOut))
}
