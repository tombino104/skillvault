package web

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/tombino104/skillvault/internal/skill"
	"github.com/tombino104/skillvault/internal/store"
)

// Server MCP (Model Context Protocol) su HTTP, pensato per configurare il magazzino:
// un agente con il token può gestire agenti (gruppi), categorie e skill. Non tocca
// l'account né i token, e le skill eliminate finiscono nel cestino.

const mcpVersion = "2025-06-18"

func tokenHash(t string) []byte { h := sha256.Sum256([]byte(t)); return h[:] }

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "sv_" + base64.RawURLEncoding.EncodeToString(b), nil
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func reply(w http.ResponseWriter, id json.RawMessage, result any, e *rpcError) {
	out := map[string]any{"jsonrpc": "2.0", "id": id}
	if e != nil {
		out["error"] = e
	} else {
		out["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *Server) mcp(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	var t store.Token
	var err error
	if tok != "" && tok != r.Header.Get("Authorization") {
		t, err = s.st.TokenByHash(tokenHash(tok))
	} else {
		err = store.ErrNotFound
	}
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="skillvault"`)
		http.Error(w, "token mancante o non valido", http.StatusUnauthorized)
		return
	}
	var req rpcRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		reply(w, nil, nil, &rpcError{-32700, "JSON non valido"})
		return
	}
	if len(req.ID) == 0 { // notifica: nessuna risposta
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch req.Method {
	case "initialize":
		reply(w, req.ID, map[string]any{
			"protocolVersion": mcpVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "skillvault", "version": "1"},
			"instructions":    "Magazzino delle skill, per scriverle e organizzarle (non per eseguirle). Ogni agente ha il proprio insieme di skill: usa list_agents per conoscerli. Ogni salvataggio crea una nuova versione. Il file principale di una skill è SKILL.md, con intestazione YAML (name, description). Scrivi UNA skill per argomento, ciascuna con il proprio nome: mai il nome dell'agente e mai più skill come file di una sola. Regole di Hermes: name al massimo 64 caratteri, solo minuscole, numeri, punto, trattino e _; description in una frase, meglio entro 60 caratteri (massimo 1024); SKILL.md massimo 100000 caratteri; file di supporto solo in references/, templates/, scripts/, assets/. Prima di eliminare qualcosa chiedi conferma all'utente.",
		}, nil)
	case "ping":
		reply(w, req.ID, map[string]any{}, nil)
	case "tools/list":
		reply(w, req.ID, map[string]any{"tools": mcpTools}, nil)
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(req.Params, &p) != nil {
			reply(w, req.ID, nil, &rpcError{-32602, "parametri non validi"})
			return
		}
		text, err := s.callTool(t, p.Name, p.Arguments)
		if errors.Is(err, errUnknownTool) {
			reply(w, req.ID, nil, &rpcError{-32602, "strumento sconosciuto"})
			return
		}
		if err != nil {
			text = err.Error()
		}
		reply(w, req.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": err != nil}, nil)
	default:
		reply(w, req.ID, nil, &rpcError{-32601, "metodo non supportato"})
	}
}

var errUnknownTool = errors.New("strumento sconosciuto")

func obj(props map[string]any, required ...string) map[string]any {
	return map[string]any{"type": "object", "properties": props, "required": required}
}

var str = func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }

var (
	agentArg = str("nome dell'agente")
	nameArg  = str("nome della skill")
)

func tool(name, desc string, props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"name": name, "description": desc, "inputSchema": obj(props, required...)}
}

var strList = func(d string) map[string]any {
	return map[string]any{"type": "array", "description": d, "items": map[string]any{"type": "string"}}
}

var mcpTools = []map[string]any{
	tool("list_agents", "Elenca gli agenti (gruppi di skill).", map[string]any{}),
	tool("create_agent", "Crea un agente, se indicata dentro una categoria esistente.", map[string]any{"agent": agentArg, "category": str("categoria")}, "agent"),
	tool("set_agent_category", "Sposta un agente in una categoria (vuota per toglierlo).", map[string]any{"agent": agentArg, "category": str("categoria")}, "agent", "category"),
	tool("rename_agent", "Rinomina un agente.", map[string]any{"agent": agentArg, "new_name": str("nuovo nome")}, "agent", "new_name"),
	tool("delete_agent", "Elimina un agente senza skill (contano anche quelle nel cestino).", map[string]any{"agent": agentArg}, "agent"),
	tool("list_categories", "Elenca le categorie, cioè i raggruppamenti degli agenti.", map[string]any{}),
	tool("create_category", "Crea una categoria.", map[string]any{"category": str("nome")}, "category"),
	tool("delete_category", "Elimina una categoria; agenti e skill restano.", map[string]any{"category": str("nome")}, "category"),
	tool("list_skills", "Elenca le skill, con descrizione e versione. Tutti i filtri sono facoltativi.", map[string]any{
		"agent": agentArg, "category": str("categoria"), "query": str("testo nel nome o nel contenuto"),
		"trash": map[string]any{"type": "boolean", "description": "mostra il cestino"}}),
	tool("read_skill", "Legge i file di una skill (versione attiva, o quella indicata).", map[string]any{
		"agent": agentArg, "name": nameArg, "version": map[string]any{"type": "integer"}}, "agent", "name"),
	tool("list_versions", "Elenca la cronologia di una skill.", map[string]any{"agent": agentArg, "name": nameArg}, "agent", "name"),
	tool("save_skill", "Crea la skill o ne salva una nuova versione. I file indicati sostituiscono quelli omonimi, gli altri restano; SKILL.md è obbligatorio per una skill nuova.", map[string]any{
		"agent": agentArg, "name": nameArg,
		"files":        map[string]any{"type": "object", "description": "percorso relativo → contenuto testuale", "additionalProperties": map[string]any{"type": "string"}},
		"remove_files": strList("file da togliere nella nuova versione"),
		"note":         str("che cosa è cambiato")}, "agent", "name"),
	tool("activate_version", "Rende attiva una versione precedente.", map[string]any{
		"agent": agentArg, "name": nameArg, "version": map[string]any{"type": "integer"}}, "agent", "name", "version"),
	tool("copy_skill", "Copia una skill in un altro agente.", map[string]any{"agent": agentArg, "name": nameArg, "to_agent": str("agente di destinazione")}, "agent", "name", "to_agent"),
	tool("delete_skill", "Sposta una skill nel cestino.", map[string]any{"agent": agentArg, "name": nameArg}, "agent", "name"),
	tool("empty_trash", "Elimina per sempre tutte le skill nel cestino (prima salva un backup). Chiedi conferma all'utente.", map[string]any{}),
	tool("restore_skill", "Recupera una skill dal cestino.", map[string]any{"agent": agentArg, "name": nameArg}, "agent", "name"),
}

func (s *Server) group(name string) (store.Group, error) {
	list, err := s.st.Groups()
	if err != nil {
		return store.Group{}, err
	}
	for _, g := range list {
		if strings.EqualFold(g.Name, strings.TrimSpace(name)) {
			return g, nil
		}
	}
	return store.Group{}, fmt.Errorf("agente «%s» non trovato", name)
}

func (s *Server) category(name string) (store.Category, error) {
	list, err := s.st.Categories()
	if err != nil {
		return store.Category{}, err
	}
	for _, c := range list {
		if strings.EqualFold(c.Name, strings.TrimSpace(name)) {
			return c, nil
		}
	}
	return store.Category{}, fmt.Errorf("categoria «%s» non trovata", name)
}

// find cerca per agente e nome; nel cestino, tra gli omonimi prende il più recente.
func (s *Server) find(agent, name string, trash bool) (store.Skill, error) {
	g, err := s.group(agent)
	if err != nil {
		return store.Skill{}, err
	}
	list, err := s.st.Skills(store.Filter{Group: g.ID, Deleted: trash, Recent: true})
	if err != nil {
		return store.Skill{}, err
	}
	for _, k := range list {
		if strings.EqualFold(k.Name, strings.TrimSpace(name)) {
			return k, nil
		}
	}
	return store.Skill{}, fmt.Errorf("skill «%s» non trovata nell'agente %s", name, g.Name)
}

func (s *Server) callTool(t store.Token, tool string, raw json.RawMessage) (string, error) {
	var a struct {
		Agent    string            `json:"agent"`
		ToAgent  string            `json:"to_agent"`
		NewName  string            `json:"new_name"`
		Name     string            `json:"name"`
		Category string            `json:"category"`
		Query    string            `json:"query"`
		Trash    bool              `json:"trash"`
		Version  int               `json:"version"`
		Files    map[string]string `json:"files"`
		Remove   []string          `json:"remove_files"`
		Note     string            `json:"note"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", errors.New("argomenti non validi")
		}
	}
	done := func(err error, format string, args ...any) (string, error) {
		if err != nil {
			return "", err
		}
		return fmt.Sprintf(format, args...), nil
	}
	var b strings.Builder
	switch tool {
	case "list_agents":
		list, err := s.st.Groups()
		if err != nil {
			return "", err
		}
		cats, err := s.st.Categories()
		for _, g := range list {
			fmt.Fprintf(&b, "- %s (%d skill)", g.Name, g.Count)
			for _, c := range cats {
				if c.ID == g.CategoryID {
					fmt.Fprintf(&b, " in %s", c.Name)
				}
			}
			b.WriteString("\n")
		}
		if b.Len() == 0 {
			b.WriteString("Nessun agente.")
		}
		return b.String(), err
	case "create_agent":
		var cat store.Category
		name, err := cleanName(a.Agent)
		if err == nil && a.Category != "" {
			cat, err = s.category(a.Category)
		}
		var gid int64
		if err == nil {
			gid, err = s.st.CreateGroup(name)
		}
		if err == nil && cat.ID > 0 {
			err = s.st.SetGroupCategory(gid, cat.ID)
		}
		return done(err, "Agente «%s» creato.", name)
	case "set_agent_category":
		g, err := s.group(a.Agent)
		if err != nil {
			return "", err
		}
		var cat store.Category
		if a.Category != "" {
			if cat, err = s.category(a.Category); err != nil {
				return "", err
			}
		}
		return done(s.st.SetGroupCategory(g.ID, cat.ID), "Agente «%s» spostato.", g.Name)
	case "rename_agent":
		g, err := s.group(a.Agent)
		if err != nil {
			return "", err
		}
		name, err := cleanName(a.NewName)
		if err == nil {
			err = s.st.RenameGroup(g.ID, name)
		}
		return done(err, "Agente «%s» rinominato in «%s».", g.Name, name)
	case "delete_agent":
		g, err := s.group(a.Agent)
		if err == nil {
			err = s.st.DeleteGroup(g.ID)
		}
		return done(err, "Agente «%s» eliminato.", g.Name)
	case "list_categories":
		list, err := s.st.Categories()
		for _, c := range list {
			fmt.Fprintf(&b, "- %s (%d skill)\n", c.Name, c.Count)
		}
		if b.Len() == 0 {
			b.WriteString("Nessuna categoria.")
		}
		return b.String(), err
	case "create_category":
		name, err := cleanName(a.Category)
		if err == nil {
			err = s.st.CreateCategory(name)
		}
		return done(err, "Categoria «%s» creata.", name)
	case "delete_category":
		c, err := s.category(a.Category)
		if err == nil {
			err = s.st.DeleteCategory(c.ID)
		}
		return done(err, "Categoria «%s» eliminata.", c.Name)
	case "list_skills":
		f := store.Filter{Query: a.Query, Deleted: a.Trash}
		if a.Agent != "" {
			g, err := s.group(a.Agent)
			if err != nil {
				return "", err
			}
			f.Group = g.ID
		}
		if a.Category != "" {
			c, err := s.category(a.Category)
			if err != nil {
				return "", err
			}
			f.Category = c.ID
		}
		list, err := s.st.Skills(f)
		for _, k := range list {
			fmt.Fprintf(&b, "- %s / %s (v%d): %s", k.Group, k.Name, k.ActiveNumber, skill.Description(k.Preview))
			b.WriteString("\n")
		}
		if b.Len() == 0 {
			b.WriteString("Nessuna skill.")
		}
		return b.String(), err
	case "save_skill":
		return s.saveSkill(t, a.Agent, a.Name, a.Files, a.Remove, a.Note)
	case "empty_trash":
		n, err := s.purgeTrash()
		return done(err, "Cestino svuotato: %d skill eliminate.", n)
	case "read_skill", "list_versions", "activate_version", "copy_skill", "delete_skill", "restore_skill":
	default:
		return "", errUnknownTool
	}

	k, err := s.find(a.Agent, a.Name, tool == "restore_skill")
	if err != nil {
		return "", err
	}
	switch tool {
	case "copy_skill":
		g, err := s.group(a.ToAgent)
		if err == nil {
			_, err = s.st.Copy(k.ID, g.ID)
		}
		return done(err, "Skill «%s» copiata in %s.", k.Name, g.Name)
	case "delete_skill":
		return done(s.st.Delete(k.ID), "Skill «%s» spostata nel cestino.", k.Name)
	case "restore_skill":
		return done(s.st.Restore(k.ID), "Skill «%s» recuperata.", k.Name)
	}

	vs, err := s.st.Versions(k.ID)
	if err != nil {
		return "", err
	}
	if tool == "list_versions" {
		for _, v := range vs {
			mark := ""
			if v.ID == k.ActiveID {
				mark = " [attiva]"
			}
			fmt.Fprintf(&b, "v%d%s · %s · %s · %s\n", v.Number, mark, v.CreatedAt.Local().Format("02/01/2006 15:04"), v.Source, v.Note)
		}
		return b.String(), nil
	}
	vid := k.ActiveID
	if a.Version > 0 || tool == "activate_version" {
		i := slices.IndexFunc(vs, func(v store.Version) bool { return v.Number == a.Version })
		if i < 0 {
			return "", fmt.Errorf("versione %d inesistente", a.Version)
		}
		vid = vs[i].ID
	}
	if tool == "activate_version" {
		return done(s.st.Activate(k.ID, vid), "Ora «%s» usa la v%d.", k.Name, a.Version)
	}
	files, err := s.st.Files(k.ID, vid)
	if err != nil {
		return "", err
	}
	for _, p := range skill.Paths(files) {
		if !skill.IsText(files[p]) {
			fmt.Fprintf(&b, "=== %s (binario, %d byte, non mostrato) ===\n", p, len(files[p]))
			continue
		}
		fmt.Fprintf(&b, "=== %s ===\n%s\n", p, files[p])
	}
	return b.String(), nil
}

