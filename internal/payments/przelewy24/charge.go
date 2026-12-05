package przelewy24

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/kacperwerema/dark-factory/internal/payments"
)

// CardRenewed is the adapter with recurring: card: the kit starts each
// renewal, as P24's documents say the merchant does (R, How to handle
// payments without customer participation). P24 turns the card services on
// per account.
type CardRenewed struct{ *Provider }

var errNoCard = errors.New("P24 card/info: no card reference")

func mandateID(session string) string { return "card-" + session }

// readCard reads the card reference of a paid checkout. A wallet's reference
// can't be charged (R), and nothing in the answer says which it is: P24
// refuses the charge then, and the renewal fails.
func (p *Provider) readCard(ctx context.Context, rec *record) error {
	if rec.CardRef != "" || rec.CardEnded {
		return nil
	}
	var out struct {
		Data struct {
			RefID string `json:"refId"`
			Date  string `json:"cardDate"` // MMYYYY
		} `json:"data"`
	}
	err := p.call(ctx, http.MethodGet, "/card/info/"+strconv.FormatInt(rec.OrderID, 10), nil, &out)
	if isNotFound(err) {
		return errNoCard
	}
	if err != nil {
		return err
	}
	rec.CardRef = out.Data.RefID
	if t, err := time.Parse("012006", out.Data.Date); err == nil {
		end := t.AddDate(0, 1, 0)
		rec.CardExpiry = &end
	}
	if rec.CardRef == "" {
		return errNoCard
	}
	return nil
}

// ChargeMandate registers a transaction on the saved card and charges it. The
// answer is pending: P24's notification settles it.
func (c CardRenewed) ChargeMandate(ctx context.Context, r payments.ChargeRequest) (payments.Payment, error) {
	p := c.Provider
	if r.Amount.Currency != "PLN" || r.Amount.Amount <= 0 {
		return payments.Payment{}, fmt.Errorf("charge %s: %s is not a PLN amount", r.Key, r.Amount)
	}
	defer p.st.lock("charge " + r.Key)()
	rec, have := p.st.byCharge(r.Key)
	if have && (rec.Verified != nil || rec.Failed != nil || rec.SentAt != nil) {
		return rec.payment(), nil
	}
	co, ok := p.st.bySubscription(r.SubscriptionID)
	if !ok || co.Verified == nil || mandateID(co.Session) != r.MandateID {
		return payments.Payment{}, fmt.Errorf("charge %s: no paid checkout behind mandate %s", r.Key, r.MandateID)
	}
	if co.CardRef == "" && !co.CardEnded {
		unlock := p.st.lock(co.Session)
		co, _ = p.st.get(co.Session)
		err := p.readCard(ctx, &co)
		if err == nil {
			err = p.st.save(co)
		}
		unlock()
		// No card there is a decline below; an answer that didn't come isn't.
		if err != nil && !errors.Is(err, errNoCard) {
			return payments.Payment{}, fmt.Errorf("charge %s: not sent: %w", r.Key, err)
		}
	}
	if !have || rec.Token == "" {
		rec = record{
			Session: "p24-" + randomHex(), ChargeKey: r.Key, Amount: r.Amount, Reference: r.Reference,
			SubscriptionID: r.SubscriptionID, Email: co.Email, Country: co.Country,
			SuccessURL: co.SuccessURL, CancelURL: co.CancelURL, CreatedAt: p.now(), ExpiresAt: p.now(),
		}
		if co.CardRef == "" {
			if _, err := p.fail(rec, "no card that can be charged"); err != nil {
				return payments.Payment{}, err
			}
			rec, _ = p.st.get(rec.Session)
			return rec.payment(), nil
		}
		if err := p.st.save(rec); err != nil {
			return payments.Payment{}, err
		}
		tok, err := p.register(ctx, rec, map[string]any{
			"description": clip("Renewal "+r.Reference, 1024), "channel": channels[payments.MethodCard],
			"methodRefId": co.CardRef, "urlCardPaymentNotification": p.webhookURL,
		})
		if err != nil {
			return payments.Payment{}, err
		}
		rec.Token = tok
		if err := p.st.save(rec); err != nil {
			return payments.Payment{}, err
		}
	}
	unlock := p.st.lock(rec.Session)
	now := p.now()
	rec.SentAt = &now
	err := p.st.save(rec)
	unlock()
	if err != nil {
		return payments.Payment{}, err
	}
	var out struct {
		Data struct {
			OrderID int64 `json:"orderId"`
		} `json:"data"`
	}
	// No session lock over the call: its notification may come first.
	err = p.call(ctx, http.MethodPost, "/card/charge", map[string]any{"token": rec.Token}, &out)
	defer p.st.lock(rec.Session)()
	rec, _ = p.st.get(rec.Session)
	var ae *apiError
	switch {
	case err == nil:
	case rec.Verified != nil || rec.Notified != nil:
		// Already notified: the answer no longer matters.
	case errors.As(err, &ae) && ae.Status == http.StatusBadRequest:
		if rec.Failed == nil {
			if _, err := p.fail(rec, clip("P24 refused the charge: "+ae.Msg, 200)); err != nil {
				return payments.Payment{}, err
			}
		}
	case errors.As(err, &ae) && (ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden):
		// A wrong key or a service that is off: P24 took nothing.
		rec.SentAt = nil
		if serr := p.st.save(rec); serr != nil {
			return payments.Payment{}, serr
		}
		return payments.Payment{}, err
	default:
		return payments.Payment{}, err
	}
	rec, _ = p.st.get(rec.Session)
	return rec.payment(), nil
}

// ChargeByKey looks a charge up. One that was registered and not sent is not
// found, so the kit sends it again under its key and the same token. One
// that was sent stays pending while P24 shows no payment (status 0), however
// long: P24 may still take it, so it never counts as failed by the clock
// (the kit shows it as unresolved). Only P24 ends the wait: a card
// notification with an error, status 3 (returned), a refused card/charge.
func (c CardRenewed) ChargeByKey(ctx context.Context, key string) (payments.Payment, error) {
	p := c.Provider
	defer p.st.lock("charge " + key)()
	rec, ok := p.st.byCharge(key)
	if !ok || (rec.SentAt == nil && rec.Failed == nil && rec.Verified == nil) {
		return payments.Payment{}, fmt.Errorf("charge %s: %w", key, payments.ErrNotFound)
	}
	if rec.Failed != nil || rec.Verified != nil || rec.Notified != nil {
		return rec.payment(), nil
	}
	defer p.st.lock(rec.Session)()
	rec, _ = p.st.get(rec.Session)
	if rec.Failed != nil || rec.Verified != nil || rec.Notified != nil {
		return rec.payment(), nil
	}
	rec, err := p.resolve(ctx, rec, false)
	if err != nil {
		return payments.Payment{}, err
	}
	return rec.payment(), nil
}
