package web

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/tombino104/skillvault/internal/store"
)

const (
	cookieName = "skillvault"
	sessionTTL = 7 * 24 * time.Hour
	maxFails   = 5
	lockFor    = 5 * time.Minute
	minPass    = 8
)

type session struct {
	csrf    string
	expires time.Time
}

type failure struct {
	n     int
	until time.Time
}

// auth tiene l'account (anche su database) e le sessioni aperte in memoria.
type auth struct {
	st       *store.Store
	secure   bool
	mu       sync.Mutex
	acc      store.Account
	sessions map[string]session
	fails    map[string]failure
}

func hashPassword(p string, salt []byte) []byte {
	return argon2.IDKey([]byte(p), salt, 2, 19*1024, 1, 32)
}

func newAccount(name, password string) (store.Account, error) {
	if len(password) < minPass {
		return store.Account{}, errors.New("la password deve avere almeno 8 caratteri")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	return store.Account{Name: name, Salt: salt, Hash: hashPassword(password, salt)}, nil
}

// newAuth carica l'account. Al primo avvio lo crea da user e password; con reset
// sostituisce quello esistente (serve a chi ha dimenticato la password).
func newAuth(st *store.Store, user, password string, secure, reset bool) (*auth, error) {
	acc, ok, err := st.Account()
	if err != nil {
		return nil, err
	}
	if !ok || reset {
		if acc, err = newAccount(user, password); err != nil {
			return nil, errors.New("serve SKILLVAULT_PASSWORD: " + err.Error())
		}
		if err := st.SetAccount(acc); err != nil {
			return nil, err
		}
	}
	return &auth{st: st, secure: secure, acc: acc, sessions: map[string]session{}, fails: map[string]failure{}}, nil
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// verify controlla nome e password; gli errori ripetuti bloccano l'indirizzo per un po'.
// Il lock resta preso durante Argon2: un solo tentativo alla volta.
// Chiamare con il lock preso.
func (a *auth) verify(r *http.Request, name, password string) (ok, locked bool) {
	ip, now := clientIP(r), time.Now()
	f := a.fails[ip]
	if f.n >= maxFails {
		if now.Before(f.until) {
			return false, true
		}
		f = failure{}
	}
	good := subtle.ConstantTimeCompare(hashPassword(password, a.acc.Salt), a.acc.Hash) == 1
	if name != "" {
		good = subtle.ConstantTimeCompare([]byte(name), []byte(a.acc.Name)) == 1 && good
	}
	if !good {
		a.fails[ip] = failure{f.n + 1, now.Add(lockFor)}
		return false, false
	}
	delete(a.fails, ip)
	return true, false
}

func (a *auth) login(w http.ResponseWriter, r *http.Request, name, password string) (ok, locked bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ok, locked = a.verify(r, name, password); !ok {
		return
	}
	now := time.Now()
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

// change cambia nome e/o password dopo aver controllato quella attuale.
// Le altre sessioni aperte vengono chiuse.
func (a *auth) change(r *http.Request, current, name, password string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ok, locked := a.verify(r, "", current); locked {
		return errTooMany
	} else if !ok {
		return errors.New("la password attuale non è corretta")
	}
	next := store.Account{Name: name, Salt: a.acc.Salt, Hash: a.acc.Hash}
	if password != "" {
		var err error
		if next, err = newAccount(name, password); err != nil {
			return err
		}
	}
	if err := a.st.SetAccount(next); err != nil {
		return err
	}
	a.acc = next
	keep := ""
	if c, err := r.Cookie(cookieName); err == nil {
		keep = c.Value
	}
	for k := range a.sessions {
		if k != keep {
			delete(a.sessions, k)
		}
	}
	return nil
}

var errTooMany = errors.New("troppi tentativi: riprova tra qualche minuto")

func (a *auth) name() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.acc.Name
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
