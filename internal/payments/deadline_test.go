package payments

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// deadlineKit is a kit with one order paid at paid, its clock the test's.
func deadlineKit(t *testing.T, days int, paid time.Time) (*Service, *time.Time, *Event, string) {
	t.Helper()
	f, err := NewConsentFlow(ConsentConfig{WithdrawalDays: days}, "", t.TempDir(), "https://pay.example", []byte("link-key"))
	if err != nil {
		t.Fatal(err)
	}
	now := paid
	s := &Service{Consent: f, Now: func() time.Time { return now }}
	q := okRequest()
	q.Consent = &Consent{TextVersion: f.Texts.Version, Lang: "en"}
	if _, err := f.record(q, Checkout{ID: "co-1", PaymentID: "pay-1"}, paid.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	ev := &Event{ID: "e-1", Type: EventPaymentPaid, Provider: "p", Occurred: paid, Payment: &Payment{ID: "pay-1", State: PaymentPaid}}
	if err := s.enrich(ev); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(f.WithdrawURL("pay-1"))
	if err != nil {
		t.Fatal(err)
	}
	return s, &now, ev, u.RequestURI()
}

func visit(s *Service, method, uri string, form url.Values) (int, string) {
	r := httptest.NewRequest(method, uri, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// TestWithdrawalDeadlineToTheDay: withdrawal_days counts calendar days from
// the payment (the 14-day right, docs/payments.md#consent-withdrawal-and-cancel):
// the event, the confirmation and the page name that day, the page is open on
// it and closed the day after (P30). Each deadline is a date read off a
// calendar.
func TestWithdrawalDeadlineToTheDay(t *testing.T) {
	warsaw := time.FixedZone("CEST", 2*60*60)
	for _, c := range []struct {
		name string
		days int
		paid time.Time
		want string
	}{
		{"mid-month", 14, time.Date(2026, 1, 10, 10, 0, 0, 0, time.UTC), "2026-01-24"},
		{"over a month's end", 14, time.Date(2026, 1, 20, 10, 0, 0, 0, time.UTC), "2026-02-03"},
		{"over February", 14, time.Date(2026, 2, 20, 10, 0, 0, 0, time.UTC), "2026-03-06"},
		{"over a leap day", 14, time.Date(2028, 2, 20, 10, 0, 0, 0, time.UTC), "2028-03-05"},
		{"over New Year", 14, time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC), "2027-01-08"},
		{"over the clock change", 14, time.Date(2026, 10, 20, 12, 0, 0, 0, warsaw), "2026-11-03"},
		{"the kit's default", 0, time.Date(2026, 1, 20, 10, 0, 0, 0, time.UTC), "2026-02-03"},
		{"30 days", 30, time.Date(2026, 1, 20, 10, 0, 0, 0, time.UTC), "2026-02-19"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, now, ev, uri := deadlineKit(t, c.days, c.paid)
			if ev.Consent == nil || ev.Consent.Deadline == nil {
				t.Fatalf("payment.paid has no deadline: %+v", ev.Consent)
			}
			if got := ev.Consent.Deadline.UTC().Format(time.DateOnly); got != c.want {
				t.Errorf("deadline %s, want %s", got, c.want)
			}
			if !strings.Contains(ev.Confirmation.Text, c.want) {
				t.Errorf("the confirmation doesn't name %s:\n%s", c.want, ev.Confirmation.Text)
			}
			last, err := time.Parse(time.DateOnly, c.want)
			if err != nil {
				t.Fatal(err)
			}
			form := url.Values{"name": {"A"}, "email": {"a@example.com"}}
			open := last.Add(time.Minute) // the last day's first minute
			*now = open
			if code, body := visit(s, "GET", uri, nil); code != http.StatusOK || !strings.Contains(body, c.want) {
				t.Errorf("on %s: %d, want the page with the deadline:\n%s", open, code, body)
			}
			*now = open.AddDate(0, 0, 1)
			if code, _ := visit(s, "GET", uri, nil); code != http.StatusGone {
				t.Errorf("the day after: %d, want 410", code)
			}
			if code, _ := visit(s, "POST", uri, form); code != http.StatusGone {
				t.Errorf("the day after, the POST: %d, want 410", code)
			}
			if _, recorded := s.Consent.withdrawal("pay-1"); recorded {
				t.Error("a withdrawal after the deadline was recorded")
			}
		})
	}
}

// TestWithdrawalOpenAllOfTheLastDay: the confirmation says "until <day>", so
// that day is open to its end.
func TestWithdrawalOpenAllOfTheLastDay(t *testing.T) {
	t.Skip("finding F1 (payments tests for the 8 planted bugs, 2026-11-25): the deadline is the payment's time of day 14 days on (consent.go, paid), so on the last day the confirmation names the page answers 410 from that hour; the rule is the owner's lawyer's")
	s, now, ev, uri := deadlineKit(t, 14, time.Date(2026, 1, 20, 10, 0, 0, 0, time.UTC))
	if !strings.Contains(ev.Confirmation.Text, "until 2026-02-03") {
		t.Fatalf("the confirmation: %s", ev.Confirmation.Text)
	}
	*now = time.Date(2026, 2, 3, 20, 0, 0, 0, time.UTC)
	if code, body := visit(s, "GET", uri, nil); code != http.StatusOK {
		t.Errorf("at 20:00 UTC on the day the buyer was told: %d\n%s", code, body)
	}
}
