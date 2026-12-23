// Package hermes pubblica le skill in una cartella che Hermes Agent legge (skills.external_dirs).
//
// La cartella è condivisa tra le due app e non sta nei dati di Hermes.
// Dentro c'è una sottocartella per agente e, in ognuna, una per skill. Tutto passa
// da os.Root: un collegamento messo lì da un agente non può portare Skillvault fuori dalla cartella.
package hermes

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/tombino104/skillvault/internal/skill"
	"github.com/tombino104/skillvault/internal/store"
)

const (
	manifestName = ".skillvault.json"
	// Fuori dalle cartelle degli agenti: Hermes non deve leggerle.
	staging  = ".staging"
	previous = ".previous"
)

var ErrNoPrevious = errors.New("non c'è una pubblicazione precedente")

// Item è una skill pubblicabile.
type Item struct {
	ID      int64
	Version int
	Files   store.Files
}

// entry ricorda che cosa ha scritto Skillvault: se l'impronta non torna, qualcuno ha modificato la skill.
type entry struct {
	Skill   int64  `json:"skill"`
	Version int    `json:"version"`
	Hash    string `json:"hash"`
}

type manifest struct {
	At     time.Time        `json:"at"`
	Skills map[string]entry `json:"skills"`
}

// Copy è una skill trovata nella cartella dell'agente.
type Copy struct {
	Files   store.Files
	Version int  // versione pubblicata, 0 se non viene da Skillvault
	Changed bool // diversa da come l'ha scritta Skillvault
	Ours    bool // scritta da Skillvault
	Strange bool // contiene collegamenti, file speciali o troppo grandi, che non si leggono
	item    entry
}

// Agent è lo stato di una cartella: At è l'ultima pubblicazione.
type Agent struct {
	At     time.Time
	Skills map[string]Copy
}

type Dir struct{ root *os.Root }

// Open apre la cartella condivisa con Hermes, che deve già esistere.
func Open(p string) (*Dir, error) {
	r, err := os.OpenRoot(p)
	if err != nil {
		return nil, err
	}
	return &Dir{r}, nil
}

func (d *Dir) Close() error { return d.root.Close() }

// Init crea la cartella dell'agente: Hermes ignora i percorsi che non esistono ancora.
func (d *Dir) Init(agent string) error { return d.root.MkdirAll(agent, 0o755) }

// Check prova a scrivere nella cartella.
func (d *Dir) Check() error {
	if err := d.root.MkdirAll(staging, 0o755); err != nil {
		return err
	}
	return d.root.RemoveAll(staging)
}

// Hash è l'impronta di una skill.
func Hash(files store.Files) string {
	h := sha256.New()
	part := func(b []byte) {
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(b))))
		h.Write(b)
	}
	for _, p := range skill.Paths(files) {
		part([]byte(p))
		part(files[p])
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// Read legge la cartella di un agente; se manca è vuota.
func (d *Dir) Read(agent string) (Agent, error) { return d.read(agent) }

func (d *Dir) read(dir string) (Agent, error) {
	a := Agent{Skills: map[string]Copy{}}
	entries, err := fs.ReadDir(d.root.FS(), dir)
	if errors.Is(err, fs.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	m := d.manifest(dir)
	a.At = m.At
	for _, e := range entries {
		// I file sciolti e i nomi che Hermes non accetta non sono nostri: non si toccano.
		if !e.IsDir() || !skill.ValidName(e.Name()) {
			continue
		}
		c, err := d.readSkill(path.Join(dir, e.Name()))
		if err != nil {
			return a, err
		}
		if len(c.Files) == 0 && !c.Strange {
			continue
		}
		it, ours := m.Skills[e.Name()]
		c.item, c.Version, c.Ours = it, it.Version, ours
		c.Changed = !ours || c.Strange || it.Hash != Hash(c.Files)
		a.Skills[e.Name()] = c
	}
	return a, nil
}

func (d *Dir) manifest(dir string) manifest {
	m := manifest{}
	p := path.Join(dir, manifestName)
	if info, err := d.root.Lstat(p); err == nil && info.Mode().IsRegular() && info.Size() < 1<<20 {
		if b, err := d.root.ReadFile(p); err == nil {
			json.Unmarshal(b, &m)
		}
	}
	return m
}

func (d *Dir) readSkill(dir string) (Copy, error) {
	c := Copy{Files: store.Files{}}
	total := 0
	err := fs.WalkDir(d.root.FS(), dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(p, dir+"/")
		if !e.Type().IsRegular() || len(c.Files) >= skill.MaxFiles || skill.ValidPath(rel) != nil {
			c.Strange = true
			return nil
		}
		f, err := d.root.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, skill.MaxFile+1))
		if err != nil {
			return err
		}
		if total += len(b); len(b) > skill.MaxFile || total > skill.MaxTotal {
			c.Strange = true
			return nil
		}
		c.Files[rel] = b
		return nil
	})
	return c, err
}

