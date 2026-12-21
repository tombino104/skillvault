package web

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/tombino104/skillvault/internal/skill"
	"github.com/tombino104/skillvault/internal/store"
)

// Server MCP (Model Context Protocol) su HTTP: un token per agente, valido per un solo gruppo.
// Gli agenti possono leggere, cercare e salvare nuove versioni; non possono cancellare né
// toccare altri gruppi.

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
			"instructions":    fmt.Sprintf("Magazzino delle skill dell'agente «%s». Ogni salvataggio crea una nuova versione: le precedenti restano.", t.Group),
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

var mcpTools = []map[string]any{
	{"name": "list_skills", "description": "Elenca le skill del gruppo, con descrizione e numero di versione. Con query filtra per nome o contenuto.",
		"inputSchema": obj(map[string]any{"query": str("testo da cercare (facoltativo)")})},
	{"name": "read_skill", "description": "Legge i file di una skill (versione attiva, o la versione indicata).",
		"inputSchema": obj(map[string]any{"name": str("nome della skill"), "version": map[string]any{"type": "integer", "description": "numero di versione (facoltativo)"}}, "name")},
	{"name": "list_versions", "description": "Elenca la cronologia di una skill.",
		"inputSchema": obj(map[string]any{"name": str("nome della skill")}, "name")},
	{"name": "save_skill", "description": "Crea la skill o ne salva una nuova versione (le precedenti restano). I file indicati sostituiscono quelli omonimi, gli altri restano; SKILL.md è obbligatorio per una skill nuova.",
		"inputSchema": obj(map[string]any{
			"name":  str("nome della skill"),
			"files": map[string]any{"type": "object", "description": "percorso relativo → contenuto testuale", "additionalProperties": map[string]any{"type": "string"}},
			"note":  str("che cosa è cambiato (facoltativo)"),
		}, "name", "files")},
}

func (s *Server) find(t store.Token, name string) (store.Skill, error) {
	list, err := s.st.Skills(store.Filter{Group: t.GroupID})
	if err != nil {
		return store.Skill{}, err
	}
	for _, k := range list {
		if strings.EqualFold(k.Name, name) {
			return k, nil
		}
	}
	return store.Skill{}, fmt.Errorf("skill «%s» non trovata nel gruppo %s", name, t.Group)
}

func (s *Server) callTool(t store.Token, tool string, raw json.RawMessage) (string, error) {
	var a struct {
		Name    string            `json:"name"`
		Query   string            `json:"query"`
		Version int               `json:"version"`
		Files   map[string]string `json:"files"`
		Note    string            `json:"note"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", errors.New("argomenti non validi")
		}
	}
	switch tool {
	case "list_skills":
		list, err := s.st.Skills(store.Filter{Group: t.GroupID, Query: a.Query})
		if err != nil {
			return "", err
		}
		var b strings.Builder
		for _, k := range list {
			fmt.Fprintf(&b, "- %s (v%d): %s\n", k.Name, k.ActiveNumber, skill.Description(k.Preview))
		}
		if b.Len() == 0 {
			return "Nessuna skill.", nil
		}
		return b.String(), nil
	case "read_skill", "list_versions":
		k, err := s.find(t, a.Name)
		if err != nil {
			return "", err
		}
		vs, err := s.st.Versions(k.ID)
		if err != nil {
			return "", err
		}
		if tool == "list_versions" {
			var b strings.Builder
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
		if a.Version > 0 {
			vid = 0
			for _, v := range vs {
				if v.Number == a.Version {
					vid = v.ID
				}
			}
			if vid == 0 {
				return "", fmt.Errorf("versione %d inesistente", a.Version)
			}
		}
		files, err := s.st.Files(k.ID, vid)
		if err != nil {
			return "", err
		}
		var b strings.Builder
		for _, p := range skill.Paths(files) {
			if !skill.IsText(files[p]) {
				fmt.Fprintf(&b, "=== %s (binario, %d byte, non mostrato) ===\n", p, len(files[p]))
				continue
			}
			fmt.Fprintf(&b, "=== %s ===\n%s\n", p, files[p])
		}
		return b.String(), nil
	case "save_skill":
		name, err := cleanName(a.Name)
		if err != nil {
			return "", err
		}
		if len(a.Files) == 0 {
			return "", errors.New("nessun file indicato")
		}
		note := strings.TrimSpace(a.Note)
		if note == "" {
			note = "modificato dall'agente"
		}
		source := "mcp: " + t.Name
		k, err := s.find(t, name)
		if err != nil { // nuova skill
			files := store.Files{}
			for p, c := range a.Files {
				files[p] = []byte(c)
			}
			if err := skill.Validate(files); err != nil {
				return "", err
			}
			if _, err := s.st.CreateSkill(t.GroupID, name, note, source, files); err != nil {
				return "", err
			}
			return fmt.Sprintf("Skill «%s» creata (v1).", name), nil
		}
		vs, err := s.st.Versions(k.ID)
		if err != nil {
			return "", err
		}
		i := slices.IndexFunc(vs, func(v store.Version) bool { return v.ID == k.ActiveID })
		files, err := s.st.Files(k.ID, vs[i].ID)
		if err != nil {
			return "", err
		}
		old := store.Files{}
		for p, c := range files {
			old[p] = c
		}
		for p, c := range a.Files {
			files[p] = []byte(c)
		}
		if err := skill.Validate(files); err != nil {
			return "", err
		}
		if skill.Same(old, files) {
			return "", store.ErrUnchanged
		}
		if _, err := s.st.AddVersion(k.ID, note, source, files); err != nil {
			return "", err
		}
		return fmt.Sprintf("Nuova versione di «%s» salvata (v%d).", k.Name, vs[0].Number+1), nil
	}
	return "", errUnknownTool
}
