package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bulgadev/crossaver/internal/store"
)

// Signing in to the panel.
//
// Someone types their email; the server sends a link and a six-digit code.
// The link works in any browser, the code only in the browser that asked
// (it holds the matching secret in a cookie), which makes the code safe to
// keep short. Either one, used once, starts a 30-day session.
//
// A fresh server has no accounts. Its log prints a setup link with a
// one-time code; whoever opens it creates the owner account.

const (
	sessionCookie = "crossaver_session"
	loginCookie   = "crossaver_login"
)

// loginOptions says which ways in the sign-in page offers.
type loginOptions struct {
	Passkeys  bool
	Email     bool
	Providers []*OAuthProvider
}

func (p *panel) loginOptions() loginOptions {
	return loginOptions{Passkeys: p.keys != nil, Email: p.Mail != nil, Providers: p.Providers}
}

func (p *panel) secure(r *http.Request) bool {
	return r.TLS != nil || strings.HasPrefix(p.BaseURL, "https://")
}

// signedIn requires a session, and for writes, a same-origin request. A
// server without an owner sends everyone to setup first.
func (p *panel) signedIn(next func(http.ResponseWriter, *http.Request, store.Account)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		need, err := p.Store.NeedsSetup(ctx)
		if err != nil {
			p.fail(w, r, err)
			return
		}
		if need {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		a, ok, err := p.session(r)
		if err != nil {
			p.fail(w, r, err)
			return
		}
		if !ok {
			next := "/"
			if r.Method == http.MethodGet {
				next = r.URL.RequestURI()
			}
			http.Redirect(w, r, "/login?next="+url.QueryEscape(next), http.StatusSeeOther)
			return
		}
		if r.Method != http.MethodGet && !sameOrigin(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		r = withLocation(r.WithContext(context.WithValue(ctx, accountKey{}, a)))
		next(w, r, a)
	})
}

// session is the account signed in on r, if any.
func (p *panel) session(r *http.Request) (store.Account, bool, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return store.Account{}, false, nil
	}
	a, err := p.Store.SessionAccount(r.Context(), c.Value)
	if errors.Is(err, store.ErrNotFound) {
		return store.Account{}, false, nil
	}
	return a, err == nil, err
}

type accountKey struct{}

// accountFrom is the signed-in account, for templates that show it.
func accountFrom(ctx context.Context) (store.Account, bool) {
	a, ok := ctx.Value(accountKey{}).(store.Account)
	return a, ok
}

// sameOrigin rejects form posts from other sites. Session cookies are
// SameSite=Lax, which already keeps them off cross-site posts; this is a
// second lock on the same door, and the only one for the sign-in forms.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		origin = r.Header.Get("Referer")
	}
	if origin == "" {
		return true // not a browser, or a browser that sends neither
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

// safeNext keeps redirects after sign-in on this site.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return "/"
	}
	return next
}

// setSession signs this browser in to a.
func (p *panel) setSession(w http.ResponseWriter, r *http.Request, a store.Account) error {
	token, expires, err := p.Store.CreateSession(r.Context(), a.ID)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: p.secure(r),
	})
	http.SetCookie(w, &http.Cookie{Name: loginCookie, Value: "", Path: "/login", MaxAge: -1})
	p.Log.Info("signed in", "account", a.ID)
	return nil
}

