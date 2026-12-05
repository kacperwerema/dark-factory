package przelewy24

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/payments"
)

// The tests for planted bugs the suite let through (report o-20261125-169a,
// P01, P05, P06 and P23); what they expect is docs/payments.md's.

// resigned is a notification P24 could have signed with one field changed:
// the body's own fields in their order, under the rig's crc.
func (r *rig) resigned(body []byte, key string, v any) []byte {
	r.t.Helper()
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		r.t.Fatal(err)
	}
	m[key] = v
	m["sign"] = jsonSign(struct {
		MerchantID   any    `json:"merchantId"`
		PosID        any    `json:"posId"`
		SessionID    any    `json:"sessionId"`
		Amount       any    `json:"amount"`
		OriginAmount any    `json:"originAmount"`
		Currency     any    `json:"currency"`
		OrderID      any    `json:"orderId"`
		MethodID     any    `json:"methodId"`
		Statement    any    `json:"statement"`
		CRC          string `json:"crc"`
	}{m["merchantId"], m["posId"], m["sessionId"], m["amount"], m["originAmount"], m["currency"], m["orderId"], m["methodId"], m["statement"], r.s.crc})
	b, _ := json.Marshal(m)
	return b
}

// TestNotificationInAnotherCurrencyRefused: an amount is minor units with a
// currency, and it must be the registered one, so a correctly signed 4999 EUR
// for a checkout of 4999 PLN is neither verified nor reported (P01).
func TestNotificationInAnotherCurrencyRefused(t *testing.T) {
	r := newRig(t, "https://kit.example/hook")
	co := r.checkout(order("order-1", 4999))
	x := r.s.pay(co.PaymentID, 154)
	good := r.s.note(x, 4999, 4999)
	for _, cur := range []string{"EUR", "pln", ""} {
		evs, err := r.p.ParseWebhook(nil, r.resigned(good, "currency", cur))
		if err == nil || len(evs) > 0 {
			t.Errorf("currency %q: accepted: %v", cur, evs)
		}
		if errors.Is(err, payments.ErrSignature) {
			t.Errorf("currency %q: refused for its sign, so the currency was never looked at: %v", cur, err)
		}
	}
	if n := r.s.count("/transaction/verify"); n != 0 {
		t.Errorf("%d verify call(s) for another currency", n)
	}
	if pay, _ := r.p.Payment(context.Background(), co.PaymentID); pay.State != payments.PaymentPending || len(r.pending()) != 0 {
		t.Errorf("after the refused ones: %s, events %v", pay.State, r.pending())
	}
	// The same helper, the registered currency: the refusals were the currency's.
	if evs, err := r.p.ParseWebhook(nil, r.resigned(good, "currency", "PLN")); err != nil || len(evs) != 1 || evs[0].Type != payments.EventPaymentPaid {
		t.Errorf("PLN: %v, %v", evs, err)
	}
}

// TestVerifiedPaymentKeepsItsOrder: paid means verified, and only the first
// order was: a correctly signed notification of the same session with another
// order id is refused and changes nothing (P05).
func TestVerifiedPaymentKeepsItsOrder(t *testing.T) {
	k := newKit(t)
	co := k.open(order("order-1", 4999))
	x := k.s.pay(co.PaymentID, 154)
	body := k.s.note(x, 4999, 4999)
	if code := k.post(body); code != 200 {
		t.Fatalf("the first notification: %d", code)
	}
	before, _ := k.p.st.get(co.PaymentID)
	other := k.resigned(body, "orderId", x.order+1)
	if evs, err := k.p.ParseWebhook(nil, other); err == nil || len(evs) > 0 || errors.Is(err, payments.ErrSignature) {
		t.Errorf("another order id on a verified payment: %v, %v", evs, err)
	}
	if code := k.post(other); code/100 == 2 {
		t.Errorf("another order id on a verified payment: the kit acknowledged it with %d", code)
	}
	after, _ := k.p.st.get(co.PaymentID)
	if after.OrderID != before.OrderID || !after.Verified.Equal(*before.Verified) {
		t.Errorf("the payment moved to order %d", after.OrderID)
	}
	k.tick()
	if got := k.app.types(); got != "payment.paid" || k.s.count("/transaction/verify") != 1 {
		t.Errorf("the app got %q, %d verify calls", got, k.s.count("/transaction/verify"))
	}
	if code := k.post(body); code != 200 {
		t.Errorf("the verified order's own repeat: %d", code)
	}
}

