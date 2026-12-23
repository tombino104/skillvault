package web

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/tombino104/skillvault/internal/hermes"
	"github.com/tombino104/skillvault/internal/skill"
	"github.com/tombino104/skillvault/internal/store"
)

// Stati di una skill rispetto a Hermes.
const (
	hSame    = "pubblicata"
	hNew     = "da pubblicare"
	hUpdate  = "da aggiornare"
	hChanged = "modificata su Hermes"
	hGone    = "da togliere"
	hForeign = "solo su Hermes"
	hInvalid = "nome non valido"
)

// hermesRow è una skill confrontata con la cartella che Hermes legge.
type hermesRow struct {
	Name     string
	ID       int64 // 0 se in Skillvault non c'è
	Active   int   // versione attiva qui
	There    int   // versione pubblicata, 0 se manca o non viene da qui
	Present  bool  // c'è su Hermes
	State    string
	Strange  bool
	mine, at store.Files
	version  int64
}

// Pick dice se la riga si può scegliere; Checked se è già scelta: ciò che è stato modificato
// su Hermes si sovrascrive solo se lo decide l'utente.
func (r hermesRow) Pick() bool {
	return r.State != hSame && r.State != hForeign && r.State != hInvalid
}
func (r hermesRow) Checked() bool { return r.Pick() && r.State != hChanged }
func (r hermesRow) CanTake() bool {
	return (r.State == hChanged || r.State == hForeign) && !r.Strange
}
func (r hermesRow) CanDiff() bool {
	return r.Present && r.ID > 0 && r.State != hSame && r.State != hInvalid
}

type hermesPage struct {
	Dir, Command  string // cartella dell'agente e comando che la fa leggere a Hermes
	Suggest       string
	Rows          []hermesRow
	Todo, Changed int
	At, Before    time.Time
	Undo          bool
	Seen          string // impronta di ciò che si vede: se cambia prima del clic, non si pubblica
	Diff          []fileDiff
	DiffName      string
}

func (s *Server) hermesReady() bool {
	info, err := os.Stat(s.hermesDir)
	return s.hermesDir != "" && err == nil && info.IsDir()
}

func (s *Server) hermesOn() bool {
	return s.st.Setting("hermes", "0") == "1" && s.hermesReady()
}

func (s *Server) hermesOpen() (*hermes.Dir, error) {
	if !s.hermesOn() {
		return nil, bad("il collegamento a Hermes è spento: si accende dalle impostazioni")
	}
	d, err := hermes.Open(s.hermesDir)
	if err != nil {
		log.Printf("hermes: %v", err)
		return nil, bad("la cartella di Hermes non si apre")
	}
	return d, nil
}

// umbrelSkills è la cartella che Umbrel aggiunge a ogni profilo di Hermes. Fuori da Umbrel non esiste e Hermes la salta.
const umbrelSkills = "/app/umbrel-context/skills"

// hermesCommand fa leggere al profilo la cartella pubblicata. Il valore deve essere un elenco: un
// percorso solo toglierebbe le skill di Umbrel e, al riavvio di Hermes, Umbrel lo cancellerebbe.
// I nomi sono già controllati da ValidName.
func (s *Server) hermesCommand(dir string) string {
	return "hermes -p " + dir + ` config set skills.external_dirs '["` + umbrelSkills + `", "` + s.hermesPath + "/" + dir + `"]'`
}

// guidePages sono le pagine della guida, nell'ordine del menu: ognuna ha il suo template guide-<nome>.html.
var guidePages = []guideLink{
	{"", "Per iniziare"},
	{"skill", "Scrivere le skill"},
	{"versioni", "Versioni"},
	{"agenti", "Agenti e categorie"},
	{"hermes", "Collegare Hermes"},
	{"abbina", "Abbinare gli agenti"},
	{"mcp", "Agenti AI (MCP)"},
	{"backup", "Backup e cestino"},
	{"account", "Account e aspetto"},
	{"installa", "Installazione"},
}

