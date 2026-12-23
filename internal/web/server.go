// Package web espone il magazzino come pagine servite dal server.
package web

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tombino104/skillvault/internal/skill"
	"github.com/tombino104/skillvault/internal/store"
)

//go:embed templates static
var assets embed.FS

const maxBody = 12 << 20

type Server struct {
	st   *store.Store
	auth *auth
	tpl  *template.Template

	backupDir string

	hermesDir, hermesPath string
	pub                   sync.Mutex // una pubblicazione alla volta

	mu    sync.Mutex
	fresh map[string]string // token appena creato, mostrato una sola volta (chiave: sessione)
}

// Options sono le impostazioni di avvio.
type Options struct {
	User, Password string
	SecureCookie   bool
	ResetAccount   bool   // sostituisce l'account esistente con User e Password
	BackupDir      string // vuoto = niente backup
	HermesDir      string // cartella condivisa con Hermes; se non esiste il collegamento non c'è
	HermesPath     string // la stessa cartella, come la vede Hermes
}

func ago(t time.Time) string {
	d := int(time.Since(t).Hours() / 24)
	switch {
	case t.IsZero():
		return ""
	case time.Since(t) < time.Hour:
		return "adesso"
	case d < 1 && time.Now().Day() == t.Day():
		return "oggi"
	case d <= 1:
		return "ieri"
	case d < 30:
		return fmt.Sprintf("%d giorni fa", d)
	}
	return t.Local().Format("02/01/2006")
}

// track sono le tacche delle versioni nell'elenco: una per versione, accesa quella attiva.
// Oltre 24 si vedono le ultime; se l'attiva è più vecchia si accende la prima.
func track(active, latest int) []bool {
	n := min(latest, 24)
	t := make([]bool, max(n, 0))
	if n > 0 {
		t[min(n-1, max(0, active-1-(latest-n)))] = true
	}
	return t
}

func initial(name string) string {
	for _, r := range name {
		return string(r)
	}
	return "?"
}

// oldest mette le versioni dalla prima all'ultima, come si leggono sul righello.
func oldest(rows []row) []row {
	rows = slices.Clone(rows)
	slices.Reverse(rows)
	return rows
}

// version cambia quando cambia un file statico: così il browser non mescola
// pagine nuove con CSS o JavaScript rimasti in cache dalla versione precedente.
var version = func() string {
	h := sha256.New()
	fs.WalkDir(assets, "static", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := assets.ReadFile(p)
			h.Write(b)
		}
		return err
	})
	return fmt.Sprintf("%x", h.Sum(nil)[:6])
}()

func asset(name string) string { return "/static/" + name + "?v=" + version }

