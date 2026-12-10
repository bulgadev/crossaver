package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/bulgadev/crossaver/internal/store"
)

// Signing in to the panel.
//
// Accounts sign in with an email and password by default. When configured,
// Google, GitHub, passkeys and emailed one-time links/codes work alongside
// passwords as alternatives.
//
// An emailed link works in any browser; a six-digit code works only in the
// browser that asked (it holds the matching secret in a cookie), which makes
// the code safe to keep short.
//
// A fresh server has no accounts. Its log prints a setup link with a
// one-time code; whoever opens it creates the owner account.

const (
	sessionCookie = "crossaver_session"
	loginCookie   = "crossaver_login"
	signupCookie  = "crossaver_signup"
	resetCookie   = "crossaver_reset"

	maxPasswordFailures = 10
	passwordLockWindow  = 15 * time.Minute
	maxTrackedEmails    = 10_000
)

// loginOptions says which ways in the sign-in and sign-up pages offer.
type loginOptions struct {
	Passkeys     bool
	Email        bool
	Registration bool
	Providers    []*OAuthProvider
}

func (p *panel) loginOptions() loginOptions {
	return loginOptions{
		Passkeys:     p.keys != nil,
		Email:        p.Mail != nil,
		Registration: p.Registration,
		Providers:    p.Providers,
	}
}

// passwordLimiter slows down repeated wrong passwords per email address.
// Kept in memory so failed guesses never write to SQLite.
type passwordLimiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
}

func newPasswordLimiter() *passwordLimiter {
	return &passwordLimiter{failures: map[string][]time.Time{}}
}

func (l *passwordLimiter) blocked(email string) bool {
	if l == nil || email == "" {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := time.Now().Add(-passwordLockWindow)
	times := pruneTimes(l.failures[email], cutoff)
	if len(times) == 0 {
		delete(l.failures, email)
		return false
	}
	l.failures[email] = times
	return len(times) >= maxPasswordFailures
}

func (l *passwordLimiter) fail(email string) {
	if l == nil || email == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-passwordLockWindow)
	if len(l.failures) >= maxTrackedEmails {
		for k, v := range l.failures {
			if kept := pruneTimes(v, cutoff); len(kept) == 0 {
				delete(l.failures, k)
			} else {
				l.failures[k] = kept
			}
		}
		if len(l.failures) >= maxTrackedEmails {
			return
		}
	}
	l.failures[email] = append(pruneTimes(l.failures[email], cutoff), now)
}

func (l *passwordLimiter) reset(email string) {
	if l == nil || email == "" {
		return
	}
	l.mu.Lock()
	delete(l.failures, email)
	l.mu.Unlock()
}

func pruneTimes(in []time.Time, cutoff time.Time) []time.Time {
	out := in[:0]
	for _, t := range in {
		if t.After(cutoff) {
			out = append(out, t)
		}
	}
	return out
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
	http.SetCookie(w, &http.Cookie{Name: signupCookie, Value: "", Path: "/signup", MaxAge: -1})
	http.SetCookie(w, &http.Cookie{Name: resetCookie, Value: "", Path: "/login/reset", MaxAge: -1})
	p.Log.Info("signed in", "account", a.ID)
	return nil
}

// startSession signs in and goes straight to next.
func (p *panel) startSession(w http.ResponseWriter, r *http.Request, a store.Account, next string) {
	if err := p.setSession(w, r, a); err != nil {
		p.fail(w, r, err)
		return
	}
	http.Redirect(w, r, safeNext(next), http.StatusSeeOther)
}

func passwordProblem(err error) string {
	switch {
	case errors.Is(err, store.ErrPasswordTooShort):
		return fmt.Sprintf("Use at least %d characters.", store.MinPasswordLen)
	case errors.Is(err, store.ErrPasswordTooLong):
		return "That password is too long."
	default:
		return ""
	}
}

// ----- First-run setup -----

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
	code, email, password := r.FormValue("code"), r.FormValue("email"), r.FormValue("password")
	if !p.Store.CheckSetupCode(ctx, code) {
		time.Sleep(500 * time.Millisecond)
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, setupPage(code, email,
			"That setup code isn't right. The server prints the current one in its log each time it starts."))
		return
	}
	if _, err := store.NormalizeEmail(email); err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, setupPage(code, email, "Enter a valid email address."))
		return
	}
	if err := store.ValidatePassword(password); err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, setupPage(code, email, passwordProblem(err)))
		return
	}
	a, err := p.Store.ClaimOwnerWithPassword(ctx, email, password)
	switch {
	case errors.Is(err, store.ErrSetupDone):
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	case errors.Is(err, store.ErrEmailTaken):
		w.WriteHeader(http.StatusConflict)
		p.render(w, r, setupPage(code, email, "Another account already uses that address."))
		return
	case err != nil:
		p.fail(w, r, err)
		return
	}
	p.Log.Info("setup finished", "account", a.ID)
	p.startSession(w, r, a, "/")
}

