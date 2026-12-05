package przelewy24

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// field is one entry of a signed object; the order is P24's.
type field struct {
	k string
	v any // int64, string or bool
}

// sign is P24's checksum: SHA-384 of the fields as a JSON object in the given
// order, with neither slashes nor Unicode escaped (R, Calculating the
// checksum). crc goes in as the last field.
func sign(fs ...field) string {
	var b strings.Builder
	b.WriteByte('{')
	for i, f := range fs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"` + f.k + `":`)
		switch v := f.v.(type) {
		case int64:
			b.WriteString(strconv.FormatInt(v, 10))
		case bool:
			b.WriteString(strconv.FormatBool(v))
		case string:
			b.WriteString(jsonString(v))
		default:
			panic(fmt.Sprintf("przelewy24: sign: %s is a %T", f.k, f.v))
		}
	}
	b.WriteByte('}')
	sum := sha512.Sum384([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// jsonString is s as PHP's json_encode writes it with
// JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES, the form P24 names.
func jsonString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}

// apiError is an answer from P24 that isn't a success.
type apiError struct {
	Path   string
	Status int
	Msg    string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("P24 %s: %d %s", e.Path, e.Status, e.Msg)
}

// refused: P24 understood the call and said no, so nothing was done. A 5xx or
// a network error leaves the outcome unknown.
func (e *apiError) refused() bool { return e.Status/100 == 4 }

// call sends one request to P24's sandbox and decodes a 2xx answer into out.
func (p *Provider) call(ctx context.Context, method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, host+"/api/v1"+path, rd)
	if err != nil {
		return err
	}
	// R, securitySchemes: the user is posId, the password the report key.
	req.SetBasicAuth(strconv.FormatInt(p.opt.posID, 10), p.apiKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c := &http.Client{
		Transport: p.Transport,
		// The key goes to the one host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("P24 %s: %w", path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("P24 %s: %w", path, err)
	}
	if resp.StatusCode/100 != 2 {
		return &apiError{Path: path, Status: resp.StatusCode, Msg: errorText(data)}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("P24 %s: answer: %w", path, err)
	}
	return nil
}

// errorText is the error field of P24's answer: a string, or a list of items
// with a message each.
func errorText(data []byte) string {
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(data, &e) != nil || len(e.Error) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(e.Error, &s) == nil {
		return clip(s, 200)
	}
	var items []struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(e.Error, &items) == nil {
		var ms []string
		for _, it := range items {
			ms = append(ms, it.Message)
		}
		return clip(strings.Join(ms, "; "), 200)
	}
	return ""
}