// startSession signs in after setup or an email, then goes to next. If
// the account could use a passkey and has none, it offers one first.
func (p *panel) startSession(w http.ResponseWriter, r *http.Request, a store.Account, next string) {
	if err := p.setSession(w, r, a); err != nil {
		p.fail(w, r, err)
		return
	}
	next = safeNext(next)
	if p.keys != nil {
		keys, err := p.Store.Passkeys(r.Context(), a.ID)
		if err != nil {
			p.fail(w, r, err)
			return
		}
		if len(keys) == 0 {
			next = "/passkeys/offer?next=" + url.QueryEscape(next)
		}
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (p *panel) setupForm(w http.ResponseWriter, r *http.Request) {
	if need, err := p.Store.NeedsSetup(r.Context()); err != nil || !need {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	p.render(w, r, setupPage(r.URL.Query().Get("code"), "", ""))
}

func (p *panel) setup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if need, err := p.Store.NeedsSetup(ctx); err != nil || !need {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	code, email := r.FormValue("code"), r.FormValue("email")
	if !p.Store.CheckSetupCode(ctx, code) {
		time.Sleep(500 * time.Millisecond)
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, setupPage(code, email,
			"That setup code isn't right. The server prints the current one in its log each time it starts."))
		return
	}
	a, err := p.Store.ClaimOwner(ctx, email)
	switch {
	case errors.Is(err, store.ErrSetupDone):
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	case errors.Is(err, store.ErrEmailTaken):
		p.render(w, r, setupPage(code, email, "Another account already uses that address."))
		return
	case err != nil:
		p.render(w, r, setupPage(code, email, "That doesn't look like an email address."))
		return
	}
	p.Log.Info("setup finished", "account", a.ID)
	p.startSession(w, r, a, "/")
}

func (p *panel) loginForm(w http.ResponseWriter, r *http.Request) {
	if need, err := p.Store.NeedsSetup(r.Context()); err == nil && need {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	p.render(w, r, loginPage(p.loginOptions(), "", safeNext(r.URL.Query().Get("next")), ""))
}

func (p *panel) login(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	next := safeNext(r.FormValue("next"))
	email, err := store.NormalizeEmail(r.FormValue("email"))
	if err != nil {
		p.render(w, r, loginPage(p.loginOptions(), r.FormValue("email"), next, "That doesn't look like an email address."))
		return
	}
	if p.Mail == nil {
		p.render(w, r, loginPage(p.loginOptions(), email, next, ""))
		return
	}

	l, err := p.Store.StartLogin(ctx, email)
	if errors.Is(err, store.ErrRateLimited) {
		w.WriteHeader(http.StatusTooManyRequests)
		p.render(w, r, loginPage(p.loginOptions(), email, next,
			"That address has been sent five sign-in emails in the last hour. Use the newest one, or try again later."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	// With registration closed, an unknown address gets no email, but the
	// page looks the same, so the form doesn't tell anyone who has an
	// account here.
	_, err = p.Store.AccountByEmail(ctx, email)
	known := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		p.fail(w, r, err)
		return
	}
	if known || p.Registration {
		link := p.BaseURL + "/login/verify?t=" + url.QueryEscape(l.Link)
		if next != "/" {
			link += "&next=" + url.QueryEscape(next)
		}
		if err := p.Mail.Send(ctx, email, "Your crossaver sign-in link", loginEmail(link, l.Code)); err != nil {
			p.Log.Error("sending sign-in email", "error", err)
			w.WriteHeader(http.StatusBadGateway)
			p.render(w, r, loginPage(p.loginOptions(), email, next,
				"The server couldn't send the email. Its log has the details; try again in a minute."))
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: loginCookie, Value: l.Browser, Path: "/login", MaxAge: int(store.LoginTTL / time.Second),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: p.secure(r),
	})
	p.render(w, r, codePage(email, next, ""))
}

func loginEmail(link, code string) string {
	return fmt.Sprintf(`To sign in to crossaver, open this link:

%s

Or type this code on the sign-in page: %s %s

The link and the code work once, for 15 minutes. If you didn't ask to
sign in, you can ignore this email: nothing happens without it.
`, link, code[:3], code[3:])
}

func (p *panel) codeForm(w http.ResponseWriter, r *http.Request) {
	p.render(w, r, codePage("", safeNext(r.URL.Query().Get("next")), ""))
}

func (p *panel) code(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	next := safeNext(r.FormValue("next"))
	c, err := r.Cookie(loginCookie)
	if err != nil {
		p.render(w, r, loginPage(p.loginOptions(), "", next,
			"This browser didn't ask for that code. Enter your email here to get a new one, or use the link in the email."))
		return
	}
	email, err := p.Store.FinishLoginCode(r.Context(), c.Value, r.FormValue("code"))
	switch {
	case errors.Is(err, store.ErrWrongCode):
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, codePage("", next, "That code isn't right. It's the six digits in the email."))
	case errors.Is(err, store.ErrNotFound):
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, loginPage(p.loginOptions(), "", next,
			"That sign-in has expired, was already used, or had too many wrong codes. Ask for a new email."))
	case err != nil:
		p.fail(w, r, err)
	default:
		p.finishLogin(w, r, email, next)
	}
}

// verifyForm shows a button instead of signing in straight away: some
// email providers open every link in a message to scan it, which would
// use up a one-time link before its owner clicks it.
func (p *panel) verifyForm(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p.render(w, r, verifyPage(q.Get("t"), safeNext(q.Get("next"))))
}

func (p *panel) verify(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	next := safeNext(r.FormValue("next"))
	email, err := p.Store.FinishLoginLink(r.Context(), r.FormValue("t"))
	if errors.Is(err, store.ErrNotFound) {
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, loginPage(p.loginOptions(), "", next,
			"That link has expired or was already used. Links work once, for 15 minutes. Ask for a new one here."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.finishLogin(w, r, email, next)
}

// finishLogin runs once someone has proved they read email at an address.
func (p *panel) finishLogin(w http.ResponseWriter, r *http.Request, email, next string) {
	ctx := r.Context()
	a, err := p.Store.AccountByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) && p.Registration {
		a, err = p.Store.CreateAccount(ctx, email)
		if err == nil {
			p.Log.Info("account created", "account", a.ID)
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		w.WriteHeader(http.StatusForbidden)
		p.render(w, r, loginPage(p.loginOptions(), email, next,
			"There's no account for that address on this server, and it isn't taking new ones. Ask the person who runs it."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.startSession(w, r, a, next)
}

func (p *panel) logout(w http.ResponseWriter, r *http.Request, _ store.Account) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := p.Store.DeleteSession(r.Context(), c.Value); err != nil {
			p.fail(w, r, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// linkForm is where a device's code is approved. Devices show a link to
// it with the code filled in, so most people only press the button.
func (p *panel) linkForm(w http.ResponseWriter, r *http.Request, _ store.Account) {
	code := r.URL.Query().Get("code")
	if code == "" {
		p.render(w, r, linkPage(nil, "", ""))
		return
	}
	pending, err := p.Store.PairingByCode(r.Context(), code)
	if errors.Is(err, store.ErrNotFound) {
		w.WriteHeader(http.StatusNotFound)
		p.render(w, r, linkPage(nil, code, linkExpired))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.render(w, r, linkPage(&pending, pending.Code, ""))
}

const linkExpired = "That code has expired or was already used. Codes last ten minutes. Start linking again on the device to get a new one."

func (p *panel) link(w http.ResponseWriter, r *http.Request, a store.Account) {
	ctx := r.Context()
	code := r.FormValue("code")
	pending, err := p.Store.PairingByCode(ctx, code)
	if err == nil {
		err = p.Store.ApprovePairing(ctx, a.ID, code)
	}
	if errors.Is(err, store.ErrNotFound) {
		w.WriteHeader(http.StatusNotFound)
		p.render(w, r, linkPage(nil, code, linkExpired))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.Log.Info("device linked", "account", a.ID, "name", pending.Name)
	p.render(w, r, linkedPage(pending))
}