// Publish scrive le skill di set e toglie quelle di remove; le altre restano come sono.
// Lo stato di prima finisce da parte, per Rollback.
func (d *Dir) Publish(agent string, set map[string]Item, remove []string) error {
	cur, err := d.read(agent)
	if err != nil {
		return err
	}
	next := maps.Clone(cur.Skills)
	for _, name := range remove {
		delete(next, name)
	}
	for name, it := range set {
		if !skill.ValidName(name) {
			return fmt.Errorf("nome non valido per Hermes: %s", name)
		}
		next[name] = Copy{Files: it.Files, Version: it.Version, item: entry{it.ID, it.Version, Hash(it.Files)}}
	}
	return d.swap(agent, cur, Agent{time.Now().UTC(), next})
}

// Adopt segna come di Skillvault una skill che nella cartella c'è già, senza riscriverla.
func (d *Dir) Adopt(agent, name string, it Item) error {
	m := d.manifest(agent)
	if m.Skills == nil {
		m.Skills = map[string]entry{}
	}
	m.Skills[name] = entry{it.ID, it.Version, Hash(it.Files)}
	defer d.root.RemoveAll(staging)
	if err := d.root.MkdirAll(staging, 0o755); err != nil {
		return err
	}
	if err := d.writeManifest(staging, m); err != nil {
		return err
	}
	return d.root.Rename(path.Join(staging, manifestName), path.Join(agent, manifestName))
}

// Rollback rimette la pubblicazione precedente. Ripetuto, torna a quella di adesso.
func (d *Dir) Rollback(agent string) error {
	if _, ok := d.Previous(agent); !ok {
		return ErrNoPrevious
	}
	old, err := d.read(path.Join(previous, agent))
	if err != nil {
		return err
	}
	cur, err := d.read(agent)
	if err != nil {
		return err
	}
	// Le skill nate dentro Hermes non sono di Skillvault: restano.
	for name, c := range cur.Skills {
		if c.item.Hash == "" {
			old.Skills[name] = c
		}
	}
	return d.swap(agent, cur, old)
}

// At è la data dell'ultima pubblicazione di un agente.
func (d *Dir) At(agent string) time.Time { return d.manifest(agent).At }

// Previous dice se c'è una pubblicazione a cui tornare, e di quando è (zero: prima della prima).
func (d *Dir) Previous(agent string) (time.Time, bool) {
	p := path.Join(previous, agent)
	if _, err := d.root.Stat(path.Join(p, manifestName)); err != nil {
		return time.Time{}, false
	}
	return d.manifest(p).At, true
}

// swap mette da parte cur e porta la cartella a next, una skill alla volta. La cartella
// dell'agente non sparisce mai: Hermes, se non la trova, smette di cercarla.
func (d *Dir) swap(agent string, cur, next Agent) error {
	if err := d.root.RemoveAll(staging); err != nil {
		return err
	}
	defer d.root.RemoveAll(staging)
	// Prima si scrive tutto di lato: se manca lo spazio, su Hermes non è ancora cambiato niente.
	if err := d.write(path.Join(staging, "old"), cur, nil); err != nil {
		return err
	}
	changed := func(name string) bool {
		if next.Skills[name].Strange {
			return false // portata da cur così com'è: riscriverla perderebbe ciò che non si è letto
		}
		c, ok := cur.Skills[name]
		return !ok || c.Strange || !skill.Same(c.Files, next.Skills[name].Files)
	}
	if err := d.write(path.Join(staging, "new"), next, changed); err != nil {
		return err
	}
	if err := d.root.MkdirAll(agent, 0o755); err != nil {
		return err
	}
	if err := d.root.MkdirAll(previous, 0o755); err != nil {
		return err
	}
	if err := d.root.RemoveAll(path.Join(previous, agent)); err != nil {
		return err
	}
	if err := d.root.Rename(path.Join(staging, "old"), path.Join(previous, agent)); err != nil {
		return err
	}
	for name := range cur.Skills {
		if _, ok := next.Skills[name]; !ok {
			if err := d.root.RemoveAll(path.Join(agent, name)); err != nil {
				return err
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(next.Skills)) {
		if !changed(name) {
			continue
		}
		if err := d.root.RemoveAll(path.Join(agent, name)); err != nil {
			return err
		}
		if err := d.root.Rename(path.Join(staging, "new", name), path.Join(agent, name)); err != nil {
			return err
		}
	}
	return d.root.Rename(path.Join(staging, "new", manifestName), path.Join(agent, manifestName))
}

// write scrive in una cartella nuova le skill scelte (nil: tutte) e l'elenco di quelle di Skillvault.
func (d *Dir) write(dir string, a Agent, only func(string) bool) error {
	m := manifest{At: a.At, Skills: map[string]entry{}}
	if err := d.root.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, c := range a.Skills {
		if c.item.Hash != "" {
			m.Skills[name] = c.item
		}
		if only != nil && !only(name) {
			continue
		}
		if err := d.root.MkdirAll(path.Join(dir, name), 0o755); err != nil {
			return err
		}
		for p, b := range c.Files {
			full := path.Join(dir, name, p)
			if err := d.root.MkdirAll(path.Dir(full), 0o755); err != nil {
				return err
			}
			if err := d.root.WriteFile(full, b, 0o644); err != nil {
				return err
			}
		}
	}
	return d.writeManifest(dir, m)
}

func (d *Dir) writeManifest(dir string, m manifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return d.root.WriteFile(path.Join(dir, manifestName), b, 0o644)
}