// New costruisce il gestore HTTP dell'applicazione.
func New(st *store.Store, o Options) (http.Handler, error) {
	a, err := newAuth(st, o.User, o.Password, o.SecureCookie, o.ResetAccount)
	if err != nil {
		return nil, err
	}
	s := &Server{st: st, auth: a, fresh: map[string]string{}}
	s.tpl = template.Must(template.New("").Funcs(template.FuncMap{
		"date":  func(t time.Time) string { return t.Local().Format("02/01/2006 15:04") },
		"ago":   ago,
		"asset": asset,
		"track": track, "initial": initial, "oldest": oldest,
		"desc": skill.Description,
		"ismd": func(p string) bool { return strings.HasSuffix(strings.ToLower(p), ".md") },
	}).ParseFS(assets, "templates/*.html"))

	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	mux.HandleFunc("GET /login", s.loginForm)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("POST /mcp", s.mcp)
	mux.HandleFunc("GET /mcp", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "usa POST", http.StatusMethodNotAllowed) })

	s.hermesDir, s.hermesPath = o.HermesDir, o.HermesPath
	s.backupDir = o.BackupDir
	if s.backupDir != "" {
		go s.backupLoop()
	}
	mux.Handle("GET /backups/{name}", s.private(s.downloadBackup))
	mux.Handle("GET /{$}", s.private(s.index))
	mux.Handle("GET /account", s.private(s.accountPage))
	mux.Handle("GET /guide", s.private(s.guidePage))
	mux.Handle("GET /guide/{page}", s.private(s.guidePage))
	mux.Handle("GET /palette.json", s.private(s.palette))
	mux.Handle("GET /skills/{id}/export", s.private(s.export))
	for pattern, h := range map[string]struct {
		do  action
		msg string // chiave del messaggio mostrato dopo l'azione
	}{
		"POST /logout":                  {s.logout, ""},
		"POST /tokens":                  {s.createToken, "token"},
		"POST /tokens/{id}/delete":      {s.deleteToken, "token-deleted"},
		"POST /account":                 {s.changeAccount, "account"},
		"POST /groups":                  {s.createGroup, "group"},
		"POST /groups/{id}/rename":      {s.renameGroup, "renamed"},
		"POST /groups/{id}/delete":      {s.deleteGroup, "group-deleted"},
		"POST /categories":              {s.createCategory, "category"},
		"POST /categories/{id}/delete":  {s.deleteCategory, "category-deleted"},
		"POST /skills":                  {s.createSkill, "created"},
		"POST /import":                  {s.importSkill, "imported"},
		"POST /skills/{id}/save":        {s.save, "saved"},
		"POST /skills/{id}/activate":    {s.activate, "activated"},
		"POST /skills/{id}/copy":        {s.copy, "copied"},
		"POST /groups/{id}/category":    {s.setGroupCategory, "moved"},
		"POST /skills/{id}/delete":      {s.delete, "trashed"},
		"POST /skills/{id}/restore":     {s.restore, "restored"},
		"POST /skills/{id}/delete-file": {s.deleteFile, "file-deleted"},
		"POST /skills/{id}/pull":        {s.pull, "pulled"},
		"POST /skills/{id}/revert":      {s.revert, "reverted"},
		"POST /bulk":                    {s.bulk, "bulk"},
		"POST /trash/empty":             {s.emptyTrash, "trash-emptied"},
		"POST /backups":                 {s.createBackup, "backup"},
		"POST /backups/settings":        {s.backupSettings, "settings"},
		"POST /backups/{name}/restore":  {s.restoreBackup, "restored-backup"},
		"POST /fix":                     {s.applyFixes, "fixed"},
		"POST /hermes":                  {s.hermesSwitch, "settings"},
		"POST /groups/{id}/link":        {s.hermesLink, "linked"},
		"POST /groups/{id}/unlink":      {s.hermesUnlink, "unlinked"},
		"POST /groups/{id}/publish":     {s.hermesPublish, "published"},
		"POST /groups/{id}/rollback":    {s.hermesRollback, "rolled-back"},
		"POST /groups/{id}/take":        {s.hermesTake, "taken"},
	} {
		mux.Handle(pattern, s.private(s.post(h.do, h.msg)))
	}

	// Blocca le richieste di scrittura provenienti da altri siti.
	return headers(http.NewCrossOriginProtection().Handler(mux)), nil
}

var messages = map[string]string{
	"account": "Account aggiornato.", "group": "Agente creato.", "renamed": "Agente rinominato.",
	"group-deleted": "Agente eliminato.", "category": "Categoria creata.", "category-deleted": "Categoria eliminata.",
	"created": "Skill creata.", "imported": "Importazione riuscita.", "saved": "Nuova versione salvata.",
	"activated": "Versione resa attiva.", "copied": "Skill copiata: ora è indipendente dall'originale.",
	"moved": "Agente spostato.", "trashed": "Spostata nel cestino.", "restored": "Skill ripristinata.",
	"file-deleted":  "File tolto in una nuova versione.",
	"trash-emptied": "Cestino svuotato. Prima è stato salvato un backup di sicurezza.",
	"token":         "Token creato: copialo ora, non verrà più mostrato.", "token-deleted": "Token revocato.",
	"pulled":    "Nuova versione presa dall'altra copia.",
	"reverted":  "Versione ripristinata come nuova.",
	"linked":    "Agente collegato: ora dai il comando a Hermes e pubblica.",
	"unlinked":  "Agente scollegato: le sue skill pubblicate sono state tolte da Hermes.",
	"published": "Pubblicato su Hermes. Vale dalla prossima conversazione.", "rolled-back": "Tornato alla pubblicazione precedente.",
	"taken":  "Presa da Hermes come nuova versione.",
	"backup": "Backup fatto.", "settings": "Impostazioni salvate.", "restored-backup": "Backup ripristinato.",
}