type guideLink struct{ Page, Title string }

// guide è la guida dell'app. Nella pagina di Hermes i passi che Skillvault può controllare si segnano da soli.
type guide struct {
	Page, Title       string
	Pages             []guideLink
	MCP               string
	CSRF, User, Msg   string
	Undo              int64
	Dir, Path         string // la cartella condivisa vista da Skillvault e da Hermes
	Ready, Writable   bool
	On                bool
	Agents            []guideAgent // collegati a Hermes
	Unlinked          []store.Group
	Linked, Published int
}

type guideAgent struct {
	store.Group
	Dir, Command string // vuoti se l'agente non è collegato
	At           time.Time
}

func (s *Server) guidePage(w http.ResponseWriter, r *http.Request, ses session) {
	page := r.PathValue("page")
	i := slices.IndexFunc(guidePages, func(l guideLink) bool { return l.Page == page })
	if i < 0 {
		s.fail(w, store.ErrNotFound)
		return
	}
	g := guide{Page: page, Title: guidePages[i].Title, Pages: guidePages, MCP: mcpURL(r),
		CSRF: ses.csrf, User: s.auth.name(), Dir: s.hermesDir, Path: s.hermesPath, Ready: s.hermesReady(), On: s.hermesOn()}
	groups, err := s.st.Groups()
	if err != nil {
		s.fail(w, err)
		return
	}
	links, err := s.st.HermesLinks()
	if err != nil {
		s.fail(w, err)
		return
	}
	var d *hermes.Dir
	if g.Ready {
		if d, err = hermes.Open(s.hermesDir); err == nil {
			defer d.Close()
			s.pub.Lock()
			defer s.pub.Unlock()
			g.Writable = d.Check() == nil
		}
	}
	for _, a := range groups {
		dir := links[a.ID]
		if dir == "" {
			g.Unlinked = append(g.Unlinked, a)
			continue
		}
		ga := guideAgent{Group: a, Dir: dir, Command: s.hermesCommand(dir)}
		if d != nil {
			ga.At = d.At(dir)
		}
		if !ga.At.IsZero() {
			g.Published++
		}
		g.Agents = append(g.Agents, ga)
	}
	g.Linked = len(g.Agents)
	s.render(w, http.StatusOK, "guide-"+cmp.Or(page, "inizio")+".html", g)
}

// hermesRows confronta le versioni attive dell'agente con la sua cartella.
func (s *Server) hermesRows(d *hermes.Dir, group int64, dir string) ([]hermesRow, hermes.Agent, error) {
	there, err := d.Read(dir)
	if err != nil {
		return nil, there, err
	}
	list, err := s.st.Skills(store.Filter{Group: group})
	if err != nil {
		return nil, there, err
	}
	rows := map[string]hermesRow{}
	for _, k := range list {
		files, err := s.st.Files(k.ID, k.ActiveID)
		if err != nil {
			return nil, there, err
		}
		r := hermesRow{Name: k.Name, ID: k.ID, Active: k.ActiveNumber, version: k.ActiveID, mine: files, State: hNew}
		if !skill.ValidName(k.Name) {
			r.State = hInvalid
		}
		rows[k.Name] = r
	}
	for name, c := range there.Skills {
		r, here := rows[name]
		r.Name, r.Present, r.Strange, r.at = name, true, c.Strange, c.Files
		if !c.Changed {
			r.There = c.Version
		}
		switch {
		case here && !c.Strange && skill.Same(r.mine, c.Files):
			r.State = hSame
			r.There = r.Active
		case !here && !c.Ours:
			r.State = hForeign
		case c.Changed:
			r.State = hChanged
		case here:
			r.State = hUpdate
		default:
			r.State = hGone
		}
		rows[name] = r
	}
	out := make([]hermesRow, 0, len(rows))
	for _, name := range slices.Sorted(maps.Keys(rows)) {
		out = append(out, rows[name])
	}
	return out, there, nil
}

