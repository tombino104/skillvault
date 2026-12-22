package web

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tombino104/skillvault/internal/skill"
	"github.com/tombino104/skillvault/internal/store"
)

// ---------- Copie di sicurezza ----------

var backupName = regexp.MustCompile(`^skillvault-\d{8}-\d{6}(-\d+)?-(auto|manuale|sicurezza)\.db$`)

type backup struct {
	Name, Kind string
	When       time.Time
	Size       string
}

// backups elenca le copie, dalla più recente.
func (s *Server) backups() []backup {
	entries, _ := os.ReadDir(s.backupDir)
	var out []backup
	for _, e := range entries {
		info, err := e.Info()
		m := backupName.FindStringSubmatch(e.Name())
		if err != nil || m == nil {
			continue
		}
		out = append(out, backup{e.Name(), m[2], info.ModTime(), fmt.Sprintf("%.1f MB", float64(info.Size())/(1<<20))})
	}
	slices.SortFunc(out, func(a, b backup) int { return b.When.Compare(a.When) })
	return out
}

// makeBackup salva una copia e butta le più vecchie dello stesso tipo oltre il massimo.
func (s *Server) makeBackup(kind string) error {
	if s.backupDir == "" {
		return nil
	}
	if err := os.MkdirAll(s.backupDir, 0o700); err != nil {
		return err
	}
	stamp := time.Now().Format("20060102-150405")
	p := filepath.Join(s.backupDir, fmt.Sprintf("skillvault-%s-%s.db", stamp, kind))
	for i := 2; ; i++ {
		if _, err := os.Stat(p); err != nil {
			break
		}
		p = filepath.Join(s.backupDir, fmt.Sprintf("skillvault-%s-%d-%s.db", stamp, i, kind))
	}
	if err := s.st.Backup(p); err != nil {
		return err
	}
	keep, n := s.keep(), 0
	for _, b := range s.backups() {
		if b.Kind == kind {
			if n++; n > keep {
				os.Remove(filepath.Join(s.backupDir, b.Name))
			}
		}
	}
	return nil
}

func (s *Server) every() int {
	n, _ := strconv.Atoi(s.st.Setting("backup_every", "24"))
	return n
}

func (s *Server) keep() int {
	n, _ := strconv.Atoi(s.st.Setting("backup_keep", "14"))
	return max(n, 1)
}

// autoBackup salva la copia automatica quando l'ultima è più vecchia dell'intervallo.
func (s *Server) autoBackup() {
	hours := s.every()
	if hours <= 0 {
		return
	}
	for _, b := range s.backups() {
		if b.Kind == "auto" {
			if time.Since(b.When) < time.Duration(hours)*time.Hour {
				return
			}
			break
		}
	}
	if err := s.makeBackup("auto"); err != nil {
		log.Printf("backup automatico: %v", err)
	}
}

func (s *Server) backupLoop() {
	for {
		s.autoBackup()
		time.Sleep(10 * time.Minute)
	}
}

func (s *Server) createBackup(w http.ResponseWriter, r *http.Request) (string, error) {
	return "/account", s.makeBackup("manuale")
}

func (s *Server) backupSettings(w http.ResponseWriter, r *http.Request) (string, error) {
	every, keep := num(r.PostFormValue("every")), num(r.PostFormValue("keep"))
	if !slices.Contains([]int64{0, 6, 24, 168}, every) || keep < 1 || keep > 100 {
		return "", bad("valori non validi")
	}
	if err := s.st.SetSetting("backup_every", strconv.FormatInt(every, 10)); err != nil {
		return "", err
	}
	return "/account", s.st.SetSetting("backup_keep", strconv.FormatInt(keep, 10))
}

func (s *Server) backupPath(name string) (string, error) {
	if !backupName.MatchString(name) {
		return "", store.ErrNotFound
	}
	p := filepath.Join(s.backupDir, name)
	if _, err := os.Stat(p); err != nil {
		return "", store.ErrNotFound
	}
	return p, nil
}

func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request) (string, error) {
	p, err := s.backupPath(r.PathValue("name"))
	if err != nil {
		return "", err
	}
	// Prima si salva lo stato di adesso, così il ripristino si può annullare.
	// La copia da ripristinare si mette al riparo dalla pulizia.
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(s.backupDir, "restore-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if err := s.makeBackup("sicurezza"); err != nil {
		return "", err
	}
	return "/account", s.st.RestoreBackup(tmp.Name())
}

// purgeTrash svuota il cestino, dopo un backup di sicurezza.
func (s *Server) purgeTrash() (int64, error) {
	if err := s.makeBackup("sicurezza"); err != nil {
		return 0, err
	}
	return s.st.EmptyTrash()
}

func (s *Server) emptyTrash(w http.ResponseWriter, r *http.Request) (string, error) {
	_, err := s.purgeTrash()
	return "/?trash=1", err
}

func (s *Server) downloadBackup(w http.ResponseWriter, r *http.Request, _ session) {
	p, err := s.backupPath(r.PathValue("name"))
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+r.PathValue("name")+`"`)
	http.ServeFile(w, r, p)
}

// ---------- Sistemazione delle skill «impacchettate» ----------

type fix struct {
	Skill store.Skill
	Parts []skill.Part // divisione in più skill
	To    string       // oppure solo un nome nuovo
}

// Text descrive la sistemazione.
func (f fix) Text() string {
	if f.To != "" {
		return fmt.Sprintf("%s / %s → rinominata «%s»", f.Skill.Group, f.Skill.Name, f.To)
	}
	var names []string
	for _, p := range f.Parts {
		names = append(names, p.Name)
	}
	return fmt.Sprintf("%s / %s → %d skill: %s", f.Skill.Group, f.Skill.Name, len(names), strings.Join(names, ", "))
}

// fixes trova le skill con dentro altre skill, o con il nome diverso da quello scritto in SKILL.md.
func (s *Server) fixes() ([]fix, error) {
	list, err := s.st.Skills(store.Filter{})
	if err != nil {
		return nil, err
	}
	var out []fix
	for _, k := range list {
		files, err := s.st.Files(k.ID, k.ActiveID)
		if err != nil {
			return nil, err
		}
		if parts := skill.Split(files); parts != nil {
			out = append(out, fix{Skill: k, Parts: parts})
		} else if to := skill.Slug(skill.Name(files[skill.Main])); to != "" && to != k.Name && strings.EqualFold(k.Name, k.Group) {
			out = append(out, fix{Skill: k, To: to})
		}
	}
	return out, nil
}

func (s *Server) applyFixes(w http.ResponseWriter, r *http.Request) (string, error) {
	list, err := s.fixes()
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", bad("non c'è niente da sistemare")
	}
	if err := s.makeBackup("sicurezza"); err != nil {
		return "", err
	}
	done, skipped := 0, 0
	for _, f := range list {
		if f.To != "" {
			err = s.st.RenameSkill(f.Skill.ID, f.To)
		} else {
			parts := make([]store.NewSkill, len(f.Parts))
			for i, p := range f.Parts {
				parts[i] = store.NewSkill{Name: p.Name, Files: p.Files}
			}
			err = s.st.SplitSkill(f.Skill.ID, parts)
		}
		switch {
		case err == nil:
			done++
		case err == store.ErrExists:
			skipped++ // un nome è già preso: questa resta com'è
		default:
			return "", err
		}
	}
	return fmt.Sprintf("/account?n=%d&skip=%d", done, skipped), nil
}
