package przelewy24

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/kacperwerema/dark-factory/internal/payments"
)

// notification is P24's transaction result (R, TransactionResult).
type notification struct {
	MerchantID   int64  `json:"merchantId"`
	PosID        int64  `json:"posId"`
	SessionID    string `json:"sessionId"`
	Amount       int64  `json:"amount"`
	OriginAmount int64  `json:"originAmount"`
	Currency     string `json:"currency"`
	OrderID      int64  `json:"orderId"`
	MethodID     int64  `json:"methodId"`
	Statement    string `json:"statement"`
	Sign         string `json:"sign"`
}

// refundResult is P24's refund notification (R, TransactionRefundResult).
type refundResult struct {
	OrderID     int64  `json:"orderId"`
	SessionID   string `json:"sessionId"`
	MerchantID  int64  `json:"merchantId"`
	RequestID   string `json:"requestId"`
	RefundsUUID string `json:"refundsUuid"`
	Amount      int64  `json:"amount"`
	Currency    string `json:"currency"`
	Timestamp   int64  `json:"timestamp"`
	Status      *int   `json:"status"`
	Sign        string `json:"sign"`
}

// The statuses in a refund notification.
const (
	refundResultDone     = 0
	refundResultRejected = 1
)

// cardResult is P24's additional card notification, asked for on renewal
// charges only (R, CardNotificationExt and CardNotificationExtN).
type cardResult struct {
	Amount       int64   `json:"amount"`
	ThreeDS      bool    `json:"3ds"`
	Method       int64   `json:"method"`
	RefID        string  `json:"refId"`
	OrderID      int64   `json:"orderId"`
	SessionID    string  `json:"sessionId"`
	BIN          int64   `json:"bin"`
	Masked       string  `json:"maskedCCNumber"`
	CCExp        string  `json:"ccExp"`
	Hash         string  `json:"hash"`
	CardCountry  string  `json:"cardCountry"`
	Risk         int64   `json:"risk"`
	Liability    bool    `json:"liabilityshift"`
	ErrorCode    *string `json:"errorCode"`
	ErrorMessage string  `json:"errorMessage"`
	Sign         string  `json:"sign"`
}

func sameSign(got, want string) error {
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return payments.ErrSignature
	}
	return nil
}

// ParseWebhook checks the sign in the body (P24's headers carry none), then
// acts on the message. A payment is an event only once P24 verified it.
func (p *Provider) ParseWebhook(_ http.Header, body []byte) ([]payments.Event, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(body, &keys); err != nil {
		return nil, fmt.Errorf("not P24's JSON: %w", payments.ErrSignature)
	}
	// Routed by the sign: the keys a body has are not signed, so a kind's
	// own keys only pick whose refusal is reported when no sign matches.
	paid, perr := p.paidSigned(body)
	if perr == nil {
		return p.paidNotified(paid)
	}
	ref, rerr := p.refundSigned(body)
	if rerr == nil {
		return p.refundNotified(ref)
	}
	card, cerr := p.cardSigned(body)
	if cerr == nil {
		return p.cardNotified(card)
	}
	has := func(k string) bool { _, ok := keys[k]; return ok }
	switch {
	case has("refundsUuid"):
		return nil, rerr
	case has("originAmount"):
		return nil, perr
	case has("3ds"):
		return nil, cerr
	}
	return nil, fmt.Errorf("not a notification the adapter asked for: %w", payments.ErrSignature)
}

func decode(body []byte, v any) error {
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("notification: %v: %w", err, payments.ErrSignature)
	}
	return nil
}

// paidSigned is the body as a transaction result, if its sign is one.
func (p *Provider) paidSigned(body []byte) (notification, error) {
	var n notification
	if err := decode(body, &n); err != nil {
		return n, err
	}
	return n, sameSign(n.Sign, sign(
		field{"merchantId", n.MerchantID}, field{"posId", n.PosID}, field{"sessionId", n.SessionID},
		field{"amount", n.Amount}, field{"originAmount", n.OriginAmount}, field{"currency", n.Currency},
		field{"orderId", n.OrderID}, field{"methodId", n.MethodID}, field{"statement", n.Statement},
		field{"crc", p.crc}))
}

