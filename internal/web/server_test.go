package web

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/tombino104/skillvault/internal/skill"
	"github.com/tombino104/skillvault/internal/store"
)

func setup(t *testing.T) (*store.Store, *httptest.Server, *http.Client, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetSetting("backup_every", "0") // niente backup automatici in sottofondo
	h, err := New(st, Options{User: "admin", Password: "password-di-prova", BackupDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	res, err := c.PostForm(srv.URL+"/login", url.Values{"user": {"admin"}, "password": {"password-di-prova"}})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	m := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindSubmatch(body)
	if m == nil {
		t.Fatalf("login fallito: %s", body)
	}
	return st, srv, c, string(m[1])
}

func post(t *testing.T, c *http.Client, u string, v url.Values) (int, string) {
	t.Helper()
	res, err := c.PostForm(u, v)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestFlow(t *testing.T) {
	st, srv, c, csrf := setup(t)
	v := func(kv ...string) url.Values {
		out := url.Values{"csrf": {csrf}}
		for i := 0; i < len(kv); i += 2 {
			out.Add(kv[i], kv[i+1])
		}
		return out
	}
	for _, g := range []string{"uno", "due"} {
		if code, b := post(t, c, srv.URL+"/groups", v("name", g)); code != 200 {
			t.Fatal(code, b)
		}
	}
	groups, _ := st.Groups() // due, uno
	two, one := groups[0].ID, groups[1].ID
	if code, b := post(t, c, srv.URL+"/skills", v("name", "demo", "group", itoa(one))); code != 200 {
		t.Fatal(code, b)
	}
	list, _ := st.Skills(store.Filter{})
	k := list[0]
	base := srv.URL + "/skills/" + itoa(k.ID)

	// Modificare crea v2 e lascia v1 intatta.
	code, b := post(t, c, base+"/save", v("base", itoa(k.ActiveID), "path", "SKILL.md", "content", "\nnuovo <script>x</script>\r\n"))
	if code != 200 || strings.Contains(b, "<script>x") {
		t.Fatal("save/escape", code)
	}
	versions, _ := st.Versions(k.ID)
	if len(versions) != 2 {
		t.Fatal("attese 2 versioni, sono", len(versions))
	}
	old, _ := st.Files(k.ID, versions[1].ID)
	cur, _ := st.Files(k.ID, versions[0].ID)
	if !strings.Contains(string(old["SKILL.md"]), "name: demo") || string(cur["SKILL.md"]) != "\nnuovo <script>x</script>\n" {
		t.Fatalf("contenuti errati: %q %q", old["SKILL.md"], cur["SKILL.md"])
	}
	if code, _ := post(t, c, base+"/save", v("base", itoa(versions[0].ID), "path", "SKILL.md", "content", string(cur["SKILL.md"]))); code != 409 {
		t.Fatal("salvataggio senza modifiche:", code)
	}
	if code, _ := post(t, c, base+"/save", v("base", itoa(versions[0].ID), "path", "../x", "content", "a")); code != 400 {
		t.Fatal("percorso pericoloso accettato:", code)
	}
	if code, _ := post(t, c, base+"/activate", v("version", itoa(versions[1].ID))); code != 200 {
		t.Fatal("activate", code)
	}
	if code, _ := post(t, c, base+"/copy", v("group", itoa(two))); code != 200 {
		t.Fatal("copy", code)
	}
	if code, _ := post(t, c, base+"/copy", v("group", itoa(two))); code != 409 {
		t.Fatal("doppia copia:", code)
	}
	if code, b := post(t, c, srv.URL+"/categories", v("name", "lavoro")); code != 200 {
		t.Fatal(code, b)
	}
	cats, _ := st.Categories()
	if code, _ := post(t, c, srv.URL+"/groups/"+itoa(k.GroupID)+"/category", v("category", itoa(cats[0].ID))); code != 200 {
		t.Fatal("categorie", code)
	}

	for _, u := range []string{"/?q=DEMO", "/?c=" + itoa(cats[0].ID),
		"/?s=" + itoa(k.ID) + "&diff=" + itoa(versions[0].ID)} {
		res, err := c.Get(srv.URL + u)
		if err != nil || res.StatusCode != 200 {
			t.Fatal(u, err, res.StatusCode)
		}
		if b, _ := io.ReadAll(res.Body); !strings.Contains(string(b), "<strong>demo</strong>") || !strings.Contains(string(b), "</html>") {
			t.Fatal("pagina incompleta", u)
		}
	}

	res, _ := c.Get(base + "/export")
	data, _ := io.ReadAll(res.Body)
	files, err := skill.Unzip(data)
	if err != nil || !bytes.Equal(files["SKILL.md"], old["SKILL.md"]) {
		t.Fatal("export/import", err)
	}

	// Importare un .md su una skill esistente aggiunge una versione.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("csrf", csrf)
	mw.WriteField("group", itoa(one))
	f, _ := mw.CreateFormFile("file", "x.md")
	io.WriteString(f, "---\nname: demo\n---\nimportata\n")
	mw.Close()
	res, _ = c.Post(srv.URL+"/import", mw.FormDataContentType(), &buf)
	if versions, _ = st.Versions(k.ID); res.StatusCode != 200 || len(versions) != 3 {
		t.Fatal("import", res.StatusCode, len(versions))
	}

	post(t, c, base+"/delete", v())
	if l, _ := st.Skills(store.Filter{Group: one}); len(l) != 0 {
		t.Fatal("non cancellata")
	}
	if code, _ := post(t, c, srv.URL+"/groups/"+itoa(one)+"/delete", v()); code != 409 {
		t.Fatal("gruppo con skill nel cestino:", code)
	}
	if code, _ := post(t, c, base+"/restore", v()); code != 200 {
		t.Fatal("restore", code)
	}
}

func TestSecurity(t *testing.T) {
	_, srv, c, csrf := setup(t)
	if code, _ := post(t, c, srv.URL+"/groups", url.Values{"name": {"x"}}); code != 403 {
		t.Fatal("senza CSRF:", code)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/groups", strings.NewReader("csrf="+csrf+"&name=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if res, _ := c.Do(req); res.StatusCode != 403 {
		t.Fatal("cross-site:", res.StatusCode)
	}
	anon := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if res, _ := anon.Get(srv.URL + "/"); res.StatusCode != http.StatusSeeOther {
		t.Fatal("pagina senza login:", res.StatusCode)
	}
	for i := 0; i < maxFails; i++ {
		post(t, anon, srv.URL+"/login", url.Values{"user": {"admin"}, "password": {"sbagliata"}})
	}
	if code, _ := post(t, anon, srv.URL+"/login", url.Values{"user": {"admin"}, "password": {"password-di-prova"}}); code != 429 {
		t.Fatal("blocco tentativi:", code)
	}
}

func TestUnzipRejectsTraversal(t *testing.T) {
	for _, name := range []string{"../SKILL.md", "/SKILL.md", "a/../../b"} {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		f, _ := w.Create(name)
		f.Write([]byte("x"))
		w.Close()
		if _, err := skill.Unzip(b.Bytes()); err == nil {
			t.Error("accettato", name)
		}
	}
}

func itoa(n int64) string { return strings.TrimPrefix(skillURL(n), "/?s=") }

func TestAccount(t *testing.T) {
	st, srv, c, csrf := setup(t)
	form := func(kv ...string) url.Values {
		out := url.Values{"csrf": {csrf}}
		for i := 0; i < len(kv); i += 2 {
			out.Set(kv[i], kv[i+1])
		}
		return out
	}
	acct := srv.URL + "/account"
	if code, _ := post(t, c, acct, form("name", "lorenzo", "current", "sbagliata")); code != 400 {
		t.Fatal("password attuale errata accettata:", code)
	}
	if code, _ := post(t, c, acct, form("name", "lorenzo", "current", "password-di-prova", "new", "corta", "confirm", "corta")); code != 400 {
		t.Fatal("password corta accettata:", code)
	}
	if code, _ := post(t, c, acct, form("name", "lorenzo", "current", "password-di-prova", "new", "nuova-password", "confirm", "diversa")); code != 400 {
		t.Fatal("conferma diversa accettata:", code)
	}
	if code, _ := post(t, c, acct, form("name", "lorenzo", "current", "password-di-prova", "new", "nuova-password", "confirm", "nuova-password")); code != 200 {
		t.Fatal("cambio non riuscito:", code)
	}
	// La sessione che ha fatto il cambio resta aperta.
	if res, _ := c.Get(srv.URL + "/"); res.StatusCode != 200 {
		t.Fatal("sessione chiusa dopo il cambio:", res.StatusCode)
	}
	fresh := func(user, pass string) int {
		jar, _ := cookiejar.New(nil)
		code, _ := post(t, &http.Client{Jar: jar}, srv.URL+"/login", url.Values{"user": {user}, "password": {pass}})
		return code
	}
	if fresh("admin", "nuova-password") != 401 || fresh("lorenzo", "password-di-prova") != 401 {
		t.Fatal("vecchie credenziali ancora valide")
	}
	if fresh("lorenzo", "nuova-password") != 200 {
		t.Fatal("nuove credenziali non valide")
	}
	// Solo il nome: la password resta.
	if code, _ := post(t, c, acct, form("name", "capo", "current", "nuova-password")); code != 200 {
		t.Fatal("cambio del solo nome:", code)
	}
	if fresh("capo", "nuova-password") != 200 {
		t.Fatal("nome non cambiato")
	}
	// Al riavvio l'account resta quello nel database; con reset torna quello delle variabili.
	if h, err := New(st, Options{User: "admin", Password: "altra-password-1"}); err != nil || h == nil {
		t.Fatal(err)
	}
	if acc, _, _ := st.Account(); acc.Name != "capo" {
		t.Fatal("account sovrascritto senza reset:", acc.Name)
	}
	if _, err := New(st, Options{User: "admin", Password: "altra-password-1", ResetAccount: true}); err != nil {
		t.Fatal(err)
	}
	if acc, _, _ := st.Account(); acc.Name != "admin" {
		t.Fatal("reset non applicato:", acc.Name)
	}
}

func TestCopiesBulkAndRevert(t *testing.T) {
	st, srv, c, csrf := setup(t)
	form := func(kv ...string) url.Values {
		out := url.Values{"csrf": {csrf}}
		for i := 0; i < len(kv); i += 2 {
			out.Add(kv[i], kv[i+1])
		}
		return out
	}
	for _, g := range []string{"uno", "due", "tre"} {
		post(t, c, srv.URL+"/groups", form("name", g))
	}
	groups, _ := st.Groups() // due, tre, uno
	two, three, one := groups[0].ID, groups[1].ID, groups[2].ID
	post(t, c, srv.URL+"/skills", form("name", "a", "group", itoa(one)))
	post(t, c, srv.URL+"/skills", form("name", "b", "group", itoa(one)))
	list, _ := st.Skills(store.Filter{Group: one})
	a, b := list[0], list[1]

	// Copia di più skill in più gruppi, con una già presente che viene saltata.
	post(t, c, srv.URL+"/skills/"+itoa(a.ID)+"/copy", form("group", itoa(two)))
	code, body := post(t, c, srv.URL+"/bulk", form("op", "copy", "id", itoa(a.ID), "id", itoa(b.ID), "group", itoa(two), "group", itoa(three), "back", "/?g="+itoa(one)))
	if code != 200 || !strings.Contains(body, "Fatto: 3") || !strings.Contains(body, "Saltate 1") {
		t.Fatalf("bulk copy: %d", code)
	}
	if l, _ := st.Skills(store.Filter{}); len(l) != 6 {
		t.Fatal("attese 6 skill, sono", len(l))
	}
	// L'elenco segnala le altre copie.
	if l, _ := st.Skills(store.Filter{Group: one}); !strings.Contains(l[0].Also, "due") || !strings.Contains(l[0].Also, "tre") {
		t.Fatalf("also: %q", l[0].Also)
	}
	if code, _ := post(t, c, srv.URL+"/bulk", form("op", "copy", "id", itoa(a.ID))); code != 400 {
		t.Fatal("copia senza gruppo:", code)
	}
	if code, _ := post(t, c, srv.URL+"/bulk", form("op", "boh", "id", itoa(a.ID))); code != 400 {
		t.Fatal("azione sconosciuta:", code)
	}

	// Copie che divergono: confronto, porta qui, invia là.
	sibs, _ := st.Siblings(a.ID)
	if len(sibs) != 2 {
		t.Fatal("fratelli:", len(sibs))
	}
	copyTwo := sibs[0]
	v, _ := st.Versions(copyTwo.ID)
	post(t, c, srv.URL+"/skills/"+itoa(copyTwo.ID)+"/save", form("base", itoa(v[0].ID), "path", "SKILL.md", "content", "diversa\n"))
	res, _ := c.Get(srv.URL + "/?s=" + itoa(a.ID) + "&cmp=" + itoa(copyTwo.ID))
	page, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(page), "Differenze tra due") || !strings.Contains(string(page), "diversa") || !strings.Contains(string(page), "Porta qui") {
		t.Fatal("confronto tra copie non mostrato")
	}
	if code, _ := post(t, c, srv.URL+"/skills/"+itoa(a.ID)+"/pull", form("from", itoa(copyTwo.ID))); code != 200 {
		t.Fatal("pull", code)
	}
	if code, _ := post(t, c, srv.URL+"/skills/"+itoa(a.ID)+"/pull", form("from", itoa(copyTwo.ID))); code != 409 {
		t.Fatal("pull identico:", code)
	}
	if code, _ := post(t, c, srv.URL+"/skills/"+itoa(a.ID)+"/pull", form("from", itoa(b.ID))); code != 404 {
		t.Fatal("pull da skill con altro nome:", code)
	}

	// Ripristino come nuova versione.
	versions, _ := st.Versions(a.ID) // v2 (presa da due), v1
	if code, _ := post(t, c, srv.URL+"/skills/"+itoa(a.ID)+"/revert", form("version", itoa(versions[1].ID))); code != 200 {
		t.Fatal("revert", code)
	}
	versions, _ = st.Versions(a.ID)
	if len(versions) != 3 || !strings.Contains(versions[0].Note, "ripristinata da v1") {
		t.Fatalf("versioni dopo revert: %d", len(versions))
	}
	if code, _ := post(t, c, srv.URL+"/skills/"+itoa(a.ID)+"/revert", form("version", itoa(versions[0].ID))); code != 409 {
		t.Fatal("revert della versione già attiva:", code)
	}

	// Cestino con annulla, e ricerca rapida.
	_, body = post(t, c, srv.URL+"/skills/"+itoa(b.ID)+"/delete", form())
	if !strings.Contains(body, "Annulla") {
		t.Fatal("manca il pulsante annulla")
	}
	res, _ = c.Get(srv.URL + "/palette.json")
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.Contains(string(data), `"L":"a"`) || !strings.Contains(string(data), `"agente"`) {
		t.Fatalf("palette: %s", data)
	}
	if res, _ := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Get(srv.URL + "/palette.json"); res.StatusCode != http.StatusSeeOther {
		t.Fatal("palette senza accesso:", res.StatusCode)
	}
}

func TestMCP(t *testing.T) {
	st, srv, c, csrf := setup(t)
	post(t, c, srv.URL+"/groups", url.Values{"csrf": {csrf}, "name": {"uno"}})
	post(t, c, srv.URL+"/groups", url.Values{"csrf": {csrf}, "name": {"due"}})
	_, body := post(t, c, srv.URL+"/tokens", url.Values{"csrf": {csrf}, "name": {"agente"}})
	m := regexp.MustCompile(`value="(sv_[^"]+)"`).FindSubmatch([]byte(body))
	if m == nil {
		t.Fatalf("token non mostrato: %s", body)
	}
	tok := string(m[1])
	if res, _ := c.Get(srv.URL + "/account"); strings.Contains(func() string { b, _ := io.ReadAll(res.Body); return string(b) }(), tok) {
		t.Fatal("il token deve comparire una sola volta")
	}
	call := func(token, method string, params any) (int, string) {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req, _ := http.NewRequest("POST", srv.URL+"/mcp", strings.NewReader(string(b)))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		r, err := http.DefaultClient.Do(req) // senza cookie: conta solo il token
		if err != nil {
			t.Fatal(err)
		}
		out, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(out)
	}
	tool := func(name string, args any) string {
		_, out := call(tok, "tools/call", map[string]any{"name": name, "arguments": args})
		return out
	}
	if code, _ := call("", "tools/list", nil); code != 401 {
		t.Fatal("senza token:", code)
	}
	if code, _ := call("sv_sbagliato", "tools/list", nil); code != 401 {
		t.Fatal("token errato:", code)
	}
	if _, out := call(tok, "tools/list", nil); !strings.Contains(out, "save_skill") {
		t.Fatal(out)
	}
	md := "---\nname: x\ndescription: prova\n---\ncorpo\n"
	ok := func(name string, args map[string]any, want ...string) {
		t.Helper()
		out := tool(name, args)
		if strings.Contains(out, `"isError":true`) {
			t.Fatal(name, out)
		}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Fatal(name, "manca", w, out)
			}
		}
	}
	ko := func(name string, args map[string]any) {
		t.Helper()
		if out := tool(name, args); !strings.Contains(out, `"isError":true`) {
			t.Fatal(name, "doveva fallire:", out)
		}
	}
	x := func(extra ...any) map[string]any {
		m := map[string]any{"agent": "uno", "name": "x"}
		for i := 0; i+1 < len(extra); i += 2 {
			m[extra[i].(string)] = extra[i+1]
		}
		return m
	}
	files := func(p, c string) map[string]string { return map[string]string{p: c} }
	ok("list_agents", map[string]any{}, "uno", "due")
	ok("create_agent", map[string]any{"agent": "tre"})
	ok("rename_agent", map[string]any{"agent": "tre", "new_name": "quattro"})
	ok("save_skill", x("files", files("SKILL.md", md)), "creata")
	ko("save_skill", x("files", files("SKILL.md", md)))
	ok("save_skill", x("files", files("extra.md", "altro"), "note", "aggiunto"), "v2")
	ko("save_skill", x("files", files("../fuga", "no")))
	ko("save_skill", x("agent", "nessuno", "files", files("SKILL.md", md)))
	ok("read_skill", x(), "extra.md", "corpo")
	ok("list_versions", x(), "aggiunto", "mcp: agente")
	ok("activate_version", x("version", 1))
	ko("activate_version", x("version", 9))
	ok("save_skill", x("files", files("b.md", "b")), "v3") // numero dopo il ripristino della v1
	ok("save_skill", x("remove_files", []string{"b.md"}), "v4")
	ko("save_skill", x("remove_files", []string{"SKILL.md"}))
	ok("create_category", map[string]any{"category": "lavoro"})
	ok("set_agent_category", map[string]any{"agent": "uno", "category": "Lavoro"})
	ok("list_agents", map[string]any{}, "in lavoro")
	ok("list_skills", map[string]any{"category": "lavoro"}, "uno / x", "prova")
	ok("copy_skill", x("to_agent", "quattro"))
	ko("delete_agent", map[string]any{"agent": "quattro"})
	ok("delete_skill", x())
	ko("read_skill", x())
	ok("list_skills", map[string]any{"trash": true}, "uno / x")
	ok("restore_skill", x())
	ok("read_skill", x(), "corpo")
	ok("delete_category", map[string]any{"category": "lavoro"})
	ok("delete_agent", map[string]any{"agent": "due"})
	// Revoca.
	toks, _ := st.Tokens()
	post(t, c, srv.URL+"/tokens/"+itoa(toks[0].ID)+"/delete", url.Values{"csrf": {csrf}})
	if code, _ := call(tok, "tools/list", nil); code != 401 {
		t.Fatal("token revocato ancora valido:", code)
	}
}

func TestGraph(t *testing.T) {
	st, srv, c, _ := setup(t)
	g, _ := st.CreateGroup("uno")
	two, _ := st.CreateGroup("due")
	st.CreateCategory("lavoro")
	cats, _ := st.Categories()
	st.SetGroupCategory(g, cats[0].ID)
	md := store.Files{"SKILL.md": []byte("x")}
	a, _ := st.CreateSkill(g, "alfa", "n", "manuale", md)
	st.CreateSkill(two, "beta", "n", "manuale", md)
	get := func(u string) string {
		res, err := c.Get(srv.URL + u)
		if err != nil || res.StatusCode != 200 {
			t.Fatal(u, err)
		}
		b, _ := io.ReadAll(res.Body)
		if !strings.Contains(string(b), "</html>") {
			t.Fatal("pagina incompleta", u)
		}
		return string(b)
	}
	if b := get("/?view=graph"); !strings.Contains(b, ">alfa</text>") || !strings.Contains(b, ">beta</text>") || !strings.Contains(b, `href="/?s=`+itoa(a)+`"`) {
		t.Fatal("grafo completo")
	}
	for _, u := range []string{"/?view=graph&c=" + itoa(cats[0].ID), "/?view=graph&g=" + itoa(g)} {
		if b := get(u); !strings.Contains(b, ">alfa</text>") || strings.Contains(b, ">beta</text>") {
			t.Fatal("filtro del grafo", u)
		}
	}
}

func TestEmptyTrash(t *testing.T) {
	st, srv, c, csrf := setup(t)
	g, _ := st.CreateGroup("uno")
	md := store.Files{"SKILL.md": []byte("---\nname: a\ndescription: d\n---\n")}
	keep, _ := st.CreateSkill(g, "resta", "n", "manuale", md)
	gone, _ := st.CreateSkill(g, "via", "n", "manuale", md)
	st.Delete(gone)
	if err := st.DeleteGroup(g); err != store.ErrNotEmpty {
		t.Fatal(err)
	}
	code, b := post(t, c, srv.URL+"/trash/empty", url.Values{"csrf": {csrf}})
	if code != 200 || !strings.Contains(b, "Cestino svuotato") {
		t.Fatal(code, b)
	}
	if l, _ := st.Skills(store.Filter{Deleted: true}); len(l) != 0 {
		t.Fatal("cestino non vuoto:", l)
	}
	if l, _ := st.Skills(store.Filter{Group: g}); len(l) != 1 || l[0].Name != "resta" {
		t.Fatal(l)
	}
	st.Delete(keep)
	st.EmptyTrash()
	if err := st.DeleteGroup(g); err != nil {
		t.Fatal("l'agente ora si elimina:", err)
	}
	res, _ := c.Get(srv.URL + "/account")
	if p, _ := io.ReadAll(res.Body); !strings.Contains(string(p), "-sicurezza.db") {
		t.Fatal("manca il backup di sicurezza")
	}
}

func TestSplitAndBackup(t *testing.T) {
	st, srv, c, csrf := setup(t)
	g, _ := st.CreateGroup("researcher")
	st.CreateSkill(g, "researcher", "n", "manuale", store.Files{
		"SKILL.md":       []byte("---\nname: researcher\ndescription: indice\n---\n| `web.md` | ricerca-web.md, web.md |\n"),
		"web.md":         []byte("---\nname: web\ndescription: cerca\n---\nvedi ricerca-web.md\n"),
		"ricerca-web.md": []byte("---\nname: ricerca-web\ndescription: metodo\n---\ntesto raro zafferano\n"),
	})
	read := func(name string) string {
		list, _ := st.Skills(store.Filter{Group: g})
		for _, k := range list {
			if k.Name == name {
				f, _ := st.Files(k.ID, k.ActiveID)
				return string(f["SKILL.md"])
			}
		}
		return ""
	}
	form := url.Values{"csrf": {csrf}}
	if code, b := post(t, c, srv.URL+"/fix", form); code != 200 || !strings.Contains(b, "Sistemate 1") {
		t.Fatal(code, b)
	}
	if l, _ := st.Skills(store.Filter{Group: g}); len(l) != 3 {
		t.Fatal("attese 3 skill:", l)
	}
	if s := read("indice"); !strings.Contains(s, "name: indice") || !strings.Contains(s, "| `web` | ricerca-web, web |") {
		t.Fatal(s)
	}
	if s := read("web"); !strings.Contains(s, "vedi ricerca-web\n") {
		t.Fatal(s)
	}
	res, _ := c.Get(srv.URL + "/?q=zafferano+testo")
	if b, _ := io.ReadAll(res.Body); !strings.Contains(string(b), "SKILL.md: testo raro zafferano") {
		t.Fatal("ricerca nel contenuto")
	}
	// Il backup di sicurezza fatto prima riporta alla skill unica.
	res, _ = c.Get(srv.URL + "/account")
	b, _ := io.ReadAll(res.Body)
	m := regexp.MustCompile(`/backups/(skillvault-[0-9-]+-sicurezza\.db)/restore`).FindSubmatch(b)
	if m == nil {
		t.Fatal("backup non elencato")
	}
	if res, _ := c.Get(srv.URL + "/backups/" + string(m[1])); res.StatusCode != 200 {
		t.Fatal("scarico", res.StatusCode)
	}
	if code, body := post(t, c, srv.URL+"/backups/"+string(m[1])+"/restore", form); code != 200 {
		t.Fatal(code, body)
	}
	if l, _ := st.Skills(store.Filter{Group: g}); len(l) != 1 || l[0].Name != "researcher" {
		t.Fatal("ripristino:", l)
	}
	if code, _ := post(t, c, srv.URL+"/backups/..%2Fskillvault.db/restore", form); code == 200 {
		t.Fatal("percorso accettato")
	}
}

func TestAssetsVersioned(t *testing.T) {
	_, srv, c, _ := setup(t)
	res, _ := c.Get(srv.URL + "/")
	page, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(page), "/static/app.css?v="+version) {
		t.Fatal("CSS senza versione")
	}
	res, _ = c.Get(srv.URL + asset("app.css"))
	if !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Fatal(res.Header.Get("Cache-Control"))
	}
}