// message è il testo di conferma mostrato dopo un'azione.
func message(q url.Values) string {
	if q.Get("ok") == "fixed" {
		m := fmt.Sprintf("Sistemate %d skill.", num(q.Get("n")))
		if n := num(q.Get("skip")); n > 0 {
			m += fmt.Sprintf(" %d saltate perché un nome era già preso.", n)
		}
		return m
	}
	if q.Get("ok") != "bulk" {
		return messages[q.Get("ok")]
	}
	m := fmt.Sprintf("Fatto: %s.", q.Get("n"))
	if n := q.Get("skip"); n != "" && n != "0" {
		m += fmt.Sprintf(" Saltate %s (già presenti o non valide).", n)
	}
	return m
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		switch {
		case !strings.HasPrefix(r.URL.Path, "/static/"):
			h.Set("Cache-Control", "no-store")
		case r.URL.Query().Get("v") == version:
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		default:
			h.Set("Cache-Control", "no-cache")
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

type handler func(http.ResponseWriter, *http.Request, session)

func (s *Server) private(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ses, ok := s.auth.session(r)
		if !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		h(w, r, ses)
	})
}

// action esegue una modifica e dice dove tornare.
type action func(w http.ResponseWriter, r *http.Request) (string, error)

// userError è un messaggio che si può mostrare così com'è.
type userError struct{ error }

func bad(format string, args ...any) error { return userError{fmt.Errorf(format, args...)} }