// TestCardFailureAfterPaidChargeIgnored: a failure notification that comes
// after the charge's money was notified reports nothing, whether P24 verified
// it already or the verify is still to be tried again (P06).
func TestCardFailureAfterPaidChargeIgnored(t *testing.T) {
	for _, verified := range []bool{true, false} {
		t.Run(fmt.Sprintf("verified %v", verified), func(t *testing.T) {
			k, co := subscribed(t)
			k.s.charge = "silent"
			k.c.add(31 * 24 * time.Hour)
			k.tick()
			var x *tx
			k.s.mu.Lock()
			for _, y := range k.s.txs {
				if y.charges == 1 {
					x = y
				}
			}
			k.s.mu.Unlock()
			if x == nil {
				t.Fatal("no charge was sent")
			}
			k.s.pay(x.session, 218)
			paid := k.s.note(x, 2900, 2900)
			if !verified {
				k.s.fault("/transaction/verify", "500")
			}
			if code := k.post(paid); (code == 200) != verified {
				t.Fatalf("the paid notification: %d", code)
			}

			fail := k.s.cardNote(x, "card_declined")
			if evs, err := k.p.ParseWebhook(nil, fail); err != nil || len(evs) != 0 {
				t.Errorf("a failure after the money: %v, %v", evs, err)
			}
			if code := k.post(fail); code != 200 {
				t.Errorf("a failure after the money: the kit answered %d, so P24 would send it again", code)
			}
			if rec, _ := k.p.st.get(x.session); rec.Failed != nil {
				t.Errorf("the charge is marked failed: %s", rec.FailureReason)
			}
			k.c.add(2 * time.Minute)
			k.tick()
			k.tick()
			if got := k.app.types(); got != "payment.paid subscription.renewed" || k.charges() != 1 {
				t.Errorf("the app got %q, %d charge(s)", got, k.charges())
			}
			if st := k.sub(co).State; st != payments.SubscriptionActive {
				t.Errorf("the subscription is %s", st)
			}
		})
	}
}

// broken is the stub with one route that answers as a bad network does.
type broken struct {
	*stub
	route, how string
}

type cutBody struct{}

func (cutBody) Read([]byte) (int, error) { return 0, errors.New("connection reset by peer") }
func (cutBody) Close() error             { return nil }

func (b broken) RoundTrip(r *http.Request) (*http.Response, error) {
	if !strings.HasPrefix(r.URL.Path, "/api/v1"+b.route) {
		return b.stub.RoundTrip(r)
	}
	resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("<html>")), Request: r}
	switch b.how {
	case "refused":
		return nil, errors.New("connection refused")
	case "cut":
		resp.Body = cutBody{}
	}
	return resp, nil
}

