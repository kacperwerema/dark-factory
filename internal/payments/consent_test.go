package payments

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "time/tzdata"
)

// TestConsentLiveRefusesPlaceholder: the built-in pack is a placeholder
// pending the lawyer's review, and mode: live refuses it; a project's
// reviewed pack named in texts: replaces it, and live takes that one.
func TestConsentLiveRefusesPlaceholder(t *testing.T) {
	b := BuiltinTexts()
	if !b.Placeholder || !strings.HasPrefix(b.Version, "placeholder-") {
		t.Fatalf("built-in pack: placeholder %v, version %q: want a marked placeholder", b.Placeholder, b.Version)
	}
	for _, l := range []string{"pl", "en"} {
		if _, ok := b.Langs[l]; !ok {
			t.Errorf("built-in pack has no %s", l)
		}
	}
	if got := b.Langs["pl"]["withdraw_button"] + "|" + b.Langs["pl"]["withdraw_confirm_button"]; got != "Odstąp od umowy tutaj|Potwierdź odstąpienie od umowy" {
		t.Errorf("Polish withdrawal buttons = %q", got)
	}

	c := liveConfig()
	c.Consent = &ConsentConfig{Required: true}
	if got := problems(c); !strings.Contains(got, "consent.texts: placeholder-") || !strings.Contains(got, "lawyer's review") {
		t.Errorf("live with the placeholder pack: want a consent.texts problem, got\n%s", got)
	}
	c.Mode = "sandbox"
	if got := problems(c); got != "" {
		t.Errorf("sandbox may use the placeholder pack; got\n%s", got)
	}

	dir := t.TempDir()
	reviewed := strings.Replace(string(builtinTexts), "\nplaceholder: true", "\nplaceholder: false", 1)
	reviewed = strings.Replace(reviewed, "version: placeholder-2026-11-21", "version: shop-v1", 1)
	reviewed = strings.Replace(reviewed, `reviewed_by: ""`, `reviewed_by: "Kancelaria X"`, 1)
	reviewed = strings.Replace(reviewed, `reviewed_on: ""`, `reviewed_on: "2027-01-10"`, 1)
	reviewed = strings.Replace(reviewed, "Odstąp od umowy tutaj", "Odstąp od umowy", 1)
	if err := os.WriteFile(filepath.Join(dir, "texts.yaml"), []byte(reviewed), 0o600); err != nil {
		t.Fatal(err)
	}
	c = liveConfig()
	c.Dir = dir
	c.Consent = &ConsentConfig{Texts: "texts.yaml"}
	if got := problems(c); got != "" {
		t.Errorf("live with a reviewed pack: want no problem, got\n%s", got)
	}
	f, err := NewConsentFlow(*c.Consent, dir, dir, "https://pay.example", []byte("k"))
	if err != nil || f.Texts.Version != "shop-v1" || f.Texts.Langs["pl"]["withdraw_button"] != "Odstąp od umowy" {
		t.Errorf("the project's pack doesn't replace the built-in one: %v %+v", err, f)
	}

	for name, body := range map[string]string{
		"unreviewed":  strings.Replace(string(builtinTexts), "\nplaceholder: true", "\nplaceholder: false", 1),
		"missing key": strings.Replace(string(builtinTexts), "    cancel_done:", "    # cancel_done:", 1),
	} {
		if _, err := ParseConsentTexts([]byte(body)); err == nil {
			t.Errorf("%s pack: want an error", name)
		}
	}
	c = liveConfig()
	c.Mode = "sandbox"
	c.Consent = &ConsentConfig{WithdrawalDays: 7, Lang: "de"}
	got := problems(c)
	for _, want := range []string{"consent.withdrawal_days: wants 14 or more", `consent.lang: "de" is not in the texts' langs`} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in\n%s", want, got)
		}
	}
}

