package przelewy24

import (
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// stub is P24's sandbox as its documents describe it, written apart from the
// adapter: it checks the basic auth and every sign with code of its own. It
// is the adapter's Transport, so no test opens a connection to P24.
type stub struct {
	t        testing.TB
	merchant int64
	key, crc string

	mu     sync.Mutex
	wg     sync.WaitGroup
	n      int64
	txs    map[string]*tx
	tokens map[string]string // token → session
	calls  map[string]int
	faults map[string][]string // path → what the next calls do
	// charge is what card/charge does: paid (default), declined, silent.
	charge string
	noCard bool
	// rejectRefunds: refunds wait for approval and are rejected on resolve.
	slowRefunds bool
	muteRefunds bool // no refund notification
	// on runs at a call to a route, before it is answered.
	on map[string]func()
}

type tx struct {
	session, token, currency    string
	amount, order, method       int64
	status                      int
	urlStatus, urlCard, refID   string
	email, urlReturn, descr     string
	channel, timeLimit, charges int
	refunds                     []map[string]any
}

func newStub(t testing.TB) *stub {
	return &stub{t: t, merchant: 12345, key: "report-key-for-the-test", crc: "crc-for-the-test",
		txs: map[string]*tx{}, tokens: map[string]string{}, calls: map[string]int{}, faults: map[string][]string{}}
}

// jsonSign hashes a struct's JSON, the fields in declaration order.
func jsonSign(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		panic(err)
	}
	h := sha512.Sum384(bytes.TrimSpace(b.Bytes()))
	return hex.EncodeToString(h[:])
}

func (s *stub) fault(path string, kinds ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults[path] = append(s.faults[path], kinds...)
}

func (s *stub) count(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[path]
}

func (s *stub) tx(session string) *tx {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.txs[session]
}

// RoundTrip answers one call. A fault is "down" (never reached), "lost"
// (done, the answer lost) or a status code.
func (s *stub) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != "sandbox.przelewy24.pl" {
		s.t.Errorf("a call to %s: only the sandbox is called", r.URL)
		return nil, fmt.Errorf("not the sandbox")
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/api/v1")
	if !ok {
		s.t.Errorf("a call to %s, outside the API", r.URL.Path)
	}
	route := path
	for _, p := range []string{"/transaction/by/sessionId/", "/refund/by/orderId/", "/card/info/"} {
		if strings.HasPrefix(path, p) {
			route = strings.TrimSuffix(p, "/")
		}
	}
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[route]++
	if f := s.on[route]; f != nil {
		f()
	}
	kind := ""
	if f := s.faults[route]; len(f) > 0 {
		kind, s.faults[route] = f[0], f[1:]
	}
	switch kind {
	case "", "lost":
	case "down":
		return nil, fmt.Errorf("connection refused")
	default:
		var code int
		fmt.Sscan(kind, &code)
		return answer(r, code, map[string]any{"error": "Stubbed", "code": code}), nil
	}
	if u, pw, ok := r.BasicAuth(); !ok || u != fmt.Sprint(s.merchant) || pw != s.key {
		return answer(r, 401, map[string]any{"error": "Incorrect authentication", "code": 401}), nil
	}
	code, out := s.serve(r.Method, route, path[strings.LastIndexByte(path, '/')+1:], body)
	if kind == "lost" {
		return nil, fmt.Errorf("connection reset")
	}
	return answer(r, code, out), nil
}

func answer(r *http.Request, code int, v any) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(b)), Request: r}
}

func data(v any) (int, any) { return 200, map[string]any{"data": v, "responseCode": 0} }

func no(code int, msg any) (int, any) { return code, map[string]any{"error": msg, "code": code} }