func (p *Provider) paidNotified(n notification) ([]payments.Event, error) {
	if n.MerchantID != p.opt.merchantID || n.PosID != p.opt.posID {
		return nil, fmt.Errorf("notification for merchant %d, shop %d: not ours", n.MerchantID, n.PosID)
	}
	defer p.st.lock(n.SessionID)()
	rec, ok := p.st.get(n.SessionID)
	if !ok {
		return nil, fmt.Errorf("notification for session %s: %w", n.SessionID, payments.ErrNotFound)
	}
	if n.Amount != rec.Amount.Amount || n.OriginAmount != rec.Amount.Amount || n.Currency != rec.Amount.Currency {
		return nil, fmt.Errorf("notification for %s: paid %d of %d %s, registered %s: not verified", n.SessionID, n.Amount, n.OriginAmount, n.Currency, rec.Amount)
	}
	if rec.Verified != nil {
		if rec.OrderID != n.OrderID {
			return nil, fmt.Errorf("notification for %s: order %d, but order %d is the one verified", n.SessionID, n.OrderID, rec.OrderID)
		}
		return []payments.Event{p.paidEvent(rec)}, nil
	}
	if rec.Notified == nil || rec.OrderID != n.OrderID {
		now := p.now()
		rec.Notified, rec.OrderID, rec.MethodID, rec.Tries, rec.NextVerify = &now, n.OrderID, n.MethodID, 0, nil
		if err := p.st.save(rec); err != nil {
			return nil, err
		}
	}
	ev, err := p.confirm(context.Background(), rec)
	if err != nil {
		return nil, err
	}
	return []payments.Event{ev}, nil
}

// confirm verifies a notified payment and puts its event in the outbox; the
// caller holds the session's lock. A failure is tried again by Pending.
func (p *Provider) confirm(ctx context.Context, rec record) (payments.Event, error) {
	if err := p.verify(ctx, rec, rec.OrderID); err != nil {
		// A verify whose answer was lost: P24 shows it as paid.
		if tx, lerr := p.lookup(ctx, rec.Session); lerr == nil && tx.Status == txPaid && tx.OrderID == rec.OrderID &&
			tx.Amount == rec.Amount.Amount && tx.Currency == rec.Amount.Currency {
			return p.settled(ctx, rec)
		}
		rec.Tries++
		next := p.now().Add(time.Duration(min(rec.Tries, 60)) * time.Minute)
		rec.NextVerify = &next
		if serr := p.st.save(rec); serr != nil {
			return payments.Event{}, serr
		}
		return payments.Event{}, fmt.Errorf("payment %s is not verified: %w", rec.Session, err)
	}
	return p.settled(ctx, rec)
}

// settled marks a payment verified.
func (p *Provider) settled(ctx context.Context, rec record) (payments.Event, error) {
	now := p.now()
	rec.Verified, rec.NextVerify, rec.Failed, rec.FailureReason = &now, nil, nil, ""
	// On disk before anything else is asked of P24: it doesn't re-send now.
	rec.Outbox = append(slices.Clone(rec.Outbox), p.paidEvent(rec))
	if err := p.st.save(rec); err != nil {
		return payments.Event{}, err
	}
	rec.Method = p.method(ctx, rec.MethodID)
	if rec.SubscriptionID != "" && rec.ChargeKey == "" {
		if err := p.readCard(ctx, &rec); err != nil {
			p.Log.Printf("%s: %s: the card reference wasn't read yet, the first renewal asks again: %v", Name, rec.Session, err)
		}
	}
	ev := p.paidEvent(rec)
	rec.Outbox[len(rec.Outbox)-1] = ev
	return ev, p.st.save(rec)
}

