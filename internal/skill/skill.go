// Package skill controlla, importa, esporta e confronta i file di una skill.
package skill

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tombino104/skillvault/internal/store"
)

const (
	Main     = "SKILL.md"
	MaxFiles = 200
	MaxFile  = 2 << 20
	MaxTotal = 10 << 20
)

// ValidPath accetta solo percorsi relativi, puliti e senza risalite.
func ValidPath(p string) error {
	if p == "" || len(p) > 200 || !utf8.ValidString(p) || strings.ContainsAny(p, "\\:\x00\r\n") ||
		path.IsAbs(p) || path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return fmt.Errorf("percorso non valido: %q", p)
	}
	return nil
}

// Validate controlla l'insieme dei file di una versione.
func Validate(files store.Files) error {
	if _, ok := files[Main]; !ok {
		return errors.New("manca SKILL.md")
	}
	if len(files) > MaxFiles {
		return fmt.Errorf("troppi file (massimo %d)", MaxFiles)
	}
	total := 0
	for p, c := range files {
		if err := ValidPath(p); err != nil {
			return err
		}
		if len(c) > MaxFile {
			return fmt.Errorf("%s supera %d MB", p, MaxFile>>20)
		}
		total += len(c)
	}
	if total > MaxTotal {
		return fmt.Errorf("la skill supera %d MB", MaxTotal>>20)
	}
	return nil
}

// Name legge il campo "name" dal frontmatter di SKILL.md.
func Name(md []byte) string { return field(md, "name") }

// Description legge il campo "description" dal frontmatter, anche su più righe.
func Description(md string) string { return field([]byte(md), "description") }

func field(md []byte, key string) string {
	lines := strings.Split(strings.ReplaceAll(string(md), "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return ""
	}
	for i, l := range lines[1:] {
		if strings.TrimSpace(l) == "---" {
			break
		}
		if v, ok := strings.CutPrefix(l, key+":"); ok {
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			if v == ">" || v == ">-" || v == "|" || v == "|-" {
				// Blocco su più righe: si prendono quelle rientrate che seguono.
				var parts []string
				for _, n := range lines[i+2:] {
					if !strings.HasPrefix(n, " ") && !strings.HasPrefix(n, "\t") {
						break
					}
					parts = append(parts, strings.TrimSpace(n))
				}
				return strings.Join(parts, " ")
			}
			return v
		}
	}
	return ""
}

// Unzip legge uno zip in memoria senza scrivere nulla su disco.
func Unzip(data []byte) (store.Files, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("zip non leggibile")
	}
	files := store.Files{}
	total := 0
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") || strings.HasPrefix(f.Name, "__MACOSX/") || path.Base(f.Name) == ".DS_Store" {
			continue
		}
		if !f.Mode().IsRegular() {
			return nil, fmt.Errorf("collegamenti e file speciali non ammessi: %q", f.Name)
		}
		if err := ValidPath(f.Name); err != nil {
			return nil, err
		}
		if len(files) >= MaxFiles {
			return nil, fmt.Errorf("troppi file (massimo %d)", MaxFiles)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, errors.New("zip non leggibile")
		}
		c, err := io.ReadAll(io.LimitReader(rc, MaxFile+1))
		rc.Close()
		if err != nil {
			return nil, errors.New("zip non leggibile")
		}
		if total += len(c); len(c) > MaxFile || total > MaxTotal {
			return nil, errors.New("contenuto dello zip troppo grande")
		}
		files[f.Name] = c
	}
	files = stripRoot(files)
	return files, Validate(files)
}

// stripRoot toglie l'eventuale cartella unica che racchiude la skill.
func stripRoot(files store.Files) store.Files {
	if _, ok := files[Main]; ok {
		return files
	}
	root := ""
	for p := range files {
		first, _, ok := strings.Cut(p, "/")
		if !ok || (root != "" && root != first) {
			return files
		}
		root = first
	}
	out := store.Files{}
	for p, c := range files {
		out[strings.TrimPrefix(p, root+"/")] = c
	}
	return out
}

// Zip scrive la skill dentro una cartella col suo nome.
func Zip(w io.Writer, name string, files store.Files) error {
	zw := zip.NewWriter(w)
	for _, p := range Paths(files) {
		f, err := zw.Create(name + "/" + p)
		if err != nil {
			return err
		}
		if _, err := f.Write(files[p]); err != nil {
			return err
		}
	}
	return zw.Close()
}

// Paths elenca i percorsi con SKILL.md per primo.
func Paths(files store.Files) []string {
	out := make([]string, 0, len(files))
	for p := range files {
		if p != Main {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	if _, ok := files[Main]; ok {
		out = append([]string{Main}, out...)
	}
	return out
}

func IsText(c []byte) bool { return utf8.Valid(c) && bytes.IndexByte(c, 0) < 0 }

// Line è una riga di confronto: Op è ' ', '+' o '-'.
type Line struct {
	Op   byte
	Text string
}

func (l Line) Class() string {
	switch l.Op {
	case '+':
		return "add"
	case '-':
		return "del"
	}
	return ""
}

func (l Line) Sign() string { return string(l.Op) }

func split(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// Diff confronta due testi riga per riga (sottosequenza comune più lunga).
func Diff(a, b string) []Line {
	x, y := split(a), split(b)
	var out []Line
	// Testi enormi: niente tabella, tutto rimosso e tutto aggiunto.
	if len(x)*len(y) > 4_000_000 {
		for _, l := range x {
			out = append(out, Line{'-', l})
		}
		for _, l := range y {
			out = append(out, Line{'+', l})
		}
		return out
	}
	n, m := len(x), len(y)
	t := make([]int, (n+1)*(m+1))
	at := func(i, j int) int { return i*(m+1) + j }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if x[i] == y[j] {
				t[at(i, j)] = t[at(i+1, j+1)] + 1
			} else {
				t[at(i, j)] = max(t[at(i+1, j)], t[at(i, j+1)])
			}
		}
	}
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && x[i] == y[j]:
			out = append(out, Line{' ', x[i]})
			i, j = i+1, j+1
		case i < n && (j == m || t[at(i+1, j)] >= t[at(i, j+1)]):
			out = append(out, Line{'-', x[i]})
			i++
		default:
			out = append(out, Line{'+', y[j]})
			j++
		}
	}
	return out
}

// Same dice se due insiemi di file hanno gli stessi percorsi e contenuti.
func Same(a, b store.Files) bool {
	if len(a) != len(b) {
		return false
	}
	for p, c := range a {
		if d, ok := b[p]; !ok || !bytes.Equal(c, d) {
			return false
		}
	}
	return true
}