// TestNoKeyInTransportErrors: provider keys stay in the kit's process, so the
// text of a failed call (it goes to the app's answer and the log) holds
// neither key, on any route and however the call fails (P23).
func TestNoKeyInTransportErrors(t *testing.T) {
	ctx := context.Background()
	buy := func(r *rig, q payments.CheckoutRequest) payments.Checkout {
		co := r.checkout(q)
		r.s.pay(co.PaymentID, 218)
		return co
	}
	paid := func(r *rig, co payments.Checkout) error {
		x := r.s.tx(co.PaymentID)
		_, err := r.p.ParseWebhook(nil, r.s.note(x, x.amount, x.amount))
		return err
	}
	charge := func(r *rig, co payments.Checkout) error {
		_, err := CardRenewed{r.p}.ChargeMandate(ctx, payments.ChargeRequest{SubscriptionID: co.SubscriptionID,
			MandateID: mandateID(co.PaymentID), Amount: payments.Money{Amount: 2900, Currency: "PLN"}, Reference: "sub-1", Key: "s/1/1"})
		return err
	}
	for _, c := range []struct {
		route string
		// run gets to the route; it calls cut right before the call that fails.
		run func(r *rig, cut func()) error
	}{
		{"/transaction/register", func(r *rig, cut func()) error {
			cut()
			_, err := r.p.CreateCheckout(ctx, order("order-1", 100))
			return err
		}},
		{"/transaction/verify", func(r *rig, cut func()) error {
			co := buy(r, order("order-1", 100))
			cut()
			return paid(r, co)
		}},
		{"/transaction/by/sessionId/", func(r *rig, cut func()) error {
			q := order("order-1", 100)
			q.IdempotencyKey = "k-1"
			r.checkout(q)
			r.c.add(2 * time.Hour)
			cut()
			r.pending()
			_, err := r.p.CreateCheckout(ctx, q)
			return err
		}},
		{"/payment/methods/en", func(r *rig, cut func()) error {
			co := buy(r, order("order-1", 100))
			cut()
			if err := paid(r, co); err != nil {
				return err
			}
			return errors.New(r.logs.String()) // not an error, a log line
		}},
		{"/transaction/refund", func(r *rig, cut func()) error {
			co := buy(r, order("order-1", 100))
			if err := paid(r, co); err != nil {
				r.t.Fatal(err)
			}
			cut()
			_, err := r.p.Refund(ctx, payments.RefundRequest{PaymentID: co.PaymentID, Amount: 10, IdempotencyKey: "r-1"})
			return err
		}},
		{"/refund/by/orderId/", func(r *rig, cut func()) error {
			co := buy(r, order("order-1", 100))
			if err := paid(r, co); err != nil {
				r.t.Fatal(err)
			}
			cut()
			_, err := r.p.Payment(ctx, co.PaymentID)
			return err
		}},
		{"/card/info/", func(r *rig, cut func()) error {
			co := buy(r, subscription("sub-1", 2900))
			cut()
			if err := paid(r, co); err != nil {
				return err
			}
			return charge(r, co)
		}},
		{"/card/charge", func(r *rig, cut func()) error {
			co := buy(r, subscription("sub-1", 2900))
			if err := paid(r, co); err != nil {
				r.t.Fatal(err)
			}
			cut()
			return charge(r, co)
		}},
	} {
		for _, how := range []string{"refused", "cut", "not JSON"} {
			t.Run(strings.Trim(c.route, "/")+" "+how, func(t *testing.T) {
				r := newRig(t, "https://kit.example/hook", "recurring", "card")
				err := c.run(r, func() { r.p.Transport = broken{r.s, c.route, how} })
				if err == nil || !strings.Contains(err.Error(), strings.TrimSuffix(c.route, "/")) {
					t.Fatalf("the failed call's error is %v, want one that names the route", err)
				}
				text := err.Error() + "\n" + r.logs.String()
				for name, secret := range map[string]string{
					"the report key": r.s.key, "the CRC key": r.s.crc,
					"the basic auth": base64.StdEncoding.EncodeToString(fmt.Appendf(nil, "%d:%s", r.s.merchant, r.s.key)),
					"the header":     "Basic ",
				} {
					if strings.Contains(text, secret) {
						t.Errorf("%s is in: %s", name, text)
					}
				}
			})
		}
	}
}

// withKey is the body with one more key the sign doesn't cover.
func withKey(t *testing.T, body []byte, key string, v any) []byte {
	t.Helper()
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		t.Fatal(err)
	}
	m[key] = v
	b, _ := json.Marshal(m)
	return b
}

// TestNotificationRoutedBySign: which handler a notification reaches is
// decided by the sign it carries, not by unsigned keys, so a correctly signed
// transaction result with an extra refundsUuid or 3ds key is a payment
// (report o-20261125-169a, C8).
func TestNotificationRoutedBySign(t *testing.T) {
	for _, key := range []string{"refundsUuid", "3ds"} {
		t.Run(key, func(t *testing.T) {
			r := newRig(t, "https://kit.example/hook")
			co := r.checkout(order("order-1", 4999))
			x := r.s.pay(co.PaymentID, 154)
			body := withKey(t, r.s.note(x, 4999, 4999), key, "extra")
			evs, err := r.p.ParseWebhook(nil, body)
			if err != nil || len(evs) != 1 || evs[0].Type != payments.EventPaymentPaid {
				t.Fatalf("a paid notification with %s: %v, %v", key, evs, err)
			}
		})
	}
	// An unsigned notification is still refused, whatever keys it has.
	r := newRig(t, "https://kit.example/hook")
	co := r.checkout(order("order-1", 4999))
	x := r.s.pay(co.PaymentID, 154)
	forged := withKey(t, r.s.note(x, 4999, 4999), "sign", "0")
	for _, key := range []string{"", "refundsUuid", "3ds"} {
		body := forged
		if key != "" {
			body = withKey(t, forged, key, "extra")
		}
		if evs, err := r.p.ParseWebhook(nil, body); !errors.Is(err, payments.ErrSignature) || len(evs) > 0 {
			t.Errorf("a forged sign with %q: %v, %v", key, evs, err)
		}
	}
}