// ----- Password sign-in -----

func (p *panel) loginForm(w http.ResponseWriter, r *http.Request) {
	if need, err := p.Store.NeedsSetup(r.Context()); err == nil && need {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	p.render(w, r, loginPage(p.loginOptions(), "", safeNext(r.URL.Query().Get("next")), ""))
}

func (p *panel) loginPassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	next := safeNext(r.FormValue("next"))
	rawEmail := r.FormValue("email")
	password := r.FormValue("password")

	normEmail, _ := store.NormalizeEmail(rawEmail)
	if p.pwLimit.blocked(normEmail) {
		w.WriteHeader(http.StatusTooManyRequests)
		p.render(w, r, loginPage(p.loginOptions(), rawEmail, next,
			"Too many failed attempts. Wait a few minutes, or reset your password."))
		return
	}
	a, err := p.Store.AuthenticatePassword(ctx, rawEmail, password)
	if errors.Is(err, store.ErrInvalidCredentials) {
		p.pwLimit.fail(normEmail)
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, loginPage(p.loginOptions(), rawEmail, next, "Incorrect email or password."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.pwLimit.reset(a.Email)
	p.startSession(w, r, a, next)
}

// ----- Email link / code sign-in (secondary) -----

func (p *panel) emailLoginForm(w http.ResponseWriter, r *http.Request) {
	if need, err := p.Store.NeedsSetup(r.Context()); err == nil && need {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	p.render(w, r, emailLoginPage(p.Mail != nil, "", safeNext(r.URL.Query().Get("next")), ""))
}

func (p *panel) emailLogin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	next := safeNext(r.FormValue("next"))
	if p.Mail == nil {
		p.render(w, r, emailLoginPage(false, "", next, ""))
		return
	}
	email, err := store.NormalizeEmail(r.FormValue("email"))
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, emailLoginPage(true, r.FormValue("email"), next, "Enter a valid email address."))
		return
	}

	l, err := p.Store.StartLogin(ctx, email)
	if errors.Is(err, store.ErrRateLimited) {
		w.WriteHeader(http.StatusTooManyRequests)
		p.render(w, r, emailLoginPage(true, email, next,
			"Too many emails sent to that address. Use the newest one, or try again later."))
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
			p.render(w, r, emailLoginPage(true, email, next,
				"The server couldn't send the email. Try again in a minute."))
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
		p.render(w, r, emailLoginPage(p.Mail != nil, "", next,
			"This browser didn't ask for that code. Enter your email to get a new one, or use the link in the email."))
		return
	}
	email, err := p.Store.FinishLoginCode(r.Context(), c.Value, r.FormValue("code"))
	switch {
	case errors.Is(err, store.ErrWrongCode):
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, codePage("", next, "That code isn't right. Check the six digits in the email."))
	case errors.Is(err, store.ErrNotFound):
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, emailLoginPage(p.Mail != nil, "", next,
			"That sign-in expired, was already used, or had too many wrong codes. Ask for a new email."))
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
			"That link has expired or was already used. Links work once, for 15 minutes."))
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
			"There's no account for that address on this server, and it isn't taking new ones."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.startSession(w, r, a, next)
}

// ----- Sign-up (email + password, verified by email) -----

