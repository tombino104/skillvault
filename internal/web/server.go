// Package web espone il magazzino come pagine servite dal server.
package web

import (
	"bytes"
	"crypto/subtle"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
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
}

// Options sono le impostazioni di avvio.
type Options struct {
	User, Password string
	SecureCookie   bool
	ResetAccount   bool // sostituisce l'account esistente con User e Password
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

// New costruisce il gestore HTTP dell'applicazione.
func New(st *store.Store, o Options) (http.Handler, error) {
	a, err := newAuth(st, o.User, o.Password, o.SecureCookie, o.ResetAccount)
	if err != nil {
		return nil, err
	}
	s := &Server{st: st, auth: a}
	s.tpl = template.Must(template.New("").Funcs(template.FuncMap{
		"date": func(t time.Time) string { return t.Local().Format("02/01/2006 15:04") },
		"ago":  ago,
		"desc": skill.Description,
	}).ParseFS(assets, "templates/*.html"))

	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	mux.HandleFunc("GET /login", s.loginForm)
	mux.HandleFunc("POST /login", s.login)

	mux.Handle("GET /{$}", s.private(s.index))
	mux.Handle("GET /account", s.private(s.accountPage))
	mux.Handle("GET /skills/{id}/export", s.private(s.export))
	for pattern, h := range map[string]struct {
		do  action
		msg string // chiave del messaggio mostrato dopo l'azione
	}{
		"POST /logout":                  {s.logout, ""},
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
		"POST /skills/{id}/categories":  {s.setCategories, "categories"},
		"POST /skills/{id}/delete":      {s.delete, "trashed"},
		"POST /skills/{id}/restore":     {s.restore, "restored"},
		"POST /skills/{id}/delete-file": {s.deleteFile, "file-deleted"},
	} {
		mux.Handle(pattern, s.private(s.post(h.do, h.msg)))
	}

	// Blocca le richieste di scrittura provenienti da altri siti.
	return headers(http.NewCrossOriginProtection().Handler(mux)), nil
}

var messages = map[string]string{
	"account": "Account aggiornato.", "group": "Gruppo creato.", "renamed": "Gruppo rinominato.",
	"group-deleted": "Gruppo eliminato.", "category": "Categoria creata.", "category-deleted": "Categoria eliminata.",
	"created": "Skill creata.", "imported": "Importazione riuscita.", "saved": "Nuova versione salvata.",
	"activated": "Versione resa attiva.", "copied": "Skill copiata: ora è indipendente dall'originale.",
	"categories": "Categorie salvate.", "trashed": "Spostata nel cestino.", "restored": "Skill ripristinata.",
	"file-deleted": "File tolto in una nuova versione.",
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			h.Set("Cache-Control", "no-store")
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
	case errors.Is(err, store.ErrExists), errors.Is(err, store.ErrNotEmpty), errors.Is(err, store.ErrUnchanged):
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

func (s *Server) accountPage(w http.ResponseWriter, r *http.Request, ses session) {
	s.render(w, http.StatusOK, "account.html", struct {
		CSRF, User, Msg string
	}{ses.csrf, s.auth.name(), messages[r.URL.Query().Get("ok")]})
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
	Filter     store.Filter
	Groups     []store.Group
	Categories []store.Category
	Skills     []store.Skill
	Total      int
	Detail     *detail
}

type detail struct {
	store.Skill
	Versions  []store.Version
	Version   store.Version // versione mostrata
	Paths     []string
	File      string
	Content   string
	Binary    bool
	Compare   *store.Version
	Diff      []fileDiff
	CatStates []catState
}

type catState struct {
	store.Category
	On bool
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
	}, User: s.auth.name(), Msg: messages[q.Get("ok")]}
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
	if p.Skills, err = s.st.Skills(p.Filter); err != nil {
		s.fail(w, err)
		return
	}
	if id := num(q.Get("s")); id > 0 {
		if p.Detail, err = s.detail(id, q, p.Categories); err != nil {
			s.fail(w, err)
			return
		}
	}
	s.render(w, http.StatusOK, "index.html", p)
}

func (s *Server) detail(id int64, q url.Values, cats []store.Category) (*detail, error) {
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
	d.File = q.Get("f")
	if _, ok := files[d.File]; !ok {
		d.File = skill.Main
	}
	if skill.IsText(files[d.File]) {
		d.Content = string(files[d.File])
	} else {
		d.Binary = true
	}
	for _, c := range cats {
		on := false
		for _, n := range k.Categories {
			on = on || n == c.Name
		}
		d.CatStates = append(d.CatStates, catState{c, on})
	}
	if other, ok := find(num(q.Get("diff"))); ok {
		old, err := s.st.Files(id, other.ID)
		if err != nil {
			return nil, err
		}
		d.Compare = &other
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
	name, err := cleanName(r.PostFormValue("name"))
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

func (s *Server) setCategories(w http.ResponseWriter, r *http.Request) (string, error) {
	var ids []int64
	for _, v := range r.PostForm["category"] {
		ids = append(ids, num(v))
	}
	return skillURL(id(r)), s.st.SetCategories(id(r), ids)
}

func (s *Server) delete(w http.ResponseWriter, r *http.Request) (string, error) {
	return "/", s.st.Delete(id(r))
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
