package web

import (
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/tombino104/skillvault/internal/store"
)

func TestHermes(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.SetSetting("backup_every", "0")
	root := t.TempDir()
	h, err := New(st, Options{User: "admin", Password: "password-di-prova", BackupDir: t.TempDir(), HermesDir: root, HermesPath: "/opt/data/skillvault"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer func() { srv.Close(); st.Close() }()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	_, body := post(t, c, srv.URL+"/login", url.Values{"user": {"admin"}, "password": {"password-di-prova"}})
	field := func(name, b string) string {
		m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(b)
		if m == nil {
			t.Fatalf("manca %s", name)
		}
		return m[1]
	}
	csrf := field("csrf", body)
	get := func(u string) string {
		res, err := c.Get(srv.URL + u)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		return html.UnescapeString(string(b))
	}
	do := func(want int, u string, kv ...string) string {
		t.Helper()
		v := url.Values{"csrf": {csrf}}
		for i := 0; i < len(kv); i += 2 {
			v.Add(kv[i], kv[i+1])
		}
		code, b := post(t, c, srv.URL+u, v)
		if code != want {
			t.Fatalf("%s: %d invece di %d\n%s", u, code, want, b)
		}
		return b
	}
	disk := func(p string) string { b, _ := os.ReadFile(filepath.Join(root, p)); return string(b) }

	gid, _ := st.CreateGroup("Il Designer")
	g := "/groups/" + itoa(gid)
	sid, _ := st.CreateSkill(gid, "grafica", "", "", store.Files{"SKILL.md": []byte("uno")})
	page := "/?g=" + itoa(gid) + "&view=hermes"

	// Spento finché non lo si accende.
	if strings.Contains(get(page), "Pubblica su Hermes") {
		t.Fatal("visibile da spento")
	}
	do(400, g+"/link", "dir", "designer")
	do(200, "/hermes", "on", "1")
	if b := get(page); field("dir", b) != "il-designer" {
		t.Fatal("proposta del profilo errata")
	}
	do(400, g+"/link", "dir", "../fuori")
	do(200, g+"/link", "dir", "designer")
	if info, err := os.Stat(filepath.Join(root, "designer")); err != nil || !info.IsDir() {
		t.Fatal("cartella non creata")
	}
	other, _ := st.CreateGroup("altro")
	do(400, "/groups/"+itoa(other)+"/link", "dir", "designer")

	b := get(page)
	const command = `hermes -p designer config set skills.external_dirs '["/app/umbrel-context/skills", "/opt/data/skillvault/designer"]'`
	if !strings.Contains(b, command) {
		t.Fatal("istruzioni errate")
	}
	if b := get("/guide/hermes"); !strings.Contains(b, command) || strings.Count(b, ">fatto<") != 3 {
		t.Fatal("la guida non segue lo stato: ", strings.Count(b, ">fatto<"))
	}
	for _, l := range guidePages {
		if b := get("/guide/" + l.Page); l.Page != "" && (!strings.Contains(b, `aria-current="page">`+l.Title) || !strings.Contains(b, "</html>")) {
			t.Fatal("pagina della guida incompleta: ", l.Page)
		}
	}
	if b := get("/guide/abbina"); !strings.Contains(b, "collegato a <code>designer</code>") || !strings.Contains(b, "niente da pubblicare") {
		t.Fatal("la guida non mostra gli abbinamenti")
	}
	do(400, g+"/publish", "seen", field("seen", b)) // nessuna scelta
	do(200, g+"/publish", "seen", field("seen", b), "skill", "grafica")
	if disk("designer/grafica/SKILL.md") != "uno" {
		t.Fatal("non pubblicata")
	}

	// Una pagina vecchia non pubblica.
	old := field("seen", get(page))
	st.AddVersion(sid, "", "", store.Files{"SKILL.md": []byte("due")})
	do(400, g+"/publish", "seen", old, "skill", "grafica")
	if b = get(page); !strings.Contains(b, "v1 → v2") {
		t.Fatal("aggiornamento non visto")
	}
	if !strings.Contains(get("/?s="+itoa(sid)), "c'è la v1") {
		t.Fatal("la scheda non dice che cosa c'è su Hermes")
	}
	do(200, g+"/publish", "seen", field("seen", b), "skill", "grafica")
	do(200, g+"/rollback", "seen", field("seen", get(page)))
	if disk("designer/grafica/SKILL.md") != "uno" {
		t.Fatal("rollback non riuscito")
	}

	// Modificata su Hermes: si vede, non è già scelta e si può prendere.
	os.WriteFile(filepath.Join(root, "designer/grafica/SKILL.md"), []byte("tre"), 0o644)
	b = get(page + "&p=grafica")
	if !strings.Contains(b, "modificata su Hermes") || regexp.MustCompile(`value="grafica" form="publish" checked`).MatchString(b) || !strings.Contains(b, "- tre") {
		t.Fatal("modifica su Hermes non segnalata")
	}
	do(200, g+"/take", "seen", field("seen", b), "skill", "grafica")
	k, _ := st.Skill(sid)
	files, _ := st.Files(sid, k.ActiveID)
	if k.ActiveNumber != 3 || string(files["SKILL.md"]) != "tre" {
		t.Fatal("modifica non presa")
	}

	// Presa: la prossima modifica qui è un normale aggiornamento.
	st.AddVersion(sid, "", "", store.Files{"SKILL.md": []byte("quattro")})
	if !strings.Contains(get(page), "v3 → v4") {
		t.Fatal("la skill presa risulta ancora modificata su Hermes")
	}

	// Eliminata qui: si toglie di là. Quella nata su Hermes resta, anche scollegando.
	os.MkdirAll(filepath.Join(root, "designer/sua"), 0o755)
	os.WriteFile(filepath.Join(root, "designer/sua/SKILL.md"), []byte("sua"), 0o644)
	st.Delete(sid)
	b = get(page)
	if !strings.Contains(b, "da togliere") || !strings.Contains(b, "solo su Hermes") {
		t.Fatal("stati errati")
	}
	do(200, g+"/publish", "seen", field("seen", b), "skill", "grafica", "skill", "sua")
	if disk("designer/grafica/SKILL.md") != "" || disk("designer/sua/SKILL.md") != "sua" {
		t.Fatal("rimozione errata")
	}
	st.Restore(sid)
	do(200, g+"/publish", "seen", field("seen", get(page)), "skill", "grafica")
	if st.DeleteGroup(gid) != store.ErrLinked {
		t.Fatal("agente collegato eliminato")
	}
	do(200, g+"/unlink", "seen", field("seen", get(page)))
	if disk("designer/grafica/SKILL.md") != "" || disk("designer/sua/SKILL.md") != "sua" || st.HermesDir(gid) != "" {
		t.Fatal("scollegamento errato")
	}
}