func (p *panel) signupForm(w http.ResponseWriter, r *http.Request) {
	if need, err := p.Store.NeedsSetup(r.Context()); err == nil && need {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if !p.Registration {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	p.render(w, r, signupPage(p.loginOptions(), "", safeNext(r.URL.Query().Get("next")), ""))
}

func (p *panel) signup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if !p.Registration || p.Mail == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	next := safeNext(r.FormValue("next"))
	email, err := store.NormalizeEmail(r.FormValue("email"))
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, signupPage(p.loginOptions(), r.FormValue("email"), next, "Enter a valid email address."))
		return
	}
	password := r.FormValue("password")
	if err := store.ValidatePassword(password); err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, signupPage(p.loginOptions(), email, next, passwordProblem(err)))
		return
	}

	// If an account already exists, discard the submitted password so an
	// attacker can never overwrite someone else's password. The email lets
	// the real owner sign in instead, and the page looks identical either way.
	_, err = p.Store.AccountByEmail(ctx, email)
	exists := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		p.fail(w, r, err)
		return
	}
	var pwHash string
	if !exists {
		pwHash, err = store.HashPassword(password)
		if err != nil {
			p.fail(w, r, err)
			return
		}
	}

	l, err := p.Store.StartSignup(ctx, email, pwHash)
	if errors.Is(err, store.ErrRateLimited) {
		w.WriteHeader(http.StatusTooManyRequests)
		p.render(w, r, signupPage(p.loginOptions(), email, next,
			"Too many emails sent to that address. Use the newest one, or try again later."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}

	link := p.BaseURL + "/signup/verify?t=" + url.QueryEscape(l.Link)
	if next != "/" {
		link += "&next=" + url.QueryEscape(next)
	}
	subject := "Confirm your crossaver account"
	body := signupEmail(link, l.Code)
	if exists {
		subject = "Your crossaver account"
		body = existingAccountEmail(link, l.Code)
	}
	if err := p.Mail.Send(ctx, email, subject, body); err != nil {
		p.Log.Error("sending sign-up email", "error", err)
		w.WriteHeader(http.StatusBadGateway)
		p.render(w, r, signupPage(p.loginOptions(), email, next,
			"The server couldn't send the email. Try again in a minute."))
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: signupCookie, Value: l.Browser, Path: "/signup", MaxAge: int(store.LoginTTL / time.Second),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: p.secure(r),
	})
	p.render(w, r, signupCodePage(email, next, ""))
}

func signupEmail(link, code string) string {
	return fmt.Sprintf(`To finish creating your crossaver account, open this link:

%s

Or type this code on the confirmation page: %s %s

The link and the code work once, for 15 minutes. If you didn't ask to
create an account, you can ignore this email.
`, link, code[:3], code[3:])
}

func existingAccountEmail(link, code string) string {
	return fmt.Sprintf(`Someone asked to create a crossaver account with this address, which
already has one.

If that was you, sign in with this link:

%s

Or type this code on the confirmation page: %s %s

Your password hasn't changed. If you didn't ask for this, you can ignore
this email.
`, link, code[:3], code[3:])
}

func (p *panel) signupCodeForm(w http.ResponseWriter, r *http.Request) {
	p.render(w, r, signupCodePage("", safeNext(r.URL.Query().Get("next")), ""))
}

func (p *panel) signupCode(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	next := safeNext(r.FormValue("next"))
	c, err := r.Cookie(signupCookie)
	if err != nil {
		p.render(w, r, signupPage(p.loginOptions(), "", next,
			"This browser didn't ask for that code. Fill in the form again, or use the link in the email."))
		return
	}
	a, created, err := p.Store.FinishSignupCode(r.Context(), c.Value, r.FormValue("code"), p.Registration)
	switch {
	case errors.Is(err, store.ErrWrongCode):
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, signupCodePage("", next, "That code isn't right. Check the six digits in the email."))
	case errors.Is(err, store.ErrNotFound):
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, signupPage(p.loginOptions(), "", next,
			"That confirmation expired, was already used, or had too many wrong codes. Start again."))
	case err != nil:
		p.fail(w, r, err)
	default:
		if created {
			p.Log.Info("account created", "account", a.ID)
		}
		p.startSession(w, r, a, next)
	}
}

func (p *panel) signupVerifyForm(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p.render(w, r, signupVerifyPage(q.Get("t"), safeNext(q.Get("next"))))
}

