package przelewy24

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kacperwerema/dark-factory/internal/jsonfile"
	"github.com/kacperwerema/dark-factory/internal/payments"
)

// record is one P24 transaction, one file each. It holds the buyer's email
// and a card reference, so it is 0600 and never sent to the app.
type record struct {
	Session   string         `json:"session"` // P24's sessionId and the payment id
	Key       string         `json:"key,omitempty"`
	ChargeKey string         `json:"charge_key,omitempty"` // a renewal charge's
	Amount    payments.Money `json:"amount"`
	Reference string         `json:"reference"`
	Email     string         `json:"email,omitempty"`
	Country   string         `json:"country,omitempty"`

	SubscriptionID string            `json:"subscription_id,omitempty"`
	Interval       payments.Interval `json:"interval,omitempty"`
	SuccessURL     string            `json:"success_url,omitempty"`
	CancelURL      string            `json:"cancel_url,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	// Token is set once P24 registered the transaction.
	Token string `json:"token,omitempty"`
	// SentAt: card/charge was called (written before the call).
	SentAt *time.Time `json:"sent_at,omitempty"`

	// Notified: a correctly signed notification for our amount came.
	Notified   *time.Time `json:"notified,omitempty"`
	OrderID    int64      `json:"order_id,omitempty"`
	MethodID   int64      `json:"method_id,omitempty"`
	Tries      int        `json:"tries,omitempty"` // verify calls that failed
	NextVerify *time.Time `json:"next_verify,omitempty"`
	// Verified: P24 confirmed it. Only then is it paid.
	Verified      *time.Time      `json:"verified,omitempty"`
	Method        payments.Method `json:"method,omitempty"`
	Failed        *time.Time      `json:"failed,omitempty"`
	FailureReason string          `json:"failure_reason,omitempty"`

	CardRef    string     `json:"card_ref,omitempty"`
	CardExpiry *time.Time `json:"card_expiry,omitempty"`
	CardEnded  bool       `json:"card_ended,omitempty"`

	Refunds    []refund   `json:"refunds,omitempty"`
	NextRefund *time.Time `json:"next_refund,omitempty"` // when to ask P24 about open ones
	// Outbox is what the app has not accepted yet.
	Outbox []payments.Event `json:"outbox,omitempty"`
}

// Local refund states.
const (
	refundSent     = "sent" // written before the call; the outcome is unknown
	refundAccepted = "accepted"
	refundComplete = "completed"
	refundRejected = "rejected"
)

type refund struct {
	ID     string `json:"id"` // requestId and refundsUuid
	Amount int64  `json:"amount"`
	State  string `json:"state"`
	// At is when it was asked for.
	At time.Time `json:"at"`
}

func (r record) checkout() payments.Checkout {
	return payments.Checkout{
		ID: r.Session, URL: host + "/trnRequest/" + r.Token, PaymentID: r.Session,
		SubscriptionID: r.SubscriptionID, ExpiresAt: r.ExpiresAt,
	}
}

// payment is the record as a payment, nothing refunded.
func (r record) payment() payments.Payment {
	return r.paid(0)
}

// paid is the record as a payment with refunded minor units given back.
func (r record) paid(refunded int64) payments.Payment {
	p := payments.Payment{
		ID: r.Session, State: payments.PaymentPending, Amount: r.Amount, Refunded: refunded, Method: r.Method,
		Reference: r.Reference, SubscriptionID: r.SubscriptionID, ChargeKey: r.ChargeKey,
	}
	switch {
	case r.Verified == nil && r.Failed != nil:
		p.State, p.FailureReason = payments.PaymentFailed, r.FailureReason
	case r.Verified == nil:
	case refunded == 0:
		p.State = payments.PaymentPaid
	case refunded < r.Amount.Amount:
		p.State = payments.PaymentPartiallyRefunded
	default:
		p.State = payments.PaymentRefunded
	}
	return p
}

func (r record) clone() record {
	r.Refunds, r.Outbox = slices.Clone(r.Refunds), slices.Clone(r.Outbox)
	return r
}

// refunded sums the refunds in the given states.
func (r record) refunded(states ...string) int64 {
	var n int64
	for _, x := range r.Refunds {
		if slices.Contains(states, x.State) {
			n += x.Amount
		}
	}
	return n
}

// state is every record, in memory and on disk. One kit runs per state dir.
type state struct {
	dir   string
	mu    sync.Mutex
	recs  map[string]record
	keys  map[string]string // idempotency key → session
	subs  map[string]string // subscription id → its checkout's session
	chgs  map[string]string // charge key → session
	locks sync.Map
}

func openState(dir string) (*state, error) {
	s := &state{dir: filepath.Join(dir, Name), recs: map[string]record{}, keys: map[string]string{}, subs: map[string]string{}, chgs: map[string]string{}}
	es, err := os.ReadDir(s.dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var recs []record
	for _, e := range es {
		if filepath.Ext(e.Name()) != ".json" {
			continue
		}
		path := filepath.Join(s.dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var r record
		if err := json.Unmarshal(data, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if r.Session != strings.TrimSuffix(e.Name(), ".json") {
			return nil, fmt.Errorf("%s: holds session %q", path, r.Session)
		}
		recs = append(recs, r)
	}
	// Oldest first: a key's later session replaces one that got no token or died.
	slices.SortFunc(recs, func(a, b record) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for _, r := range recs {
		s.index(r)
	}
	return s, nil
}

func (s *state) index(r record) {
	s.recs[r.Session] = r
	// A key stays with its newest session when an older one is saved again.
	if r.Key != "" && !s.recs[s.keys[r.Key]].CreatedAt.After(r.CreatedAt) {
		s.keys[r.Key] = r.Session
	}
	if r.ChargeKey != "" {
		s.chgs[r.ChargeKey] = r.Session
	} else if r.SubscriptionID != "" {
		s.subs[r.SubscriptionID] = r.Session
	}
}

// save writes r to disk, then to memory.
func (s *state) save(r record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	r = r.clone()
	if err := jsonfile.Write(filepath.Join(s.dir, r.Session+".json"), r, 0o600); err != nil {
		return err
	}
	s.index(r)
	return nil
}

func (s *state) get(session string) (record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.recs[session]
	return r.clone(), ok
}

func (s *state) via(m map[string]string, k string) (record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.recs[m[k]]
	return r.clone(), ok
}

func (s *state) byKey(k string) (record, bool)           { return s.via(s.keys, k) }
func (s *state) bySubscription(id string) (record, bool) { return s.via(s.subs, id) }
func (s *state) byCharge(k string) (record, bool)        { return s.via(s.chgs, k) }

// sessions lists every session, oldest first.
func (s *state) sessions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var rs []record
	for _, r := range s.recs {
		rs = append(rs, r)
	}
	slices.SortFunc(rs, func(a, b record) int { return a.CreatedAt.Compare(b.CreatedAt) })
	var out []string
	for _, r := range rs {
		out = append(out, r.Session)
	}
	return out
}

// lock serialises work on one session or key; it returns the unlock.
func (s *state) lock(name string) func() {
	m, _ := s.locks.LoadOrStore(name, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}