func (s *Server) post(a action, msg string) handler {
	return func(w http.ResponseWriter, r *http.Request, ses session) {
		if err := r.ParseMultipartForm(maxBody); err != nil && !errors.Is(err, http.ErrNotMultipart) {
			s.fail(w, bad("richiesta non valida o troppo grande"))
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.PostFormValue("csrf")), []byte(ses.csrf)) != 1 {
			http.Error(w, "token CSRF non valido: ricarica la pagina", http.StatusForbidden)
			return
		}
		to, err := a(w, r)
		if err != nil {
			s.fail(w, err)
			return
		}
		if msg != "" {
			sep := "?"
			if strings.Contains(to, "?") {
				sep = "&"
			}
			to += sep + "ok=" + msg
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	status, msg := http.StatusBadRequest, err.Error()
	var ue userError
	switch {
	case errors.Is(err, store.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, store.ErrExists), errors.Is(err, store.ErrNotEmpty), errors.Is(err, store.ErrUnchanged), errors.Is(err, store.ErrLinked):
		status = http.StatusConflict
	case errors.As(err, &ue):
	default:
		log.Printf("errore: %v", err)
		status, msg = http.StatusInternalServerError, "errore interno (vedi i log)"
	}
	s.render(w, status, "error.html", msg)
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	var b bytes.Buffer
	if err := s.tpl.ExecuteTemplate(&b, name, data); err != nil {
		log.Printf("template: %v", err)
		http.Error(w, "errore interno", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(b.Bytes())
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "login.html", "")
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	ok, locked := s.auth.login(w, r, r.PostFormValue("user"), r.PostFormValue("password"))
	switch {
	case locked:
		s.render(w, http.StatusTooManyRequests, "login.html", "Troppi tentativi: riprova tra qualche minuto.")
	case !ok:
		s.render(w, http.StatusUnauthorized, "login.html", "Nome utente o password errati.")
	default:
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

// mcpURL è l'indirizzo del server MCP, visto dal browser.
func mcpURL(r *http.Request) string {
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		return "https://" + r.Host + "/mcp"
	}
	return "http://" + r.Host + "/mcp"
}

func (s *Server) accountPage(w http.ResponseWriter, r *http.Request, ses session) {
	toks, err := s.st.Tokens()
	if err == nil {
		{
			s.mu.Lock()
			fresh := s.fresh[ses.csrf]
			delete(s.fresh, ses.csrf)
			s.mu.Unlock()
			fixes, err := s.fixes()
			if err != nil {
				s.fail(w, err)
				return
			}
			s.render(w, http.StatusOK, "account.html", struct {
				CSRF, User, Msg, Fresh, MCP string
				Undo                        int64
				Tokens                      []store.Token
				Backups                     []backup
				Every, Keep                 int
				Fixes                       []fix
				HermesReady, HermesOn       bool
				HermesDir                   string
			}{ses.csrf, s.auth.name(), message(r.URL.Query()), fresh, mcpURL(r), 0, toks, s.backups(), s.every(), s.keep(), fixes, s.hermesReady(), s.hermesOn(), s.hermesDir})
			return
		}
	}
	s.fail(w, err)
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) (string, error) {
	name, err := cleanName(r.PostFormValue("name"))
	if err != nil {
		return "", err
	}
	tok, err := newToken()
	if err != nil {
		return "", err
	}
	if err := s.st.CreateToken(name, tokenHash(tok)); err != nil {
		return "", err
	}
	ses, _ := s.auth.session(r)
	s.mu.Lock()
	s.fresh[ses.csrf] = tok
	s.mu.Unlock()
	return "/account", nil
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) (string, error) {
	return "/account", s.st.DeleteToken(id(r))
}

func (s *Server) changeAccount(w http.ResponseWriter, r *http.Request) (string, error) {
	name, err := cleanName(r.PostFormValue("name"))
	if err != nil {
		return "", err
	}
	pass := r.PostFormValue("new")
	if pass != r.PostFormValue("confirm") {
		return "", bad("le due password nuove non coincidono")
	}
	if err := s.auth.change(r, r.PostFormValue("current"), name, pass); err != nil {
		return "", userError{err}
	}
	return "/account", nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) (string, error) {
	s.auth.logout(w, r)
	return "/login", nil
}

// --- pagina principale ---

type page struct {
	CSRF       string
	User       string
	Msg        string
	Undo       int64 // skill appena spostata nel cestino, per l'annulla
	Filter     store.Filter
	Groups     []store.Group
	Categories []store.Category
	Skills     []store.Skill
	Total      int
	Folders    []folder
	Agent      *store.Group    // agente scelto
	Category   *store.Category // categoria scelta, o quella dell'agente
	Detail     *detail
	Hermes     *hermesPage
	Linkable   bool // il collegamento a Hermes è acceso
	Graphing   bool // vista a grafo al posto di elenco e scheda
	Graph      *graph
	Hits       map[int64]string // dove la ricerca ha trovato il testo
}

type detail struct {
	store.Skill
	OnHermes     string // stato su Hermes, vuoto se l'agente non è collegato
	Warnings     []string
	Versions     []store.Version
	Rows         []row
	Version      store.Version // versione mostrata
	Paths        []string
	File         string
	Content      string
	Binary       bool
	Comparing    bool
	CompareTitle string
	Diff         []fileDiff
	Siblings     []sibling
}

// folder è una categoria del menu con i suoi agenti; ID 0 raccoglie quelli senza.
type folder struct {
	store.Category
	Agents []store.Group
	Open   bool
}

// organize riempie il menu e dice che cosa si sta guardando.
func (p *page) organize() {
	cat := p.Filter.Category
	for i, g := range p.Groups {
		if g.ID == p.Filter.Group {
			p.Agent, cat = &p.Groups[i], g.CategoryID
		}
	}
	for i, c := range p.Categories {
		f := folder{Category: c, Open: c.ID == cat}
		if c.ID == cat {
			p.Category = &p.Categories[i]
		}
		for _, g := range p.Groups {
			if g.CategoryID == c.ID {
				f.Agents = append(f.Agents, g)
			}
		}
		p.Folders = append(p.Folders, f)
	}
	rest := folder{Category: store.Category{Name: "Senza categoria"}, Open: len(p.Categories) == 0 || p.Agent != nil && p.Agent.CategoryID == 0}
	for _, g := range p.Groups {
		if g.CategoryID == 0 {
			rest.Agents = append(rest.Agents, g)
			rest.Count += g.Count
		}
	}
	if len(rest.Agents) > 0 || len(p.Categories) > 0 {
		p.Folders = append(p.Folders, rest)
	}
}

// hit dà il primo punto del testo che contiene una delle parole cercate.
func hit(files store.Files, query string) string {
	words := strings.Fields(strings.ToLower(query))
	for _, p := range skill.Paths(files) {
		if !skill.IsText(files[p]) {
			continue
		}
		for _, line := range strings.Split(string(files[p]), "\n") {
			low := strings.ToLower(line)
			for _, w := range words {
				if i := strings.Index(low, w); i >= 0 {
					r := []rune(strings.TrimSpace(line))
					from := max(0, utf8.RuneCountInString(low[:i])-30)
					from = min(from, len(r))
					to := min(len(r), from+90)
					return p + ": " + string(r[from:to])
				}
			}
		}
	}
	return ""
}

// row è una riga della cronologia.
type row struct {
	store.Version
	PrevID  int64 // versione precedente, 0 per la prima
	Active  bool
	Viewing bool
}

// sibling è la stessa skill in un altro gruppo.
type sibling struct {
	store.Skill
	Same bool // contenuto identico alla versione attiva di questa
}

type fileDiff struct {
	Path, Status string
	Lines        []skill.Line
}

// URL conserva i filtri correnti e aggiunge o toglie parametri (coppie chiave, valore).
func (p page) URL(kv ...any) string {
	q := url.Values{}
	if p.Filter.Group > 0 {
		q.Set("g", fmt.Sprint(p.Filter.Group))
	}
	if p.Filter.Category > 0 {
		q.Set("c", fmt.Sprint(p.Filter.Category))
	}
	if p.Filter.Query != "" {
		q.Set("q", p.Filter.Query)
	}
	if p.Filter.Deleted {
		q.Set("trash", "1")
	}
	if p.Filter.Recent {
		q.Set("o", "recent")
	}
	if p.Graphing {
		q.Set("view", "graph")
	}
	for i := 0; i+1 < len(kv); i += 2 {
		k, v := fmt.Sprint(kv[i]), fmt.Sprint(kv[i+1])
		if v == "" || v == "0" {
			q.Del(k)
		} else {
			q.Set(k, v)
		}
	}
	if len(q) == 0 {
		return "/"
	}
	return "/?" + q.Encode()
}

func num(v string) int64 {
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

func (s *Server) index(w http.ResponseWriter, r *http.Request, ses session) {
	q := r.URL.Query()
	p := page{CSRF: ses.csrf, Filter: store.Filter{
		Group: num(q.Get("g")), Category: num(q.Get("c")),
		Query: strings.TrimSpace(q.Get("q")), Deleted: q.Get("trash") == "1", Recent: q.Get("o") == "recent",
	}, User: s.auth.name(), Msg: message(q)}
	if q.Get("ok") == "trashed" {
		p.Undo = num(q.Get("undo"))
	}
	var err error
	if p.Groups, err = s.st.Groups(); err != nil {
		s.fail(w, err)
		return
	}
	for _, g := range p.Groups {
		p.Total += g.Count
	}
	if p.Categories, err = s.st.Categories(); err != nil {
		s.fail(w, err)
		return
	}
	p.organize()
	if p.Skills, err = s.st.Skills(p.Filter); err != nil {
		s.fail(w, err)
		return
	}
	if p.Filter.Query != "" {
		p.Hits = map[int64]string{}
		for _, k := range p.Skills {
			files, err := s.st.Files(k.ID, k.ActiveID)
			if err != nil {
				s.fail(w, err)
				return
			}
			p.Hits[k.ID] = hit(files, p.Filter.Query)
		}
	}
	id := num(q.Get("s"))
	if q.Get("view") == "graph" && id == 0 && !p.Filter.Deleted {
		p.Graphing = true
		p.Graph = drawGraph(p, p.Skills)
	}
	p.Linkable = s.hermesOn()
	if q.Get("view") == "hermes" && id == 0 && p.Agent != nil && p.Linkable {
		if p.Hermes, err = s.hermesPage(*p.Agent, q.Get("p")); err != nil {
			s.fail(w, err)
			return
		}
	}
	if id > 0 {
		if p.Detail, err = s.detail(id, q); err != nil {
			s.fail(w, err)
			return
		}
	}
	s.render(w, http.StatusOK, "index.html", p)
}

func (s *Server) detail(id int64, q url.Values) (*detail, error) {
	k, err := s.st.Skill(id)
	if err != nil {
		return nil, err
	}
	d := &detail{Skill: k}
	if d.Versions, err = s.st.Versions(id); err != nil {
		return nil, err
	}
	find := func(vid int64) (store.Version, bool) {
		for _, v := range d.Versions {
			if v.ID == vid {
				return v, true
			}
		}
		return store.Version{}, false
	}
	vid := num(q.Get("v"))
	if vid == 0 {
		vid = k.ActiveID
	}
	var ok bool
	if d.Version, ok = find(vid); !ok {
		return nil, store.ErrNotFound
	}
	files, err := s.st.Files(id, vid)
	if err != nil {
		return nil, err
	}
	d.Paths = skill.Paths(files)
	if !k.Deleted {
		d.Warnings = skill.Warnings(k.Name, files)
	}
	if !k.Deleted {
		d.OnHermes = s.onHermes(k)
	}
	d.File = q.Get("f")
	if _, ok := files[d.File]; !ok {
		d.File = skill.Main
	}
	if skill.IsText(files[d.File]) {
		d.Content = string(files[d.File])
	} else {
		d.Binary = true
	}
	for i, v := range d.Versions {
		r := row{Version: v, Active: v.ID == k.ActiveID, Viewing: v.ID == d.Version.ID}
		if i+1 < len(d.Versions) {
			r.PrevID = d.Versions[i+1].ID
		}
		d.Rows = append(d.Rows, r)
	}
	if !k.Deleted {
		sibs, err := s.st.Siblings(id)
		if err != nil {
			return nil, err
		}
		var mine store.Files
		for _, sb := range sibs {
			if mine == nil {
				if mine, err = s.st.Files(id, k.ActiveID); err != nil {
					return nil, err
				}
			}
			theirs, err := s.st.Files(sb.ID, sb.ActiveID)
			if err != nil {
				return nil, err
			}
			d.Siblings = append(d.Siblings, sibling{sb, skill.Same(mine, theirs)})
			if sb.ID == num(q.Get("cmp")) {
				d.Comparing = true
				d.CompareTitle = fmt.Sprintf("tra %s (v%d) e %s (v%d)", sb.Group, sb.ActiveNumber, k.Group, d.Version.Number)
				d.Diff = compare(theirs, files)
			}
		}
	}
	if other, ok := find(num(q.Get("diff"))); ok && !d.Comparing {
		old, err := s.st.Files(id, other.ID)
		if err != nil {
			return nil, err
		}
		d.Comparing = true
		d.CompareTitle = fmt.Sprintf("da v%d a v%d", other.Number, d.Version.Number)
		d.Diff = compare(old, files)
	}
	return d, nil
}

func compare(old, new store.Files) []fileDiff {
	all := store.Files{}
	for p, c := range old {
		all[p] = c
	}
	for p, c := range new {
		all[p] = c
	}
	var out []fileDiff
	for _, p := range skill.Paths(all) {
		a, inOld := old[p]
		b, inNew := new[p]
		if inOld && inNew && bytes.Equal(a, b) {
			continue
		}
		fd := fileDiff{Path: p, Status: "modificato"}
		if !inOld {
			fd.Status = "aggiunto"
		} else if !inNew {
			fd.Status = "rimosso"
		}
		if skill.IsText(a) && skill.IsText(b) {
			fd.Lines = skill.Diff(string(a), string(b))
		}
		out = append(out, fd)
	}
	return out
}

// --- azioni ---

func cleanName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || v == "." || v == ".." || utf8.RuneCountInString(v) > 80 || strings.ContainsAny(v, "/\\\r\n\t\x00") {
		return "", bad("nome non valido (1-80 caratteri, senza barre)")
	}
	return v, nil
}

func id(r *http.Request) int64 { return num(r.PathValue("id")) }

func skillURL(id int64) string { return "/?s=" + strconv.FormatInt(id, 10) }

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) (string, error) {
	name, err := cleanName(r.PostFormValue("name"))
	if err != nil {
		return "", err
	}
	gid, err := s.st.CreateGroup(name)
	if cat := num(r.PostFormValue("category")); err == nil && cat > 0 {
		err = s.st.SetGroupCategory(gid, cat)
	}
	return "/?g=" + strconv.FormatInt(gid, 10), err
}

func (s *Server) renameGroup(w http.ResponseWriter, r *http.Request) (string, error) {
	name, err := cleanName(r.PostFormValue("name"))
	if err != nil {
		return "", err
	}
	return "/?g=" + r.PathValue("id"), s.st.RenameGroup(id(r), name)
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) (string, error) {
	return "/", s.st.DeleteGroup(id(r))
}

func (s *Server) createCategory(w http.ResponseWriter, r *http.Request) (string, error) {
	name, err := cleanName(r.PostFormValue("name"))
	if err != nil {
		return "", err
	}
	return "/", s.st.CreateCategory(name)
}

func (s *Server) deleteCategory(w http.ResponseWriter, r *http.Request) (string, error) {
	return "/", s.st.DeleteCategory(id(r))
}

func (s *Server) createSkill(w http.ResponseWriter, r *http.Request) (string, error) {
	name, err := cleanName(skill.Slug(r.PostFormValue("name")))
	if err != nil {
		return "", err
	}
	md := fmt.Sprintf("---\nname: %s\ndescription: \n---\n\n# %s\n", name, name)
	sid, err := s.st.CreateSkill(num(r.PostFormValue("group")), name, "creata", "manuale",
		store.Files{skill.Main: []byte(md)})
	return skillURL(sid), groupMissing(err)
}

func groupMissing(err error) error {
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return bad("scegli un gruppo")
	}
	return err
}

// importSkill accetta un SKILL.md o uno zip. Se la skill esiste già nel gruppo aggiunge una versione.
func (s *Server) importSkill(w http.ResponseWriter, r *http.Request) (string, error) {
	f, head, err := r.FormFile("file")
	if err != nil {
		return "", bad("scegli un file .md o .zip")
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	var files store.Files
	ext := strings.ToLower(path.Ext(head.Filename))
	switch ext {
	case ".zip":
		if files, err = skill.Unzip(data); err != nil {
			return "", userError{err}
		}
	case ".md":
		files = store.Files{skill.Main: data}
		if err := skill.Validate(files); err != nil {
			return "", userError{err}
		}
	default:
		return "", bad("sono ammessi solo file .md o .zip")
	}
	name := skill.Name(files[skill.Main])
	if name == "" {
		name = strings.TrimSuffix(head.Filename, path.Ext(head.Filename))
	}
	if name, err = cleanName(name); err != nil {
		return "", err
	}
	group := num(r.PostFormValue("group"))
	existing, err := s.st.Skills(store.Filter{Group: group})
	if err != nil {
		return "", err
	}
	for _, k := range existing {
		if group > 0 && strings.EqualFold(k.Name, name) {
			// Uno .md da solo aggiorna SKILL.md e conserva gli altri file.
			if ext == ".md" {
				old, err := s.st.Files(k.ID, k.ActiveID)
				if err != nil {
					return "", err
				}
				old[skill.Main] = data
				files = old
			}
			_, err := s.st.AddVersion(k.ID, "importata da "+head.Filename, "import", files)
			return skillURL(k.ID), err
		}
	}
	sid, err := s.st.CreateSkill(group, name, "importata da "+head.Filename, "import", files)
	return skillURL(sid), groupMissing(err)
}

// base restituisce i file della versione da cui parte la modifica.
func (s *Server) base(r *http.Request) (store.Files, error) {
	return s.st.Files(id(r), num(r.PostFormValue("base")))
}

func (s *Server) save(w http.ResponseWriter, r *http.Request) (string, error) {
	files, err := s.base(r)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(r.PostFormValue("path"))
	// Il browser manda gli a capo come CRLF: si torna allo stile del file originale.
	content := strings.ReplaceAll(r.PostFormValue("content"), "\r\n", "\n")
	old, existed := files[name]
	if r.PostFormValue("new") == "1" && existed {
		return "", bad("il file %s esiste già", name)
	}
	if bytes.Contains(old, []byte("\r\n")) {
		content = strings.ReplaceAll(content, "\n", "\r\n")
	}
	if existed && string(old) == content {
		return "", store.ErrUnchanged
	}
	files[name] = []byte(content)
	if err := skill.Validate(files); err != nil {
		return "", userError{err}
	}
	note := strings.TrimSpace(r.PostFormValue("note"))
	if note == "" {
		note = "modificato " + name
	}
	_, err = s.st.AddVersion(id(r), note, "manuale", files)
	return skillURL(id(r)) + "&f=" + url.QueryEscape(name), err
}

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) (string, error) {
	files, err := s.base(r)
	if err != nil {
		return "", err
	}
	name := r.PostFormValue("path")
	if _, ok := files[name]; !ok || name == skill.Main {
		return "", bad("questo file non si può togliere")
	}
	delete(files, name)
	_, err = s.st.AddVersion(id(r), "rimosso "+name, "manuale", files)
	return skillURL(id(r)), err
}

func (s *Server) activate(w http.ResponseWriter, r *http.Request) (string, error) {
	return skillURL(id(r)), s.st.Activate(id(r), num(r.PostFormValue("version")))
}

func (s *Server) copy(w http.ResponseWriter, r *http.Request) (string, error) {
	sid, err := s.st.Copy(id(r), num(r.PostFormValue("group")))
	return skillURL(sid), groupMissing(err)
}

func (s *Server) setGroupCategory(w http.ResponseWriter, r *http.Request) (string, error) {
	return "/?g=" + r.PathValue("id"), s.st.SetGroupCategory(id(r), num(r.PostFormValue("category")))
}

func (s *Server) delete(w http.ResponseWriter, r *http.Request) (string, error) {
	return "/?undo=" + r.PathValue("id"), s.st.Delete(id(r))
}

// pull porta in una skill il contenuto attivo di un'altra copia dello stesso nome.
func (s *Server) pull(w http.ResponseWriter, r *http.Request) (string, error) {
	sibs, err := s.st.Siblings(id(r))
	if err != nil {
		return "", err
	}
	from := num(r.PostFormValue("from"))
	for _, src := range sibs {
		if src.ID != from {
			continue
		}
		theirs, err := s.st.Files(src.ID, src.ActiveID)
		if err != nil {
			return "", err
		}
		k, err := s.st.Skill(id(r))
		if err != nil {
			return "", err
		}
		mine, err := s.st.Files(k.ID, k.ActiveID)
		if err != nil {
			return "", err
		}
		if skill.Same(mine, theirs) {
			return "", store.ErrUnchanged
		}
		note := fmt.Sprintf("presa da %s v%d", src.Group, src.ActiveNumber)
		_, err = s.st.AddVersion(k.ID, note, "copia", theirs)
		return skillURL(k.ID), err
	}
	return "", store.ErrNotFound
}

// revert rimette come nuova versione il contenuto di una versione vecchia.
func (s *Server) revert(w http.ResponseWriter, r *http.Request) (string, error) {
	k, err := s.st.Skill(id(r))
	if err != nil {
		return "", err
	}
	vid := num(r.PostFormValue("version"))
	versions, err := s.st.Versions(k.ID)
	if err != nil {
		return "", err
	}
	for _, v := range versions {
		if v.ID != vid {
			continue
		}
		old, err := s.st.Files(k.ID, v.ID)
		if err != nil {
			return "", err
		}
		cur, err := s.st.Files(k.ID, k.ActiveID)
		if err != nil {
			return "", err
		}
		if skill.Same(old, cur) {
			return "", store.ErrUnchanged
		}
		_, err = s.st.AddVersion(k.ID, fmt.Sprintf("ripristinata da v%d", v.Number), "ripristino", old)
		return skillURL(k.ID), err
	}
	return "", store.ErrNotFound
}

// backURL tiene i filtri della pagina da cui è partita un'azione su più skill.
func backURL(raw string) url.Values {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || strings.HasPrefix(raw, "//") {
		return url.Values{}
	}
	q := u.Query()
	for _, k := range []string{"ok", "n", "skip", "undo"} {
		q.Del(k)
	}
	return q
}

// bulk applica la stessa azione a più skill scelte nell'elenco.
func (s *Server) bulk(w http.ResponseWriter, r *http.Request) (string, error) {
	var ids []int64
	for _, v := range r.PostForm["id"] {
		if n := num(v); n > 0 {
			ids = append(ids, n)
		}
	}
	if len(ids) == 0 {
		return "", bad("scegli almeno una skill")
	}
	if len(ids) > 500 {
		return "", bad("troppe skill selezionate")
	}
	done, skipped := 0, 0
	count := func(err error) error {
		switch {
		case err == nil:
			done++
		case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrExists):
			skipped++
		default:
			return err
		}
		return nil
	}
	switch r.PostFormValue("op") {
	case "copy":
		var groups []int64
		for _, v := range r.PostForm["group"] {
			if n := num(v); n > 0 {
				groups = append(groups, n)
			}
		}
		if len(groups) == 0 {
			return "", bad("scegli almeno un gruppo di destinazione")
		}
		for _, sid := range ids {
			for _, g := range groups {
				_, err := s.st.Copy(sid, g)
				if err := count(err); err != nil {
					return "", groupMissing(err)
				}
			}
		}
	case "trash":
		for _, sid := range ids {
			if err := count(s.st.Delete(sid)); err != nil {
				return "", err
			}
		}
	default:
		return "", bad("azione non valida")
	}
	q := backURL(r.PostFormValue("back"))
	q.Set("n", strconv.Itoa(done))
	q.Set("skip", strconv.Itoa(skipped))
	return "/?" + q.Encode(), nil
}