func (s *stub) serve(method, route, last string, body []byte) (int, any) {
	switch method + " " + route {
	case "POST /transaction/register":
		var q struct {
			MerchantID, PosID, Amount                            int64
			SessionID, Currency, Email, Country, Language        string
			Description, URLReturn, URLStatus, Sign, MethodRefID string
			URLCardPaymentNotification                           string
			Channel, TimeLimit                                   int
		}
		if err := json.Unmarshal(body, &q); err != nil {
			return no(400, "Invalid input data")
		}
		want := jsonSign(struct {
			SessionID  string `json:"sessionId"`
			MerchantID int64  `json:"merchantId"`
			Amount     int64  `json:"amount"`
			Currency   string `json:"currency"`
			CRC        string `json:"crc"`
		}{q.SessionID, q.MerchantID, q.Amount, q.Currency, s.crc})
		if q.Sign != want || q.MerchantID != s.merchant || q.Email == "" || q.Country == "" || q.Language == "" || q.Description == "" || q.URLReturn == "" {
			return no(400, "Invalid input data")
		}
		if s.txs[q.SessionID] != nil {
			s.t.Errorf("sessionId %s registered twice: what P24 does then is not confirmed", q.SessionID)
		}
		s.n++
		x := &tx{session: q.SessionID, token: fmt.Sprintf("TOK-%d", s.n), currency: q.Currency, amount: q.Amount, urlStatus: q.URLStatus,
			urlCard: q.URLCardPaymentNotification, refID: q.MethodRefID, email: q.Email, urlReturn: q.URLReturn, descr: q.Description, channel: q.Channel, timeLimit: q.TimeLimit}
		s.txs[x.session], s.tokens[x.token] = x, x.session
		return data(map[string]any{"token": x.token})
	case "PUT /transaction/verify":
		var q struct {
			MerchantID, PosID, Amount, OrderID int64
			SessionID, Currency, Sign          string
		}
		json.Unmarshal(body, &q)
		want := jsonSign(struct {
			SessionID string `json:"sessionId"`
			OrderID   int64  `json:"orderId"`
			Amount    int64  `json:"amount"`
			Currency  string `json:"currency"`
			CRC       string `json:"crc"`
		}{q.SessionID, q.OrderID, q.Amount, q.Currency, s.crc})
		x := s.txs[q.SessionID]
		if x == nil || q.Sign != want || x.status != 1 || x.order != q.OrderID || x.amount != q.Amount || x.currency != q.Currency {
			return no(400, "Invalid input data")
		}
		x.status = 2
		return data(map[string]any{"status": "success"})
	case "GET /transaction/by/sessionId":
		x := s.txs[last]
		if x == nil {
			return no(404, "Transaction not found")
		}
		return data(map[string]any{"orderId": x.order, "sessionId": x.session, "status": x.status, "amount": x.amount, "currency": x.currency, "paymentMethod": x.method})
	case "GET /payment/methods/en":
		return data([]map[string]any{{"id": 154, "group": "Blik"}, {"id": 218, "group": "Credit Card"}, {"id": 20, "group": "FastTransfers"}, {"id": 303, "group": "Installments"}})
	case "POST /transaction/refund":
		var q struct {
			RequestID, RefundsUUID, URLStatus string
			Refunds                           []struct {
				OrderID, Amount        int64
				SessionID, Description string
			}
		}
		json.Unmarshal(body, &q)
		if len(q.Refunds) != 1 || len(q.RequestID) > 45 || len(q.RefundsUUID) > 35 || len([]rune(q.Refunds[0].Description)) > 35 {
			return no(400, "Invalid input parameters")
		}
		it := q.Refunds[0]
		x := s.txs[it.SessionID]
		for _, y := range s.txs {
			for _, r := range y.refunds {
				if r["requestId"] == q.RequestID {
					return no(400, "Request already exists")
				}
			}
		}
		if x == nil || x.order != it.OrderID || x.status != 2 {
			return no(409, []map[string]any{{"message": "Transaction in wrong status - cannot refund"}})
		}
		sum := it.Amount
		for _, r := range x.refunds {
			if r["status"] != 4 {
				sum += r["amount"].(int64)
			}
		}
		if sum > x.amount {
			return no(409, []map[string]any{{"message": "The amount of refund exceeds available amount for the transaction"}})
		}
		st := 1
		if s.slowRefunds {
			st = 3
		}
		x.refunds = append(x.refunds, map[string]any{"requestId": q.RequestID, "amount": it.Amount, "status": st})
		if st == 1 && !s.muteRefunds {
			s.post(q.URLStatus, s.refundNote(x, q.RefundsUUID, it.Amount, 0))
		}
		return 201, map[string]any{"data": []map[string]any{{"orderId": it.OrderID, "status": true, "message": "success"}}, "responseCode": 0}
	case "GET /refund/by/orderId":
		for _, x := range s.txs {
			if fmt.Sprint(x.order) == last && x.order != 0 && len(x.refunds) > 0 {
				return data(map[string]any{"orderId": x.order, "refunds": x.refunds})
			}
		}
		return no(404, "Transaction not found")
	case "GET /card/info":
		for _, x := range s.txs {
			if fmt.Sprint(x.order) == last && x.order != 0 && !s.noCard {
				return data(map[string]any{"refId": "CARDREF-" + x.session, "cardDate": "122027", "mask": "XXXX"})
			}
		}
		return no(404, "no card")
	case "POST /card/charge":
		var q struct{ Token string }
		json.Unmarshal(body, &q)
		x := s.txs[s.tokens[q.Token]]
		if x == nil || !strings.HasPrefix(x.refID, "CARDREF-") {
			return no(400, "Invalid input data")
		}
		x.charges++
		if x.charges > 1 {
			s.t.Errorf("token %s was charged %d times", q.Token, x.charges)
		}
		switch s.charge {
		case "silent":
		case "declined":
			s.n++
			x.order = 9000000000 + s.n
			s.post(x.urlCard, s.cardNote(x, "card_declined"))
		default:
			s.take(x, 218)
			s.post(x.urlStatus, s.note(x, x.amount, x.amount))
		}
		return data(map[string]any{"orderId": x.order})
	}
	s.t.Errorf("a call the adapter's documents don't have: %s %s", method, route)
	return no(404, "no such route")
}