func (s *Server) saveSkill(t store.Token, agent, rawName string, changed map[string]string, remove []string, note string) (string, error) {
	g, err := s.group(agent)
	if err != nil {
		return "", err
	}
	name, err := cleanName(rawName)
	if err != nil {
		return "", err
	}
	if len(changed) == 0 && len(remove) == 0 {
		return "", errors.New("nessun file indicato")
	}
	if note = strings.TrimSpace(note); note == "" {
		note = "modificato dall'agente"
	}
	source := "mcp: " + t.Name
	k, err := s.find(g.Name, name, false)
	isNew := err != nil
	files := store.Files{}
	if !isNew {
		if files, err = s.st.Files(k.ID, k.ActiveID); err != nil {
			return "", err
		}
	}
	old := maps.Clone(files)
	for _, p := range remove {
		if _, ok := files[p]; !ok {
			return "", fmt.Errorf("file «%s» inesistente", p)
		}
		delete(files, p)
	}
	for p, c := range changed {
		files[p] = []byte(c)
	}
	if err := skill.Validate(files); err != nil {
		return "", err
	}
	if isNew && skill.Slug(name) != name {
		return "", fmt.Errorf("nome non valido per Hermes: usa «%s»", skill.Slug(name))
	}
	warn := ""
	if w := skill.Warnings(cmp.Or(k.Name, name), files); len(w) > 0 {
		warn = "\nDa controllare:\n- " + strings.Join(w, "\n- ")
	}
	if isNew {
		if _, err := s.st.CreateSkill(g.ID, name, note, source, files); err != nil {
			return "", err
		}
		return fmt.Sprintf("Skill «%s» creata in %s (v1).", name, g.Name) + warn, nil
	}
	if skill.Same(old, files) {
		return "", store.ErrUnchanged
	}
	if _, err := s.st.AddVersion(k.ID, note, source, files); err != nil {
		return "", err
	}
	vs, err := s.st.Versions(k.ID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Nuova versione di «%s» salvata (v%d).", k.Name, vs[0].Number) + warn, nil
}