func (p *panel) signupVerify(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	next := safeNext(r.FormValue("next"))
	a, created, err := p.Store.FinishSignupLink(r.Context(), r.FormValue("t"), p.Registration)
	if errors.Is(err, store.ErrNotFound) {
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, loginPage(p.loginOptions(), "", next,
			"That confirmation link has expired or was already used."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	if created {
		p.Log.Info("account created", "account", a.ID)
	}
	p.startSession(w, r, a, next)
}

// ----- Password reset -----

func (p *panel) resetForm(w http.ResponseWriter, r *http.Request) {
	if need, err := p.Store.NeedsSetup(r.Context()); err == nil && need {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	p.render(w, r, resetRequestPage(p.Mail != nil, "", ""))
}

func (p *panel) reset(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if p.Mail == nil {
		p.render(w, r, resetRequestPage(false, "", ""))
		return
	}
	email, err := store.NormalizeEmail(r.FormValue("email"))
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, resetRequestPage(true, r.FormValue("email"), "Enter a valid email address."))
		return
	}

	l, err := p.Store.StartPasswordReset(ctx, email)
	if errors.Is(err, store.ErrRateLimited) {
		w.WriteHeader(http.StatusTooManyRequests)
		p.render(w, r, resetRequestPage(true, email,
			"Too many emails sent to that address. Use the newest one, or try again later."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}

	_, err = p.Store.AccountByEmail(ctx, email)
	known := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		p.fail(w, r, err)
		return
	}
	if known {
		link := p.BaseURL + "/login/reset/verify?t=" + url.QueryEscape(l.Link)
		if err := p.Mail.Send(ctx, email, "Reset your crossaver password", resetEmail(link, l.Code)); err != nil {
			p.Log.Error("sending password reset email", "error", err)
			w.WriteHeader(http.StatusBadGateway)
			p.render(w, r, resetRequestPage(true, email,
				"The server couldn't send the email. Try again in a minute."))
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: resetCookie, Value: l.Browser, Path: "/login/reset", MaxAge: int(store.LoginTTL / time.Second),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: p.secure(r),
	})
	p.render(w, r, resetCodePage(email, ""))
}

func resetEmail(link, code string) string {
	return fmt.Sprintf(`To set a new crossaver password, open this link:

%s

Or type this code on the reset page: %s %s

The link and the code work once, for 15 minutes. If you didn't ask to
reset your password, you can ignore this email.
`, link, code[:3], code[3:])
}

func (p *panel) resetCode(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	c, err := r.Cookie(resetCookie)
	if err != nil {
		p.render(w, r, resetRequestPage(p.Mail != nil, "",
			"This browser didn't ask for that code. Enter your email to get a new one, or use the link in the email."))
		return
	}
	password := r.FormValue("password")
	if err := store.ValidatePassword(password); err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, resetCodePage("", passwordProblem(err)))
		return
	}
	a, err := p.Store.FinishResetCode(r.Context(), c.Value, r.FormValue("code"), password)
	switch {
	case errors.Is(err, store.ErrWrongCode):
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, resetCodePage("", "That code isn't right. Check the six digits in the email."))
	case errors.Is(err, store.ErrNotFound):
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, resetRequestPage(p.Mail != nil, "",
			"That reset expired, was already used, or had too many wrong codes. Ask for a new email."))
	case err != nil:
		p.fail(w, r, err)
	default:
		p.pwLimit.reset(a.Email)
		p.Log.Info("password reset", "account", a.ID)
		p.startSession(w, r, a, "/")
	}
}

func (p *panel) resetVerifyForm(w http.ResponseWriter, r *http.Request) {
	p.render(w, r, resetVerifyPage(r.URL.Query().Get("t"), ""))
}

func (p *panel) resetVerify(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	token := r.FormValue("t")
	password := r.FormValue("password")
	if err := store.ValidatePassword(password); err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, resetVerifyPage(token, passwordProblem(err)))
		return
	}
	a, err := p.Store.FinishResetLink(r.Context(), token, password)
	if errors.Is(err, store.ErrNotFound) {
		w.WriteHeader(http.StatusUnauthorized)
		p.render(w, r, resetRequestPage(p.Mail != nil, "",
			"That reset link has expired or was already used."))
		return
	}
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.pwLimit.reset(a.Email)
	p.Log.Info("password reset", "account", a.ID)
	p.startSession(w, r, a, "/")
}

// ----- Settings: password -----

func (p *panel) passwordForm(w http.ResponseWriter, r *http.Request, a store.Account) {
	p.render(w, r, passwordPage(a.HasPassword, ""))
}

func (p *panel) updatePassword(w http.ResponseWriter, r *http.Request, a store.Account) {
	ctx := r.Context()
	if a.HasPassword {
		if p.pwLimit.blocked(a.Email) {
			w.WriteHeader(http.StatusTooManyRequests)
			p.render(w, r, passwordPage(true, "Too many failed attempts. Wait a few minutes and try again."))
			return
		}
		ok, err := p.Store.CheckPassword(ctx, a.ID, r.FormValue("current"))
		if err != nil {
			p.fail(w, r, err)
			return
		}
		if !ok {
			p.pwLimit.fail(a.Email)
			w.WriteHeader(http.StatusUnauthorized)
			p.render(w, r, passwordPage(true, "Current password isn't right."))
			return
		}
		p.pwLimit.reset(a.Email)
	}
	next := r.FormValue("password")
	if err := store.ValidatePassword(next); err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		p.render(w, r, passwordPage(a.HasPassword, passwordProblem(err)))
		return
	}
	if err := p.Store.SetPassword(ctx, a.ID, next); err != nil {
		p.fail(w, r, err)
		return
	}
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := p.Store.DeleteOtherSessions(ctx, a.ID, c.Value); err != nil {
			p.fail(w, r, err)
			return
		}
	}
	p.Log.Info("password updated", "account", a.ID)
	http.Redirect(w, r, "/settings?did=password", http.StatusSeeOther)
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