func TestCategoryMigration(t *testing.T) {
	p := t.TempDir() + "/old.db"
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	// Schema di prima: gli agenti senza categoria, le etichette sulle skill.
	for _, q := range []string{
		`CREATE TABLE groups(id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE)`,
		`CREATE TABLE categories(id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE)`,
		`CREATE TABLE skills(id INTEGER PRIMARY KEY, group_id INTEGER, name TEXT, active_version_id INTEGER, deleted_at TEXT)`,
		`CREATE TABLE skill_categories(skill_id INTEGER, category_id INTEGER)`,
		`INSERT INTO groups VALUES(1,'a'),(2,'vuoto')`,
		`INSERT INTO categories VALUES(5,'comuni')`,
		`INSERT INTO skills VALUES(1,1,'s',1,NULL)`,
		`INSERT INTO skill_categories VALUES(1,5)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	for range 2 { // la seconda apertura non deve rifare nulla
		st, err := store.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		g, err := st.Groups()
		if err != nil || len(g) != 2 || g[0].CategoryID != 5 || g[1].CategoryID != 0 {
			t.Fatal(g, err)
		}
		st.Close()
	}
}

func TestTrack(t *testing.T) {
	for _, c := range []struct{ active, latest, n, on int }{{1, 1, 1, 0}, {5, 7, 7, 4}, {30, 30, 24, 23}, {28, 30, 24, 21}, {2, 30, 24, 0}} {
		got := track(c.active, c.latest)
		if len(got) != c.n || !got[c.on] {
			t.Errorf("track(%d, %d) = %v", c.active, c.latest, got)
		}
	}
}