func (p *Provider) paidEvent(rec record) payments.Event {
	pay := rec.payment()
	ev := payments.Event{
		ID: "paid-" + strconv.FormatInt(rec.OrderID, 10), Type: payments.EventPaymentPaid, Provider: Name,
		Occurred: *rec.Verified, Reference: rec.Reference, Payment: &pay,
	}
	if rec.SubscriptionID != "" && rec.ChargeKey == "" {
		ev.Subscription = &payments.Subscription{
			ID: rec.SubscriptionID, State: payments.SubscriptionActive, Price: rec.Amount, Interval: rec.Interval,
			Reference: rec.Reference, Mandate: &payments.Mandate{ID: mandateID(rec.Session), ExpiresAt: rec.CardExpiry},
		}
	}
	return ev
}

// fail marks a payment failed and puts its event in the outbox; the caller
// holds the session's lock.
func (p *Provider) fail(rec record, reason string) (payments.Event, error) {
	now := p.now()
	rec.Failed, rec.FailureReason = &now, reason
	pay := rec.payment()
	ev := payments.Event{
		ID: "failed-" + rec.Session, Type: payments.EventPaymentFailed, Provider: Name,
		Occurred: now, Reference: rec.Reference, Payment: &pay,
	}
	rec.Outbox = append(slices.Clone(rec.Outbox), ev)
	return ev, p.st.save(rec)
}

// refundSigned is the body as a refund result, if its sign is one.
func (p *Provider) refundSigned(body []byte) (refundResult, error) {
	var n refundResult
	if err := decode(body, &n); err != nil {
		return n, err
	}
	if n.Status == nil {
		return n, fmt.Errorf("refund notification without a status: %w", payments.ErrSignature)
	}
	return n, sameSign(n.Sign, sign(
		field{"orderId", n.OrderID}, field{"sessionId", n.SessionID}, field{"refundsUuid", n.RefundsUUID},
		field{"merchantId", n.MerchantID}, field{"amount", n.Amount}, field{"currency", n.Currency},
		field{"status", int64(*n.Status)}, field{"crc", p.crc}))
}

// refundNotified is a refund's outcome. A completed one is payment.refunded;
// a rejected one has no neutral event: it is logged and stops counting.
func (p *Provider) refundNotified(n refundResult) ([]payments.Event, error) {
	if n.MerchantID != p.opt.merchantID {
		return nil, fmt.Errorf("refund notification for merchant %d: not ours", n.MerchantID)
	}
	defer p.st.lock(n.SessionID)()
	rec, ok := p.st.get(n.SessionID)
	if !ok || rec.OrderID != n.OrderID || rec.Verified == nil {
		return nil, fmt.Errorf("refund notification for session %s, order %d: %w", n.SessionID, n.OrderID, payments.ErrNotFound)
	}
	if n.Amount <= 0 || n.Currency != rec.Amount.Currency {
		return nil, fmt.Errorf("refund notification for %s: %d %s", n.SessionID, n.Amount, n.Currency)
	}
	id := n.RefundsUUID
	if id == "" {
		// From signed fields only, so a replay can't make a second refund. Two
		// panel refunds of one amount are then one: the only other field,
		// timestamp, is unsigned and is when the notification was sent (R).
		id = "panel-" + hexHash(strconv.FormatInt(n.OrderID, 10), strconv.FormatInt(n.Amount, 10))
	}
	i := slices.IndexFunc(rec.Refunds, func(r refund) bool { return r.ID == id })
	if i < 0 {
		// Refunded in the P24 panel.
		rec.Refunds = append(rec.Refunds, refund{ID: id, Amount: n.Amount, State: refundAccepted, At: p.now()})
		i = len(rec.Refunds) - 1
	}
	was := rec.Refunds[i].State
	switch *n.Status {
	case refundResultDone:
		if n.Amount != rec.Refunds[i].Amount {
			return nil, fmt.Errorf("refund notification for %s: %d, asked for %d", n.SessionID, n.Amount, rec.Refunds[i].Amount)
		}
	case refundResultRejected:
		if was == refundComplete {
			return nil, fmt.Errorf("refund %s of %s: rejected after it was completed", id, n.SessionID)
		}
		rec.Refunds[i].State = refundRejected
		p.Log.Printf("%s: P24 rejected the refund %s of %d %s on %s", Name, id, n.Amount, n.Currency, n.SessionID)
		return nil, p.st.save(rec)
	default:
		return nil, fmt.Errorf("refund notification for %s: unknown status %d", n.SessionID, *n.Status)
	}
	ev := p.refundDone(&rec, i)
	if was == refundComplete {
		rec.Outbox = rec.Outbox[:len(rec.Outbox)-1] // a repeat: the app has it, or the outbox does
	}
	return []payments.Event{ev}, p.st.save(rec)
}

