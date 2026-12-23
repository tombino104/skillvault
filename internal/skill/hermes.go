package skill

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tombino104/skillvault/internal/store"
)

// Regole di Hermes Agent (tools/skill_manager_tool.py).
const (
	HermesName    = 64
	HermesDesc    = 1024
	HermesIndex   = 60 // lunghezza che entra intera nell'indice delle skill
	HermesContent = 100_000
	HermesFile    = 1 << 20
)

var (
	hermesName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	hermesDirs = []string{"references", "templates", "scripts", "assets"}
)

// ValidName dice se Hermes accetta questo nome.
func ValidName(name string) bool { return len(name) <= HermesName && hermesName.MatchString(name) }

// Slug trasforma un testo in un nome che Hermes accetta; vuoto se non resta nulla.
func Slug(s string) string {
	accents := strings.NewReplacer("à", "a", "è", "e", "é", "e", "ì", "i", "ò", "o", "ù", "u")
	var b strings.Builder
	dash := false
	for _, r := range accents.Replace(strings.ToLower(s)) {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else {
			dash = true
		}
	}
	out := strings.TrimLeft(b.String(), "._-")
	if len(out) > HermesName {
		out = out[:HermesName]
	}
	return strings.TrimRight(out, "-")
}

// SetName riscrive il campo name del frontmatter, se c'è un frontmatter.
func SetName(md []byte, name string) []byte {
	lines := strings.Split(string(md), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return md
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			lines = slices.Insert(lines, i, "name: "+name)
			break
		}
		if strings.HasPrefix(lines[i], "name:") {
			lines[i] = "name: " + name
			break
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

// Warnings elenca che cosa Hermes rifiuterebbe (o taglierebbe) di questa skill.
func Warnings(name string, files store.Files) []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	if !ValidName(name) {
		add("Il nome «%s» non è valido: al massimo %d caratteri, solo minuscole, numeri, punto, trattino e _. Proposta: %s.", name, HermesName, Slug(name))
	}
	md := files[Main]
	fm := Name(md)
	switch {
	case fm == "":
		add("Manca il campo name nell'intestazione di SKILL.md.")
	case fm != name:
		add("In SKILL.md il name è «%s», diverso dal nome della skill «%s».", fm, name)
	}
	switch n := utf8.RuneCountInString(Description(string(md))); {
	case n == 0:
		add("Manca la descrizione.")
	case n > HermesDesc:
		add("La descrizione ha %d caratteri: il limite è %d.", n, HermesDesc)
	case n > HermesIndex:
		add("La descrizione ha %d caratteri: nell'indice di Hermes ne entrano %d (consiglio, non blocco).", n, HermesIndex)
	}
	if n := utf8.RuneCount(md); n > HermesContent {
		add("SKILL.md ha %d caratteri: il limite è %d.", n, HermesContent)
	}
	for _, p := range Paths(files) {
		if p == Main {
			continue
		}
		if dir, _, ok := strings.Cut(p, "/"); !ok || !slices.Contains(hermesDirs, dir) {
			add("%s è fuori da %s: Hermes non lo gestisce.", p, strings.Join(hermesDirs, "/, ")+"/")
		}
		if len(files[p]) > HermesFile {
			add("%s supera 1 MiB.", p)
		}
	}
	return out
}

// Part è una skill ricavata da una più grande.
type Part struct {
	Name  string
	Files store.Files
}

// IndexName è il nome dato a quel che resta della skill divisa.
const IndexName = "indice"

// Split separa i file .md che hanno un proprio name in skill a sé e aggiorna i
// riferimenti (nome del file → nome della skill). Il resto diventa «indice».
// Restituisce nil se non c'è niente da separare.
func Split(files store.Files) []Part {
	names := map[string]string{} // percorso → nome della nuova skill
	for _, p := range Paths(files) {
		if p == Main || !strings.HasSuffix(strings.ToLower(p), ".md") {
			continue
		}
		if n := Slug(Name(files[p])); n != "" {
			names[p] = n
		}
	}
	if len(names) == 0 {
		return nil
	}
	paths := make([]string, 0, len(names))
	for p := range names {
		paths = append(paths, p)
	}
	slices.SortFunc(paths, func(a, b string) int { return len(b) - len(a) })
	refs := make([]*regexp.Regexp, len(paths))
	for i, p := range paths {
		refs[i] = regexp.MustCompile(`(^|[^A-Za-z0-9_./-])(?:\./)?` + regexp.QuoteMeta(p) + `($|[^A-Za-z0-9_-])`)
	}
	relink := func(c []byte) []byte {
		if !IsText(c) {
			return c
		}
		for i, re := range refs {
			// Due passate: riferimenti vicini condividono il separatore.
			for range 2 {
				c = re.ReplaceAll(c, []byte("${1}"+names[paths[i]]+"${2}"))
			}
		}
		return c
	}
	index := store.Files{}
	var out []Part
	for _, p := range Paths(files) {
		if n, ok := names[p]; ok {
			out = append(out, Part{n, store.Files{Main: SetName(relink(files[p]), n)}})
		} else {
			index[p] = relink(files[p])
		}
	}
	index[Main] = SetName(index[Main], IndexName)
	return append([]Part{{IndexName, index}}, out...)
}
