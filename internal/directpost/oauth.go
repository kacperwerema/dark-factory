package directpost

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Pinterest's OAuth sign-in: the owner's consent in a browser, Pinterest
// sends the browser back to a callback on this machine with a code, and
// the code is traded for an access and a refresh token. It is the owner's
// (connector exec --as-owner -- token login): a fresh refresh token, and
// what Pinterest wants to see before it grants Standard access.

// PinterestAuthorize is Pinterest's consent page.
const PinterestAuthorize = "https://www.pinterest.com/oauth/"

// PinterestScopes are the scopes token login asks for.
var PinterestScopes = []string{"user_accounts:read", "boards:read", "boards:write", "pins:read", "pins:write"}

// LoginPort is the callback's default port: the redirect URI the owner
// registers in the Pinterest app is http://localhost:8085/callback.
const LoginPort = 8085

// Login is one sign-in's settings.
type Login struct {
	// Listener is where the callback is served (127.0.0.1 only); nil
	// listens on 127.0.0.1:LoginPort.
	Listener net.Listener
	// Port names the redirect URI's port when Listener is set by a caller
	// that registered another one; zero takes the listener's.
	Port int
	// Show gets the consent URL to open (printed, and opened in a browser
	// by the caller).
	Show func(consent string)
	// Wait is the most the callback is waited for; zero is 10 minutes.
	Wait time.Duration
}

// LoginResult is what a sign-in stored: the new values by secret name,
// and the scopes Pinterest didn't grant.
type LoginResult struct {
	Fresh   map[string]string
	Missing []string
	Expires time.Time
}

// PinterestLogin runs the sign-in and returns the new tokens. Nothing is
// printed here: the caller stores them and names only where.
func (c *Client) PinterestLogin(ctx context.Context, l Login) (LoginResult, error) {
	if Network(c.Platform) != Pinterest {
		return LoginResult{}, fmt.Errorf("token login is Pinterest's OAuth sign-in; %s's keys come from token refresh", c.Platform)
	}
	for _, k := range []string{PinterestAppID, PinterestAppSecret} {
		if c.secret(k) == "" {
			return LoginResult{}, fmt.Errorf("pinterest: token login needs %s (the app's, under secrets:)", k)
		}
	}
	ln := l.Listener
	if ln == nil {
		var err error
		ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", LoginPort))
		if err != nil {
			return LoginResult{}, fmt.Errorf("pinterest: the callback can't listen on 127.0.0.1:%d: %v (--port names another, registered in the app as well)", LoginPort, err)
		}
	}
	defer ln.Close()
	port := l.Port
	if port == 0 {
		if a, ok := ln.Addr().(*net.TCPAddr); ok {
			port = a.Port
		}
	}
	redirect := fmt.Sprintf("http://localhost:%d/callback", port)
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return LoginResult{}, err
	}
	state := hex.EncodeToString(b)
	q := url.Values{"client_id": {c.secret(PinterestAppID)}, "redirect_uri": {redirect}, "response_type": {"code"}, "scope": {strings.Join(PinterestScopes, ",")}, "state": {state}}
	if l.Show != nil {
		l.Show(PinterestAuthorize + "?" + q.Encode())
	}

	type got struct {
		code string
		err  error
	}
	done := make(chan got, 1)
	page := func(w http.ResponseWriter, status int, msg string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Pinterest sign-in</title><body style="font-family:sans-serif;max-width:40em;margin:4em auto"><p>%s</p></body>`, html.EscapeString(msg))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		v := r.URL.Query()
		switch {
		case v.Get("state") != state:
			page(w, http.StatusBadRequest, "The sign-in's state doesn't match: start it again from the terminal.")
			select {
			case done <- got{err: errors.New("pinterest: the callback's state doesn't match this sign-in")}:
			default:
			}
		case v.Get("code") == "":
			page(w, http.StatusBadRequest, "No consent was given.")
			select {
			case done <- got{err: fmt.Errorf("pinterest: no code in the callback (%s)", c.Redact(v.Get("error")))}:
			default:
			}
		default:
			page(w, http.StatusOK, "Connected to Pinterest. You can close this tab: the token is kept on this computer only.")
			select {
			case done <- got{code: v.Get("code")}:
			default:
			}
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	wait := l.Wait
	if wait == 0 {
		wait = 10 * time.Minute
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	var g got
	select {
	case g = <-done:
	case <-timer.C:
		return LoginResult{}, fmt.Errorf("pinterest: no callback within %s", wait)
	case <-ctx.Done():
		return LoginResult{}, ctx.Err()
	}
	if g.err != nil {
		return LoginResult{}, g.err
	}
	return c.pinterestExchange(ctx, g.code, redirect)
}

func (c *Client) pinterestExchange(ctx context.Context, code, redirect string) (LoginResult, error) {
	const step = "code exchange"
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}}
	req, err := newRequest(ctx, http.MethodPost, c.Hosts.Pinterest+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return LoginResult{}, c.fail(step, 0, "", err.Error(), "", "")
	}
	basic := base64.StdEncoding.EncodeToString([]byte(c.secret(PinterestAppID) + ":" + c.secret(PinterestAppSecret)))
	req.Header.Set("Authorization", "Basic "+basic)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	status, body, err := c.send(req, step)
	if err != nil {
		return LoginResult{}, err
	}
	if err := c.pinterestCheck(step, status, body); err != nil {
		return LoginResult{}, err
	}
	var r struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if err := json.Unmarshal(body, &r); err != nil || r.AccessToken == "" {
		return LoginResult{}, c.fail(step, status, "", "the answer has no access_token", "", KindToken)
	}
	// The new values are secrets from here on: redact them too.
	if c.Secrets == nil {
		c.Secrets = map[string]string{}
	}
	c.Secrets[PinterestToken] = r.AccessToken
	out := LoginResult{Fresh: map[string]string{PinterestToken: r.AccessToken}, Expires: c.now().Add(time.Duration(r.ExpiresIn) * time.Second)}
	if r.RefreshToken != "" {
		c.Secrets[PinterestRefreshTok] = r.RefreshToken
		out.Fresh[PinterestRefreshTok] = r.RefreshToken
	}
	granted := strings.FieldsFunc(r.Scope, func(r rune) bool { return r == ',' || r == ' ' })
	if len(granted) > 0 {
		for _, s := range PinterestScopes {
			if !contains(granted, s) {
				out.Missing = append(out.Missing, s)
			}
		}
	}
	return out, nil
}