// seen è l'impronta di tutto ciò che la pagina confronta.
func seen(rows []hermesRow) string {
	h := sha256.New()
	for _, r := range rows {
		fmt.Fprintf(h, "%q %d %s %t %s\n", r.Name, r.version, r.State, r.Strange, hermes.Hash(r.at))
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:12])
}

func (s *Server) hermesPage(g store.Group, diff string) (*hermesPage, error) {
	p := &hermesPage{Dir: s.st.HermesDir(g.ID), Suggest: skill.Slug(g.Name)}
	if p.Dir == "" {
		return p, nil
	}
	p.Command = s.hermesCommand(p.Dir)
	d, err := s.hermesOpen()
	if err != nil {
		return nil, err
	}
	defer d.Close()
	s.pub.Lock()
	defer s.pub.Unlock()
	var there hermes.Agent
	if p.Rows, there, err = s.hermesRows(d, g.ID, p.Dir); err != nil {
		return nil, hermesFail(err)
	}
	p.At = there.At
	p.Before, p.Undo = d.Previous(p.Dir)
	p.Seen = seen(p.Rows)
	for _, r := range p.Rows {
		if r.Pick() {
			p.Todo++
		}
		if r.State == hChanged {
			p.Changed++
		}
		if r.Name == diff && r.CanDiff() {
			p.DiffName, p.Diff = r.Name, compare(r.at, r.mine)
		}
	}
	return p, nil
}

// onHermes è la frase mostrata nella scheda di una skill.
func (s *Server) onHermes(k store.Skill) string {
	dir := s.st.HermesDir(k.GroupID)
	if dir == "" || !s.hermesOn() {
		return ""
	}
	d, err := s.hermesOpen()
	if err != nil {
		return ""
	}
	defer d.Close()
	s.pub.Lock()
	defer s.pub.Unlock()
	rows, _, err := s.hermesRows(d, k.GroupID, dir)
	if err != nil {
		return "stato non leggibile"
	}
	for _, r := range rows {
		if r.ID != k.ID {
			continue
		}
		if r.State == hUpdate {
			return fmt.Sprintf("c'è la v%d", r.There)
		}
		return r.State
	}
	return ""
}

func hermesFail(err error) error {
	log.Printf("hermes: %v", err)
	return bad("non riesco a leggere o scrivere la cartella di Hermes (vedi i log)")
}

func hermesURL(group int64) string {
	return "/?g=" + strconv.FormatInt(group, 10) + "&view=hermes"
}

// --- azioni ---

func (s *Server) hermesSwitch(w http.ResponseWriter, r *http.Request) (string, error) {
	on := "0"
	if r.PostFormValue("on") == "1" {
		if !s.hermesReady() {
			return "", bad("la cartella di Hermes non è collegata a Skillvault")
		}
		on = "1"
	}
	return "/account", s.st.SetSetting("hermes", on)
}

func (s *Server) hermesLink(w http.ResponseWriter, r *http.Request) (string, error) {
	d, err := s.hermesOpen()
	if err != nil {
		return "", err
	}
	defer d.Close()
	dir := r.PostFormValue("dir")
	if !skill.ValidName(dir) {
		return "", bad("scrivi il nome del profilo come in Hermes: minuscole, numeri, punto, trattino e _")
	}
	if s.st.HermesDir(id(r)) != "" {
		return "", bad("questo agente è già collegato")
	}
	if err := s.st.LinkHermes(id(r), dir); errors.Is(err, store.ErrExists) {
		return "", bad("un altro agente pubblica già nel profilo %s", dir)
	} else if err != nil {
		return "", err
	}
	if err := d.Init(dir); err != nil {
		s.st.UnlinkHermes(id(r))
		return "", hermesFail(err)
	}
	return hermesURL(id(r)), nil
}