// take is the buyer's money arriving: an advance payment until verified.
// Order ids are over a 32-bit int, as P24 warns.
func (s *stub) take(x *tx, method int64) {
	s.n++
	x.order, x.method, x.status = 9000000000+s.n, method, 1
}

// pay is the buyer paying on the panel; the notification isn't sent.
func (s *stub) pay(session string, method int64) *tx {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.txs[session]
	s.take(x, method)
	return x
}

// note is a transaction result, signed.
func (s *stub) note(x *tx, amount, origin int64) []byte {
	return s.noteFor(s.merchant, x.session, amount, origin, x.order, x.method)
}

func (s *stub) noteFor(merchant int64, session string, amount, origin, order, method int64) []byte {
	const statement = "Zażółć / p24"
	sg := jsonSign(struct {
		MerchantID   int64  `json:"merchantId"`
		PosID        int64  `json:"posId"`
		SessionID    string `json:"sessionId"`
		Amount       int64  `json:"amount"`
		OriginAmount int64  `json:"originAmount"`
		Currency     string `json:"currency"`
		OrderID      int64  `json:"orderId"`
		MethodID     int64  `json:"methodId"`
		Statement    string `json:"statement"`
		CRC          string `json:"crc"`
	}{merchant, merchant, session, amount, origin, "PLN", order, method, statement, s.crc})
	b, _ := json.Marshal(map[string]any{"merchantId": merchant, "posId": merchant, "sessionId": session, "amount": amount,
		"originAmount": origin, "currency": "PLN", "orderId": order, "methodId": method, "statement": statement, "sign": sg})
	return b
}

func (s *stub) refundNote(x *tx, uuid string, amount int64, status int) []byte {
	sg := jsonSign(struct {
		OrderID     int64  `json:"orderId"`
		SessionID   string `json:"sessionId"`
		RefundsUUID string `json:"refundsUuid"`
		MerchantID  int64  `json:"merchantId"`
		Amount      int64  `json:"amount"`
		Currency    string `json:"currency"`
		Status      int    `json:"status"`
		CRC         string `json:"crc"`
	}{x.order, x.session, uuid, s.merchant, amount, "PLN", status, s.crc})
	b, _ := json.Marshal(map[string]any{"orderId": x.order, "sessionId": x.session, "refundsUuid": uuid, "requestId": uuid,
		"merchantId": s.merchant, "amount": amount, "currency": "PLN", "timestamp": 1790000000, "status": status, "sign": sg})
	return b
}

func (s *stub) cardNote(x *tx, code string) []byte {
	sg := jsonSign(struct {
		Amount       int64  `json:"amount"`
		ThreeDS      bool   `json:"3ds"`
		Method       int64  `json:"method"`
		OrderID      int64  `json:"orderId"`
		SessionID    string `json:"sessionId"`
		ErrorCode    string `json:"errorCode"`
		ErrorMessage string `json:"errorMessage"`
		CRC          string `json:"crc"`
	}{x.amount, false, 218, x.order, x.session, code, "Declined", s.crc})
	b, _ := json.Marshal(map[string]any{"amount": x.amount, "3ds": false, "method": 218, "orderId": x.order, "sessionId": x.session,
		"errorCode": code, "errorMessage": "Declined", "sign": sg})
	return b
}

// post sends a notification on its own, as P24's are asynchronous.
func (s *stub) post(url string, body []byte) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		resp, err := http.Post(url, "application/json", bytes.NewReader(body))
		if err == nil {
			resp.Body.Close()
		}
	}()
}
