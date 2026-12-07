package standin_test

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "time/tzdata" // Europe/Warsaw on a machine without a zoneinfo database

	"github.com/kacperwerema/dark-factory/internal/payments"
)

// TestRefundReceipt: payment.refunded for a payment with a consent record
// carries a refund_receipt confirmation (the refunded amount, the order and
// that the money goes back to the payment method), and a copy is kept. A
// renewal's payment, which has no record of its own, finds the
// subscription's.
func TestRefundReceipt(t *testing.T) {
	k, _ := consentKit(t)
	co := k.checkout(withConsent(order("r-1", 4999), true))
	k.buyer(co, "pay", payments.MethodCard)
	if code := k.api("POST", "/v1/payments/"+co.PaymentID+"/refunds", payments.RefundRequest{Amount: 1000}, nil); code != http.StatusCreated {
		t.Fatalf("partial refund: %d", code)
	}
	e := lastEvent(t, k.app, payments.EventPaymentRefunded)
	m := e.Confirmation
	if m == nil || m.Kind != "refund_receipt" || m.To != "buyer@example.com" || !m.Placeholder || m.Lang != "pl" {
		t.Fatalf("payment.refunded confirmation = %+v, want a refund_receipt to the buyer", m)
	}
	for _, want := range []string{"r-1", "10.00 PLN", "49.99 PLN", "wrócą"} {
		if !strings.Contains(m.Subject+"\n"+m.Text, want) {
			t.Errorf("refund receipt lacks %q:\n%s\n%s", want, m.Subject, m.Text)
		}
	}
	t.Logf("refund receipt (%s, to %s):\n%s\n\n%s", m.Kind, m.To, m.Subject, m.Text)
	if _, err := os.Stat(filepath.Join(k.state, "messages", "standin-"+e.ID+".json")); err != nil {
		t.Errorf("refund receipt copy: %v", err)
	}

	sreq := withConsent(order("rs-1", 2900), false)
	sreq.Mode, sreq.Interval = payments.ModeSubscription, payments.IntervalMonth
	sco := k.checkout(sreq)
	k.buyer(sco, "pay", payments.MethodCard)
	resp, err := http.Post(k.url+"/standin/subscriptions/"+sco.SubscriptionID+"/renew", "", nil)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("renew: %v %v", resp, err)
	}
	resp.Body.Close()
	renewed := lastEvent(t, k.app, payments.EventSubscriptionRenewed).Payment
	if code := k.api("POST", "/v1/payments/"+renewed.ID+"/refunds", payments.RefundRequest{}, nil); code != http.StatusCreated {
		t.Fatalf("renewal refund: %d", code)
	}
	if m := lastEvent(t, k.app, payments.EventPaymentRefunded).Confirmation; m == nil || m.Kind != "refund_receipt" || !strings.Contains(m.Text, "29.00 PLN") || !strings.Contains(m.Text, "rs-1") {
		t.Errorf("a renewal's refund: confirmation = %+v", m)
	}

	// No consent record: no receipt.
	k.svc.Consent = nil
	k.sw.h = k.svc.Handler()
	plain := k.checkout(order("r-2", 500))
	k.buyer(plain, "pay", payments.MethodBLIK)
	if code := k.api("POST", "/v1/payments/"+plain.PaymentID+"/refunds", payments.RefundRequest{}, nil); code != http.StatusCreated {
		t.Fatalf("refund without consent: %d", code)
	}
	if m := lastEvent(t, k.app, payments.EventPaymentRefunded).Confirmation; m != nil {
		t.Errorf("a refund without the consent flow got a confirmation: %+v", m)
	}
}

// TestReceiptTimeZone: the times in the receipts and pages are the flow's
// time zone, Europe/Warsaw for pl by default ("14:54 CET", not "13:54
// UTC"); consent: timezone: names another. The clock stays the real one
// (the app checks the kit's signature against it), so the wanted times are
// worked out from it.
func TestReceiptTimeZone(t *testing.T) {
	k, now := consentKit(t)
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	local, utc := now.In(warsaw).Format("15:04 MST"), now.UTC().Format("15:04 MST")
	co := k.checkout(withConsent(order("tz-1", 2900), false))
	k.buyer(co, "pay", payments.MethodCard)
	sig := strings.SplitN(co.WithdrawURL, "?t=", 2)[1]
	code, body := post(t, k.url+"/withdraw/"+co.PaymentID, url.Values{"t": {sig}, "name": {"Anna"}, "email": {"anna@example.com"}})
	if code != 200 || !strings.Contains(body, local) || strings.Contains(body, "UTC") {
		t.Errorf("withdraw done page: %d, want %s:\n%s", code, local, body)
	}
	if m := lastEvent(t, k.app, payments.EventWithdrawalRequested).Confirmation; m == nil || !strings.Contains(m.Text, local) || strings.Contains(m.Text, "UTC") {
		t.Errorf("withdrawal receipt wants %s: %+v", local, m)
	}
	if code := k.api("POST", "/v1/payments/"+co.PaymentID+"/refunds", payments.RefundRequest{}, nil); code != http.StatusCreated {
		t.Fatalf("refund: %d", code)
	}
	if m := lastEvent(t, k.app, payments.EventPaymentRefunded).Confirmation; m == nil || !strings.Contains(m.Text, local) {
		t.Errorf("refund receipt wants %s: %+v", local, m)
	}

	f, err := payments.NewConsentFlow(payments.ConsentConfig{Required: true, Timezone: "UTC"}, "", k.state, k.url, []byte("test-link-key"))
	if err != nil {
		t.Fatal(err)
	}
	k.svc.Consent = f
	k.sw.h = k.svc.Handler()
	sreq := withConsent(order("tz-3", 2900), false)
	sreq.Mode, sreq.Interval = payments.ModeSubscription, payments.IntervalMonth
	sco := k.checkout(sreq)
	k.buyer(sco, "pay", payments.MethodCard)
	csig := strings.SplitN(sco.CancelSubscriptionURL, "?t=", 2)[1]
	if code, body := post(t, k.url+"/cancel/"+sco.SubscriptionID, url.Values{"t": {csig}}); code != 200 || !strings.Contains(body, utc) {
		t.Errorf("timezone: UTC cancel page: %d\n%s", code, body)
	}
	if m := lastEvent(t, k.app, payments.EventSubscriptionCancelled).Confirmation; m == nil || !strings.Contains(m.Text, utc) {
		t.Errorf("timezone: UTC cancellation receipt: %+v", m)
	}

	if _, err := payments.NewConsentFlow(payments.ConsentConfig{Timezone: "Mars/Olympus"}, "", k.state, k.url, nil); err == nil || !strings.Contains(err.Error(), "consent.timezone") {
		t.Errorf("an unknown timezone: %v, want an error naming consent.timezone", err)
	}
}