// hermesAct apre la cartella dell'agente e, se richiesto, controlla che non sia cambiato nulla
// da quando l'utente ha visto la pagina.
func (s *Server) hermesAct(r *http.Request, fn func(d *hermes.Dir, dir string, rows []hermesRow) error) (string, error) {
	dir := s.st.HermesDir(id(r))
	if dir == "" {
		return "", store.ErrNotFound
	}
	d, err := s.hermesOpen()
	if err != nil {
		return "", err
	}
	defer d.Close()
	s.pub.Lock()
	defer s.pub.Unlock()
	rows, _, err := s.hermesRows(d, id(r), dir)
	if err != nil {
		return "", hermesFail(err)
	}
	if r.PostFormValue("seen") != seen(rows) {
		return "", bad("nel frattempo qualcosa è cambiato, qui o su Hermes: torna indietro, ricarica la pagina e ricontrolla")
	}
	return hermesURL(id(r)), fn(d, dir, rows)
}

func (s *Server) hermesPublish(w http.ResponseWriter, r *http.Request) (string, error) {
	return s.hermesAct(r, func(d *hermes.Dir, dir string, rows []hermesRow) error {
		set, remove := map[string]hermes.Item{}, []string{}
		for _, row := range rows {
			if !row.Pick() || !slices.Contains(r.PostForm["skill"], row.Name) {
				continue
			}
			if row.ID == 0 {
				remove = append(remove, row.Name)
			} else {
				set[row.Name] = hermes.Item{ID: row.ID, Version: row.Active, Files: row.mine}
			}
		}
		if len(set)+len(remove) == 0 {
			return bad("scegli almeno una skill")
		}
		if err := d.Publish(dir, set, remove); err != nil {
			return hermesFail(err)
		}
		return nil
	})
}

func (s *Server) hermesRollback(w http.ResponseWriter, r *http.Request) (string, error) {
	return s.hermesAct(r, func(d *hermes.Dir, dir string, _ []hermesRow) error {
		err := d.Rollback(dir)
		if errors.Is(err, hermes.ErrNoPrevious) {
			return userError{err}
		}
		if err != nil {
			return hermesFail(err)
		}
		return nil
	})
}

// hermesUnlink toglie da Hermes le skill pubblicate, non quelle nate lì, e dimentica il collegamento.
func (s *Server) hermesUnlink(w http.ResponseWriter, r *http.Request) (string, error) {
	return s.hermesAct(r, func(d *hermes.Dir, dir string, rows []hermesRow) error {
		var remove []string
		for _, row := range rows {
			if row.Present && row.State != hForeign {
				remove = append(remove, row.Name)
			}
		}
		if len(remove) > 0 {
			if err := d.Publish(dir, nil, remove); err != nil {
				return hermesFail(err)
			}
		}
		return s.st.UnlinkHermes(id(r))
	})
}

// hermesTake porta in Skillvault, come nuova versione, una skill modificata o nata su Hermes.
func (s *Server) hermesTake(w http.ResponseWriter, r *http.Request) (string, error) {
	name := r.PostFormValue("skill")
	to := ""
	_, err := s.hermesAct(r, func(d *hermes.Dir, dir string, rows []hermesRow) error {
		for _, row := range rows {
			if row.Name != name || !row.CanTake() {
				continue
			}
			if err := skill.Validate(row.at); err != nil {
				return userError{err}
			}
			sid := row.ID
			var err error
			if sid == 0 {
				sid, err = s.st.CreateSkill(id(r), name, "presa da Hermes", "hermes", row.at)
			} else {
				_, err = s.st.AddVersion(sid, "modificata su Hermes", "hermes", row.at)
			}
			if err != nil {
				return err
			}
			to = "/?" + url.Values{"s": {strconv.FormatInt(sid, 10)}, "g": {r.PathValue("id")}}.Encode()
			k, err := s.st.Skill(sid)
			if err != nil {
				return err
			}
			if err := d.Adopt(dir, name, hermes.Item{ID: sid, Version: k.ActiveNumber, Files: row.at}); err != nil {
				return hermesFail(err)
			}
			return nil
		}
		return store.ErrNotFound
	})
	return to, err
}