// TestRefundKeysOptional: a reviewed pack written before the refund
// receipt (no refund_receipt_* keys) still loads, live too; its refund
// receipt takes the built-in wording for its language and is marked a
// placeholder, and MissingKeys names what the lawyer still has to review.
func TestRefundKeysOptional(t *testing.T) {
	old := strings.Replace(string(builtinTexts), "\nplaceholder: true", "\nplaceholder: false", 1)
	old = strings.Replace(old, `reviewed_by: ""`, `reviewed_by: "Kancelaria X"`, 1)
	old = strings.Replace(old, `reviewed_on: ""`, `reviewed_on: "2027-01-10"`, 1)
	var kept []string
	for _, line := range strings.Split(old, "\n") {
		if !strings.Contains(line, "refund_receipt_") {
			kept = append(kept, line)
		}
	}
	tx, err := ParseConsentTexts([]byte(strings.Join(kept, "\n")))
	if err != nil {
		t.Fatalf("a pack without the refund keys: %v", err)
	}
	if got := strings.Join(tx.MissingKeys(), ","); !strings.Contains(got, "pl.refund_receipt_body") || !strings.Contains(got, "en.refund_receipt_subject") {
		t.Errorf("MissingKeys = %s", got)
	}
	f := &ConsentFlow{Texts: tx, Lang: "pl", Days: 14, loc: mustLoc(t, "Europe/Warsaw")}
	m := f.refundReceipt(ConsentRecord{Reference: "o-9", Email: "a@example.com", Lang: "pl", Amount: Money{Amount: 2900, Currency: "PLN"}}, Refund{Amount: Money{Amount: 2900, Currency: "PLN"}}, time.Now())
	if !m.Placeholder || m.Subject == "" || !strings.Contains(m.Text, "29.00 PLN") {
		t.Errorf("refund receipt from an older reviewed pack = %+v, want the built-in wording marked placeholder", m)
	}
	if conf := f.Confirmation(ConsentRecord{Reference: "o-9", Lang: "pl"}); conf.Placeholder {
		t.Errorf("the reviewed pack's own messages stay unmarked: %+v", conf)
	}
	if got := strings.Join(BuiltinTexts().MissingKeys(), ","); got != "" {
		t.Errorf("the built-in pack misses %s", got)
	}
}

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// TestReceiptDaysInTheBuyersZone: an order paid at 23:30 UTC on 5 December
// is the 6th in Warsaw, and its date and deadline say so; a timezone: of
// UTC keeps the 5th.
func TestReceiptDaysInTheBuyersZone(t *testing.T) {
	paid := time.Date(2026, 12, 5, 23, 30, 0, 0, time.UTC)
	deadline := paid.AddDate(0, 0, 14)
	rec := ConsentRecord{Reference: "o-1", Lang: "pl", PaidAt: &paid, Deadline: &deadline}
	f, err := NewConsentFlow(ConsentConfig{}, "", t.TempDir(), "https://pay.example", []byte("k"))
	if err != nil {
		t.Fatal(err)
	}
	if v := f.vals(rec); v["date"] != "2026-12-06" || v["deadline"] != "2026-12-20" {
		t.Errorf("pl by default: date %s deadline %s, want 2026-12-06 and 2026-12-20", v["date"], v["deadline"])
	}
	if got := f.stamp(paid); got != "2026-12-06 00:30 CET" {
		t.Errorf("stamp = %q, want 2026-12-06 00:30 CET", got)
	}
	f, err = NewConsentFlow(ConsentConfig{Timezone: "UTC"}, "", t.TempDir(), "https://pay.example", []byte("k"))
	if err != nil {
		t.Fatal(err)
	}
	if v := f.vals(rec); v["date"] != "2026-12-05" || f.stamp(paid) != "2026-12-05 23:30 UTC" {
		t.Errorf("timezone: UTC: date %s stamp %s", v["date"], f.stamp(paid))
	}
	f, err = NewConsentFlow(ConsentConfig{Lang: "en"}, "", t.TempDir(), "https://pay.example", []byte("k"))
	if err != nil || f.stamp(paid) != "2026-12-05 23:30 UTC" {
		t.Errorf("lang en, no timezone: UTC; got %v %q", err, f.stamp(paid))
	}
	c := liveConfig()
	c.Mode = "sandbox"
	c.Consent = &ConsentConfig{Timezone: "Mars/Olympus"}
	if got := problems(c); !strings.Contains(got, `consent.timezone: "Mars/Olympus" is not a time zone`) {
		t.Errorf("an unknown zone: want a consent.timezone problem, got\n%s", got)
	}
}
