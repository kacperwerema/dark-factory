package przelewy24

import (
	"html/template"
	"net/http"
)

// returnPath + session is where P24 sends the buyer back, paid or not: it has
// one urlReturn (R, Transaction flow).
const returnPath = "/przelewy24/return/"

var unknownPage = template.Must(template.New("return").Parse(`<!doctype html>
<html lang="pl"><head><meta charset="utf-8"><title>Przelewy24</title>
<meta name="viewport" content="width=device-width, initial-scale=1"></head>
<body style="font-family:sans-serif;max-width:32rem;margin:2rem auto">
<p>Sprawdzamy płatność. / Your payment is being checked.</p>
<p><a href="{{.}}">Wróć do sklepu / Back to the shop</a></p>
</body></html>`))

// Mount serves the return page: it sends the buyer to the checkout's own
// success or cancel URL. It grants nothing; payment.paid does.
func (p *Provider) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET "+returnPath+"{session}", func(w http.ResponseWriter, r *http.Request) {
		rec, ok := p.st.get(r.PathValue("session"))
		if !ok || rec.SuccessURL == "" {
			http.NotFound(w, r)
			return
		}
		paid := rec.Notified != nil || rec.Verified != nil
		if !paid && rec.Failed == nil {
			tx, err := p.lookup(r.Context(), rec.Session)
			if err != nil && !isNotFound(err) {
				// Not known: the cancel page could make the buyer pay twice.
				p.Log.Printf("%s: return of %s: %v", Name, rec.Session, err)
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				unknownPage.Execute(w, rec.SuccessURL)
				return
			}
			paid = tx.Status == txAdvance || tx.Status == txPaid
		}
		to := rec.CancelURL
		if paid {
			to = rec.SuccessURL
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	})
}