// refundDone marks refund i completed and puts its event in the outbox: P24's
// documents don't say that a refund notification is sent again.
func (p *Provider) refundDone(rec *record, i int) payments.Event {
	rec.Refunds[i].State = refundComplete
	x, pay := rec.Refunds[i], rec.paid(rec.refunded(refundComplete))
	ref := rec.refundOf(x)
	ev := payments.Event{
		ID: "refund-" + x.ID, Type: payments.EventPaymentRefunded, Provider: Name, Occurred: p.now(),
		Reference: rec.Reference, Payment: &pay, Refund: &ref,
	}
	rec.Outbox = append(rec.Outbox, ev)
	return ev
}

// cardSigned is the body as a card notification, if its sign is one.
func (p *Provider) cardSigned(body []byte) (cardResult, error) {
	var n cardResult
	if err := decode(body, &n); err != nil {
		return n, err
	}
	fs := []field{{"amount", n.Amount}, {"3ds", n.ThreeDS}, {"method", n.Method}}
	if n.ErrorCode != nil {
		fs = append(fs, field{"orderId", n.OrderID}, field{"sessionId", n.SessionID},
			field{"errorCode", *n.ErrorCode}, field{"errorMessage", n.ErrorMessage})
	} else {
		fs = append(fs, field{"refId", n.RefID}, field{"orderId", n.OrderID}, field{"sessionId", n.SessionID},
			field{"bin", n.BIN}, field{"maskedCCNumber", n.Masked}, field{"ccExp", n.CCExp}, field{"hash", n.Hash},
			field{"cardCountry", n.CardCountry}, field{"risk", n.Risk}, field{"liabilityshift", n.Liability})
	}
	return n, sameSign(n.Sign, sign(append(fs, field{"crc", p.crc})...))
}

// cardNotified is the additional card notification. Only a failed renewal
// charge is an event. A failed try on the hosted page is not: the buyer may
// pay another way until the time limit. A successful one is followed by the
// transaction result.
func (p *Provider) cardNotified(n cardResult) ([]payments.Event, error) {
	defer p.st.lock(n.SessionID)()
	rec, ok := p.st.get(n.SessionID)
	if !ok {
		return nil, fmt.Errorf("card notification for session %s: %w", n.SessionID, payments.ErrNotFound)
	}
	if n.ErrorCode == nil || rec.ChargeKey == "" || rec.Verified != nil || rec.Notified != nil {
		return nil, nil
	}
	if rec.Failed != nil {
		pay := rec.payment()
		return []payments.Event{{ID: "failed-" + rec.Session, Type: payments.EventPaymentFailed, Provider: Name, Occurred: *rec.Failed, Reference: rec.Reference, Payment: &pay}}, nil
	}
	ev, err := p.fail(rec, clip("card declined: "+*n.ErrorCode+" "+n.ErrorMessage, 200))
	if err != nil {
		return nil, err
	}
	return []payments.Event{ev}, nil
}

// Pending verifies what was notified and not verified yet, looks up each
// checkout whose time is over, and returns what the app has not taken.
func (p *Provider) Pending(ctx context.Context) ([]payments.Event, error) {
	var out []payments.Event
	for _, id := range p.st.sessions() {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		out = append(out, p.pendingOne(ctx, id)...)
	}
	return out, nil
}

