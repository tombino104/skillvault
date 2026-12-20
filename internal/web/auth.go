package web

import (
	"crypto/rand"
	"crypto/subtle"
	"net"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	cookieName = "skillvault"
	sessionTTL = 7 * 24 * time.Hour
	maxFails   = 5
	lockFor    = 5 * time.Minute
)

type session struct {
	csrf    string
	expires time.Time
}

type failure struct {
	n     int
	until time.Time
}

// auth tiene in memoria l'hash della password e le sessioni aperte.
type auth struct {
	salt, hash []byte
	secure     bool
	mu         sync.Mutex
	sessions   map[string]session
	fails      map[string]failure
}

func hashPassword(p string, salt []byte) []byte {
	return argon2.IDKey([]byte(p), salt, 2, 19*1024, 1, 32)
}

func newAuth(password string, secure bool) *auth {
	salt := make([]byte, 16)
	rand.Read(salt)
	return &auth{salt: salt, hash: hashPassword(password, salt), secure: secure,
		sessions: map[string]session{}, fails: map[string]failure{}}
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// login verifica la password; gli errori ripetuti bloccano l'indirizzo per un po'.
// Il lock resta preso durante Argon2: un solo tentativo alla volta.
func (a *auth) login(w http.ResponseWriter, r *http.Request, password string) (ok, locked bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ip, now := clientIP(r), time.Now()
	f := a.fails[ip]
	if f.n >= maxFails {
		if now.Before(f.until) {
			return false, true
		}
		f = failure{}
	}
	if subtle.ConstantTimeCompare(hashPassword(password, a.salt), a.hash) != 1 {
		a.fails[ip] = failure{f.n + 1, now.Add(lockFor)}
		return false, false
	}
	delete(a.fails, ip)
	for k, s := range a.sessions {
		if now.After(s.expires) {
			delete(a.sessions, k)
		}
	}
	token := rand.Text()
	a.sessions[token] = session{csrf: rand.Text(), expires: now.Add(sessionTTL)}
	a.setCookie(w, token, int(sessionTTL.Seconds()))
	return true, false
}

func (a *auth) setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode})
}

func (a *auth) session(r *http.Request) (session, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return session{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[c.Value]
	return s, ok && time.Now().Before(s.expires)
}

func (a *auth) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		a.mu.Lock()
		delete(a.sessions, c.Value)
		a.mu.Unlock()
	}
	a.setCookie(w, "", -1)
}
