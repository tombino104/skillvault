package hermes

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/tombino104/skillvault/internal/store"
)

func item(v int, text string) Item {
	return Item{ID: 1, Version: v, Files: store.Files{"SKILL.md": []byte(text), "references/a.md": []byte("a")}}
}

func open(t *testing.T) (*Dir, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "hermes")
	os.Mkdir(root, 0o755)
	d, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d, root
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func text(root string, p ...string) string {
	b, _ := os.ReadFile(filepath.Join(append([]string{root}, p...)...))
	return string(b)
}

func TestPublishAndRollback(t *testing.T) {
	d, root := open(t)
	if !errors.Is(d.Rollback("ag"), ErrNoPrevious) {
		t.Fatal("rollback senza precedenti")
	}
	must(t, d.Publish("ag", map[string]Item{"uno": item(1, "v1"), "due": item(1, "due")}, nil))
	// Una skill nata dentro Hermes non è nostra.
	os.MkdirAll(filepath.Join(root, "ag", "sua"), 0o755)
	os.WriteFile(filepath.Join(root, "ag", "sua", "SKILL.md"), []byte("sua"), 0o644)
	must(t, d.Publish("ag", map[string]Item{"uno": item(2, "v2")}, []string{"due"}))
	if text(root, "ag", "uno", "SKILL.md") != "v2" || text(root, "ag", "due", "SKILL.md") != "" || text(root, "ag", "sua", "SKILL.md") != "sua" {
		t.Fatal("pubblicazione errata")
	}
	a, err := d.Read("ag")
	must(t, err)
	if c := a.Skills["uno"]; c.Version != 2 || c.Changed || !c.Ours {
		t.Fatalf("stato errato: %+v", c)
	}
	if c := a.Skills["sua"]; c.Ours || !c.Changed {
		t.Fatalf("la skill di Hermes risulta nostra: %+v", c)
	}
	must(t, d.Rollback("ag"))
	if text(root, "ag", "uno", "SKILL.md") != "v1" || text(root, "ag", "due", "SKILL.md") != "due" || text(root, "ag", "sua", "SKILL.md") != "sua" {
		t.Fatal("rollback errato")
	}
	must(t, d.Rollback("ag"))
	if text(root, "ag", "uno", "SKILL.md") != "v2" || text(root, "ag", "due", "SKILL.md") != "" || text(root, "ag", "sua", "SKILL.md") != "sua" {
		t.Fatal("secondo rollback errato")
	}
	if _, err := os.Stat(filepath.Join(root, staging)); err == nil {
		t.Fatal("resta la cartella di lavoro")
	}
}

func TestDriftIsKept(t *testing.T) {
	d, root := open(t)
	must(t, d.Publish("ag", map[string]Item{"uno": item(1, "v1")}, nil))
	os.WriteFile(filepath.Join(root, "ag", "uno", "SKILL.md"), []byte("toccata"), 0o644)
	a, _ := d.Read("ag")
	if !a.Skills["uno"].Changed {
		t.Fatal("modifica non vista")
	}
	must(t, d.Publish("ag", map[string]Item{"uno": item(2, "v2")}, nil))
	must(t, d.Rollback("ag"))
	if text(root, "ag", "uno", "SKILL.md") != "toccata" {
		t.Fatal("la modifica fatta su Hermes è andata persa")
	}
	if a, _ = d.Read("ag"); !a.Skills["uno"].Changed {
		t.Fatal("dopo il rollback la modifica non si vede più")
	}
}

// Un agente di Hermes può mettere collegamenti nella cartella: non devono portare fuori.
func TestSymlinks(t *testing.T) {
	d, root := open(t)
	out := t.TempDir()
	secret := filepath.Join(out, "segreto")
	os.WriteFile(secret, []byte("segreto"), 0o644)
	must(t, d.Publish("ag", map[string]Item{"uno": item(1, "v1"), "due": item(1, "due")}, nil))
	must(t, os.Symlink(secret, filepath.Join(root, "ag", "uno", "link.md")))
	a, err := d.Read("ag")
	must(t, err)
	if c := a.Skills["uno"]; !c.Strange || !c.Changed || c.Files["link.md"] != nil {
		t.Fatalf("collegamento letto: %+v", c)
	}
	// Se non si sceglie, resta com'è.
	must(t, d.Publish("ag", map[string]Item{"due": item(2, "due2")}, nil))
	if _, err := os.Lstat(filepath.Join(root, "ag", "uno", "link.md")); err != nil {
		t.Fatal("una skill non scelta è stata riscritta")
	}
	must(t, d.Publish("ag", map[string]Item{"uno": item(2, "v2")}, nil))
	if text(root, "ag", "uno", "SKILL.md") != "v2" || text(secret) != "segreto" {
		t.Fatal("sovrascrittura errata")
	}
	// La cartella intera dell'agente sostituita da un collegamento.
	must(t, os.Symlink(out, filepath.Join(root, "furbo")))
	if err := d.Publish("furbo", map[string]Item{"uno": item(1, "x")}, nil); err == nil {
		t.Fatal("scritto fuori dalla cartella")
	}
	if _, err := os.Stat(filepath.Join(out, "uno")); err == nil {
		t.Fatal("scritto fuori dalla cartella")
	}
}

func TestInvalidName(t *testing.T) {
	d, _ := open(t)
	if d.Publish("ag", map[string]Item{"Nome Brutto": item(1, "x")}, nil) == nil {
		t.Fatal("nome non valido accettato")
	}
}
