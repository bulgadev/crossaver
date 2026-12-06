package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/bulgadev/transaver/internal/store"
)

// scopeWords says what each scope lets a token do, in the panel's words.
var scopeWords = map[string]string{
	store.ScopeSavesRead:   "Read saves",
	store.ScopeSavesWrite:  "Upload saves",
	store.ScopeDevicesRead: "See devices",
}

// tokenExpiries are the choices on the create page, in days; 0 is never.
var tokenExpiries = []struct {
	Days  int
	Words string
}{{30, "In 30 days"}, {90, "In 90 days"}, {365, "In a year"}, {0, "Never"}}

func (p *panel) newTokenForm(w http.ResponseWriter, r *http.Request, a store.Account) {
	p.render(w, r, newTokenPage(tokenForm{Scopes: []string{store.ScopeSavesRead}, Days: 90}, ""))
}

func (p *panel) createToken(w http.ResponseWriter, r *http.Request, a store.Account) {
	if err := r.ParseForm(); err != nil {
		p.fail(w, r, err)
		return
	}
	f := tokenForm{Name: r.PostForm.Get("name"), Scopes: r.PostForm["scope"]}
	f.Days, _ = strconv.Atoi(r.PostForm.Get("expires"))
	var expires *time.Time
	if f.Days > 0 {
		e := time.Now().AddDate(0, 0, f.Days)
		expires = &e
	}
	_, secret, err := p.Store.CreateAccessToken(r.Context(), a.ID, f.Name, f.Scopes, expires)
	var problem string
	switch {
	case errors.Is(err, store.ErrBadName):
		problem = "Give it a name of up to 64 characters, such as what will use it."
	case errors.Is(err, store.ErrBadScopes):
		problem = "Choose at least one thing it can do."
	case err != nil:
		p.fail(w, r, err)
		return
	}
	if problem != "" {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, newTokenPage(f, problem))
		return
	}
	// The token is in this page only: no redirect puts it in a URL, and
	// the browser is told not to keep the page.
	w.Header().Set("Cache-Control", "no-store")
	p.render(w, r, tokenCreatedPage(f.Name, secret))
}

func (p *panel) deleteToken(w http.ResponseWriter, r *http.Request, a store.Account) {
	id, err := pathID(r)
	if err == nil {
		err = p.Store.DeleteAccessToken(r.Context(), a.ID, id)
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}