// palette dà l'elenco per la ricerca rapida (Ctrl+K).
func (s *Server) palette(w http.ResponseWriter, r *http.Request, _ session) {
	type item struct{ K, L, S, U string }
	var out []item
	skills, err := s.st.Skills(store.Filter{})
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, k := range skills {
		out = append(out, item{"skill", k.Name, k.Group, skillURL(k.ID)})
	}
	groups, _ := s.st.Groups()
	for _, g := range groups {
		out = append(out, item{"agente", g.Name, "", "/?g=" + strconv.FormatInt(g.ID, 10)})
	}
	cats, _ := s.st.Categories()
	for _, c := range cats {
		out = append(out, item{"categoria", c.Name, "", "/?c=" + strconv.FormatInt(c.ID, 10)})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *Server) restore(w http.ResponseWriter, r *http.Request) (string, error) {
	return skillURL(id(r)), s.st.Restore(id(r))
}

func (s *Server) export(w http.ResponseWriter, r *http.Request, _ session) {
	k, err := s.st.Skill(id(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	vid := num(r.URL.Query().Get("v"))
	if vid == 0 {
		vid = k.ActiveID
	}
	files, err := s.st.Files(k.ID, vid)
	if err != nil {
		s.fail(w, err)
		return
	}
	var b bytes.Buffer
	if err := skill.Zip(&b, k.Name, files); err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(k.Name+".zip"))
	w.Write(b.Bytes())
}