func (p *Provider) pendingOne(ctx context.Context, id string) []payments.Event {
	rec, _ := p.st.get(id)
	now := p.now()
	unverified := rec.Notified != nil && rec.Verified == nil &&
		(rec.NextVerify == nil || !now.Before(*rec.NextVerify)) && now.Before(rec.Notified.AddDate(0, 0, verifyDays))
	expired := rec.ChargeKey == "" && rec.Token != "" && rec.Notified == nil && rec.Verified == nil && rec.Failed == nil &&
		now.After(rec.ExpiresAt.Add(expirySlack)) && (rec.NextVerify == nil || !now.Before(*rec.NextVerify))
	refunding := rec.refunded(refundSent, refundAccepted) > 0 && (rec.NextRefund == nil || !now.Before(*rec.NextRefund))
	if !unverified && !expired && !refunding && len(rec.Outbox) == 0 {
		return nil
	}
	defer p.st.lock(id)()
	rec, _ = p.st.get(id)
	var err error
	switch {
	case refunding:
		next := now.Add(refundEvery)
		rec.NextRefund = &next
		err = p.settleRefunds(ctx, &rec)
	case rec.Verified != nil:
	case unverified:
		_, err = p.confirm(ctx, rec)
	case expired && rec.Notified == nil && rec.Failed == nil:
		_, err = p.resolve(ctx, rec, true)
		if err != nil {
			rec.Tries++
			next := now.Add(time.Duration(min(rec.Tries, 60)) * time.Minute)
			rec.NextVerify = &next
			if serr := p.st.save(rec); serr != nil {
				err = serr
			}
		}
	}
	if err != nil {
		p.Log.Printf("%s: %v", Name, err)
	}
	rec, _ = p.st.get(id)
	return rec.Outbox
}

// resolve asks P24 where an unsettled payment stands, for a notification that
// never came; over says that unpaid now means failed. The caller holds the
// session's lock.
func (p *Provider) resolve(ctx context.Context, rec record, over bool) (record, error) {
	tx, err := p.lookup(ctx, rec.Session)
	if isNotFound(err) {
		tx, err = transaction{Status: txNone}, nil
	}
	if err != nil {
		return rec, err
	}
	switch tx.Status {
	case txAdvance, txPaid:
		if tx.Amount != rec.Amount.Amount || tx.Currency != rec.Amount.Currency {
			return rec, fmt.Errorf("payment %s: P24 says %d %s, registered %s: not verified", rec.Session, tx.Amount, tx.Currency, rec.Amount)
		}
		now := p.now()
		rec.Notified, rec.OrderID, rec.MethodID = &now, tx.OrderID, tx.Method
		if err := p.st.save(rec); err != nil {
			return rec, err
		}
		if tx.Status == txAdvance {
			_, err = p.confirm(ctx, rec)
		} else {
			// Verified already, by the call whose answer was lost.
			_, err = p.settled(ctx, rec)
		}
	case txNone, txReturned:
		if rec.Failed == nil && (over || tx.Status == txReturned) {
			reason := "not paid in time"
			if tx.Status == txReturned {
				reason = "P24 returned the payment to the buyer"
			}
			_, err = p.fail(rec, reason)
		}
	default:
		err = fmt.Errorf("payment %s: unknown P24 status %d", rec.Session, tx.Status)
	}
	if err != nil {
		return rec, err
	}
	rec, _ = p.st.get(rec.Session)
	return rec, nil
}

// Delivered takes an event the app accepted out of the outbox.
func (p *Provider) Delivered(id string) error {
	for _, s := range p.st.sessions() {
		rec, _ := p.st.get(s)
		is := func(e payments.Event) bool { return e.ID == id }
		if !slices.ContainsFunc(rec.Outbox, is) {
			continue
		}
		defer p.st.lock(s)()
		rec, _ = p.st.get(s)
		rec.Outbox = slices.DeleteFunc(rec.Outbox, is)
		return p.st.save(rec)
	}
	return nil
}
