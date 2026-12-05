package payments

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SignatureHeader carries the kit's signature on each event it sends the
// app: "t=<unix seconds>,v1=<hex HMAC-SHA256(events_secret, "<t>.<body>")>".
const SignatureHeader = "Payments-Kit-Signature"

// EventIDHeader names the event on each delivery, so an app can log it
// before it parses the body.
const EventIDHeader = "Payments-Kit-Event-Id"

// Tolerance is how old a signed timestamp may be (either way) before the
// signature counts as stale: a captured request replayed later is refused.
const Tolerance = 5 * time.Minute

// Sign returns the signature header value for body at t.
func Sign(secret []byte, t time.Time, body []byte) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac(secret, ts, body))
}

func mac(secret []byte, ts string, body []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(ts))
	m.Write([]byte("."))
	m.Write(body)
	return m.Sum(nil)
}

// Verify checks a header made by Sign: the HMAC in constant time, and the
// timestamp within Tolerance of now. Any failure wraps ErrSignature.
// An app written in Go calls it on each delivery with its events_secret;
// docs/payments.md has the same check in TypeScript. It has no memory: an
// app uses a Verifier, which also refuses a replay inside the window.
func Verify(secret []byte, header string, body []byte, now time.Time) error {
	if len(secret) == 0 {
		return fmt.Errorf("%w: no secret to check against", ErrSignature)
	}
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	if ts == "" || len(sigs) == 0 {
		return fmt.Errorf("%w: header wants t=<unix>,v1=<hex>", ErrSignature)
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: t is not a unix time", ErrSignature)
	}
	if d := now.Sub(time.Unix(sec, 0)); d > Tolerance || d < -Tolerance {
		return fmt.Errorf("%w: timestamp is %s away from now (allowed %s)", ErrSignature, d.Round(time.Second), Tolerance)
	}
	want := mac(secret, ts, body)
	for _, s := range sigs {
		got, err := hex.DecodeString(s)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return fmt.Errorf("%w: no v1 matches", ErrSignature)
}

// linkKey derives the key that signs the buyer's withdrawal and cancel
// links from events_secret, so the links need no secret of their own and
// a link's signature is never an event signature.
func linkKey(eventsSecret []byte) []byte {
	m := hmac.New(sha256.New, eventsSecret)
	m.Write([]byte("payments-kit buyer links"))
	return m.Sum(nil)
}

// ErrReplay is a delivery the Verifier already passed: the same event with
// the same signed timestamp. It wraps ErrSignature.
var ErrReplay = fmt.Errorf("%w: replayed delivery", ErrSignature)

// verifierMax bounds a Verifier's store. Entries leave once their timestamp
// is past the window, so it only fills with deliveries signed in the last
// Tolerance; full of those, a delivery is refused and the kit retries it.
const verifierMax = 65536

// Verifier is Verify plus a replay check: it remembers each event it passed,
// by "<provider>/<id>" from the signed body (Payments-Kit-Event-Id is not
// signed) and the signed t, for as long as that t is inside the window.
// A captured delivery sent again is refused; the kit's own retry of an event
// the app didn't answer 2xx to carries a fresh t and passes. One Verifier
// per events_secret, shared by every request; safe for concurrent use.
// Its memory is the process's: a restart forgets it, so the app still
// stores events by id and handles one id once.
type Verifier struct {
	secret []byte
	max    int
	mu     sync.Mutex
	seen   map[string]int64 // "<provider>/<id>@<t>" -> t
}

func NewVerifier(secret []byte) *Verifier {
	return &Verifier{secret: secret, max: verifierMax, seen: map[string]int64{}}
}

// Verify checks header and body as Verify does, then refuses a delivery it
// passed before (ErrReplay). Only a delivery that verifies is remembered.
func (v *Verifier) Verify(header string, body []byte, now time.Time) error {
	if err := Verify(v.secret, header, body, now); err != nil {
		return err
	}
	var ev struct {
		ID       string `json:"id"`
		Provider string `json:"provider"`
	}
	if err := json.Unmarshal(body, &ev); err != nil || ev.ID == "" {
		return fmt.Errorf("%w: body has no event id to check for a replay", ErrSignature)
	}
	sec, _ := strconv.ParseInt(signedTime(header), 10, 64)
	key := ev.Provider + "/" + ev.ID + "@" + strconv.FormatInt(sec, 10)
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.seen[key]; ok {
		return fmt.Errorf("%w: event %s/%s signed at %d", ErrReplay, ev.Provider, ev.ID, sec)
	}
	if len(v.seen) >= v.max {
		oldest := now.Add(-Tolerance).Unix()
		for k, t := range v.seen {
			if t < oldest {
				delete(v.seen, k)
			}
		}
		if len(v.seen) >= v.max {
			return fmt.Errorf("%w: %d deliveries in the last %s, the replay store is full", ErrSignature, len(v.seen), Tolerance)
		}
	}
	v.seen[key] = sec
	return nil
}

func (v *Verifier) size() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.seen)
}

// signedTime is the header's t, as Verify read it.
func signedTime(header string) string {
	ts := ""
	for _, part := range strings.Split(header, ",") {
		if k, val, ok := strings.Cut(strings.TrimSpace(part), "="); ok && k == "t" {
			ts = val
		}
	}
	return ts
}
