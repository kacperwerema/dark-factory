package przelewy24

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/kacperwerema/dark-factory/internal/payments"
)

// refundInfo is one refund in refund/by/orderId.
type refundInfo struct {
	RequestID string `json:"requestId"`
	Status    int    `json:"status"`
	Amount    int64  `json:"amount"`
}

// refundEvery is how often an open refund is looked up, beside its notification.
const refundEvery = time.Hour

// The statuses in refund/by/orderId: not those of the notification.
const (
	refundDone = 1 // 2 pending execution, 3 awaiting P24's approval
	refundNo   = 4
)

func (p *Provider) refundsAt(ctx context.Context, orderID int64) ([]refundInfo, error) {
	var out struct {
		Data struct {
			Refunds []refundInfo `json:"refunds"`
		} `json:"data"`
	}
	err := p.call(ctx, http.MethodGet, "/refund/by/orderId/"+strconv.FormatInt(orderID, 10), nil, &out)
	if isNotFound(err) { // no refund for this order
		return nil, nil
	}
	return out.Data.Refunds, err
}

// Refund asks P24 for a refund; payment.refunded follows when P24 says it is
// done. The request is on disk before it is sent, under an id made from the
// idempotency key, so a lost answer is looked up instead of sent twice.
func (p *Provider) Refund(ctx context.Context, r payments.RefundRequest) (payments.Refund, error) {
	defer p.st.lock(r.PaymentID)()
	rec, ok := p.st.get(r.PaymentID)
	if !ok {
		return payments.Refund{}, fmt.Errorf("payment %s: %w", r.PaymentID, payments.ErrNotFound)
	}
	if rec.Verified == nil {
		return payments.Refund{}, fmt.Errorf("payment %s is %s: only a paid payment is refunded", rec.Session, rec.payment().State)
	}
	if err := p.settleRefunds(ctx, &rec); err != nil {
		return payments.Refund{}, err
	}
	id := randomHex()
	if r.IdempotencyKey != "" {
		id = hexHash("refund", rec.Session, r.IdempotencyKey)
	}
	i := slices.IndexFunc(rec.Refunds, func(x refund) bool { return x.ID == id })
	if i >= 0 {
		x := rec.Refunds[i]
		switch {
		case r.Amount != 0 && r.Amount != x.Amount:
			return payments.Refund{}, fmt.Errorf("idempotency_key: already used for a refund of %d", x.Amount)
		case x.State == refundRejected:
			return payments.Refund{}, fmt.Errorf("refund of %s under this idempotency_key was rejected by P24: use another key", rec.Session)
		case x.State != refundSent:
			return rec.refundOf(x), nil
		}
		// P24 doesn't list it: sent again under the same requestId.
	} else {
		left := rec.Amount.Amount - rec.refunded(refundSent, refundAccepted, refundComplete)
		amt := r.Amount
		if amt == 0 {
			amt = left
		}
		if amt <= 0 || amt > left {
			return payments.Refund{}, fmt.Errorf("refund of %d is more than the %d %s left on %s", amt, left, rec.Amount.Currency, rec.Session)
		}
		i = len(rec.Refunds)
		rec.Refunds = append(rec.Refunds, refund{ID: id, Amount: amt, State: refundSent, At: p.now()})
		if err := p.st.save(rec); err != nil {
			return payments.Refund{}, err
		}
	}
	amt := rec.Refunds[i].Amount
	reason := r.Reason
	if reason == "" {
		reason = "Refund"
	}
	var out struct {
		Data []struct {
			Status  bool   `json:"status"`
			Message string `json:"message"`
		} `json:"data"`
	}
	err := p.call(ctx, http.MethodPost, "/transaction/refund", map[string]any{
		"requestId": id, "refundsUuid": id, "urlStatus": p.webhookURL,
		"refunds": []map[string]any{{
			"orderId": rec.OrderID, "sessionId": rec.Session, "amount": amt, "description": clip(reason, 35),
		}},
	}, &out)
	if err == nil && (len(out.Data) != 1 || !out.Data[0].Status) {
		err = &apiError{Path: "/transaction/refund", Status: http.StatusConflict, Msg: "not accepted"}
		if len(out.Data) == 1 {
			err.(*apiError).Msg = clip(out.Data[0].Message, 200)
		}
	}
	var ae *apiError
	switch {
	case err == nil:
		rec.Refunds[i].State = refundAccepted
	case errors.As(err, &ae) && ae.Status == http.StatusBadRequest && ae.Msg != "Invalid input parameters":
		// "Request already exists", "Concurent call": P24 may have it.
		if lerr := p.settleRefunds(ctx, &rec); lerr != nil {
			return payments.Refund{}, lerr
		}
		switch rec.Refunds[i].State {
		case refundRejected:
			return payments.Refund{}, err
		case refundSent:
			return payments.Refund{}, fmt.Errorf("refund of %s: outcome unknown, ask again with the same idempotency_key: %w", rec.Session, err)
		}
		return rec.refundOf(rec.Refunds[i]), nil
	case errors.As(err, &ae) && ae.refused():
		rec.Refunds[i].State = refundRejected
		if serr := p.st.save(rec); serr != nil {
			return payments.Refund{}, serr
		}
		return payments.Refund{}, err
	default:
		return payments.Refund{}, fmt.Errorf("refund of %s: outcome unknown, ask again with the same idempotency_key: %w", rec.Session, err)
	}
	if err := p.st.save(rec); err != nil {
		return payments.Refund{}, err
	}
	return rec.refundOf(rec.Refunds[i]), nil
}

func (r record) refundOf(x refund) payments.Refund {
	return payments.Refund{ID: x.ID, PaymentID: r.Session, Amount: payments.Money{Amount: x.Amount, Currency: r.Amount.Currency}}
}

// settleRefunds asks P24 about each open refund. One it lists was accepted,
// done or rejected; one it doesn't list stays as it is, counted, until a day
// has passed. The caller holds the session's lock.
func (p *Provider) settleRefunds(ctx context.Context, rec *record) error {
	if rec.refunded(refundSent, refundAccepted) == 0 {
		return nil
	}
	at, err := p.refundsAt(ctx, rec.OrderID)
	if err != nil {
		return fmt.Errorf("refunds of %s: %w", rec.Session, err)
	}
	for i, x := range rec.Refunds {
		if x.State != refundSent && x.State != refundAccepted {
			continue
		}
		j := slices.IndexFunc(at, func(a refundInfo) bool { return a.RequestID == x.ID })
		switch {
		case j < 0 && x.State == refundSent && p.now().After(x.At.AddDate(0, 0, 1)):
			rec.Refunds[i].State = refundRejected
		case j < 0:
		case at[j].Status == refundNo:
			rec.Refunds[i].State = refundRejected
			p.Log.Printf("%s: P24 rejected the refund %s of %d on %s", Name, x.ID, x.Amount, rec.Session)
		case at[j].Status == refundDone:
			if at[j].Amount != x.Amount {
				return fmt.Errorf("refund %s of %s: P24 says %d, asked for %d", x.ID, rec.Session, at[j].Amount, x.Amount)
			}
			p.refundDone(rec, i)
		default:
			rec.Refunds[i].State = refundAccepted
		}
	}
	return p.st.save(*rec)
}
