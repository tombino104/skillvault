// Package store è il magazzino: gruppi, skill, versioni immutabili e categorie.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound  = errors.New("elemento non trovato")
	ErrExists    = errors.New("esiste già un elemento con questo nome")
	ErrNotEmpty  = errors.New("il gruppo contiene ancora skill (anche nel cestino)")
	ErrUnchanged = errors.New("nessuna modifica rispetto alla versione di partenza")
)

const schema = `
CREATE TABLE IF NOT EXISTS groups(
  id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE);
CREATE TABLE IF NOT EXISTS skills(
  id INTEGER PRIMARY KEY, group_id INTEGER NOT NULL REFERENCES groups(id),
  name TEXT NOT NULL COLLATE NOCASE, active_version_id INTEGER, deleted_at TEXT);
CREATE UNIQUE INDEX IF NOT EXISTS skills_name ON skills(group_id, name) WHERE deleted_at IS NULL;
CREATE TABLE IF NOT EXISTS versions(
  id INTEGER PRIMARY KEY, skill_id INTEGER NOT NULL REFERENCES skills(id),
  number INTEGER NOT NULL, note TEXT NOT NULL, source TEXT NOT NULL, created_at TEXT NOT NULL,
  UNIQUE(skill_id, number));
CREATE TABLE IF NOT EXISTS files(
  version_id INTEGER NOT NULL REFERENCES versions(id),
  path TEXT NOT NULL, content BLOB NOT NULL, PRIMARY KEY(version_id, path));
CREATE TABLE IF NOT EXISTS categories(
  id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE);
CREATE TABLE IF NOT EXISTS skill_categories(
  skill_id INTEGER NOT NULL REFERENCES skills(id),
  category_id INTEGER NOT NULL REFERENCES categories(id) ON DELETE CASCADE,
  PRIMARY KEY(skill_id, category_id));
CREATE TABLE IF NOT EXISTS account(
  id INTEGER PRIMARY KEY CHECK(id=1), name TEXT NOT NULL, salt BLOB NOT NULL, hash BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS tokens(
  id INTEGER PRIMARY KEY, name TEXT NOT NULL, group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  hash BLOB NOT NULL UNIQUE, created_at TEXT NOT NULL, last_used TEXT);
-- Le versioni non si riscrivono mai.
CREATE TRIGGER IF NOT EXISTS versions_immutable BEFORE UPDATE ON versions
  BEGIN SELECT RAISE(ABORT, 'le versioni sono immutabili'); END;
CREATE TRIGGER IF NOT EXISTS files_immutable BEFORE UPDATE ON files
  BEGIN SELECT RAISE(ABORT, 'le versioni sono immutabili'); END;
`

type Store struct{ db *sql.DB }

type Group struct {
	ID    int64
	Name  string
	Count int
}

type Category struct {
	ID    int64
	Name  string
	Count int
}

type Skill struct {
	ID, GroupID, ActiveID int64
	Name, Group           string
	ActiveNumber          int
	Categories            []string
	Deleted               bool
	Preview               string // inizio di SKILL.md della versione attiva
	Updated               time.Time
	Also                  string // altri gruppi con una skill dello stesso nome
}

// Account è l'unico utente dell'applicazione.
type Account struct {
	Name       string
	Salt, Hash []byte
}

type Version struct {
	ID, SkillID int64
	Number      int
	Note        string
	Source      string
	CreatedAt   time.Time
}

type Filter struct {
	Group    int64
	Category int64
	Query    string
	Deleted  bool
	Recent   bool // dalla più recente invece che per nome
}

// Files mappa il percorso relativo di ogni file di una skill al suo contenuto.
type Files map[string][]byte

func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func wrap(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case strings.Contains(err.Error(), "UNIQUE constraint"):
		return ErrExists
	}
	return err
}

func (s *Store) tx(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return wrap(err)
	}
	return tx.Commit()
}

func affected(r sql.Result, err error) error {
	if err != nil {
		return wrap(err)
	}
	if n, err := r.RowsAffected(); err != nil || n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- gruppi ---

func (s *Store) Groups() ([]Group, error) {
	rows, err := s.db.Query(`SELECT g.id, g.name, COUNT(k.id) FROM groups g
		LEFT JOIN skills k ON k.group_id=g.id AND k.deleted_at IS NULL
		GROUP BY g.id ORDER BY g.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Group
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name, &g.Count); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) CreateGroup(name string) (int64, error) {
	r, err := s.db.Exec(`INSERT INTO groups(name) VALUES(?)`, name)
	if err != nil {
		return 0, wrap(err)
	}
	return r.LastInsertId()
}

func (s *Store) RenameGroup(id int64, name string) error {
	return affected(s.db.Exec(`UPDATE groups SET name=? WHERE id=?`, name, id))
}

func (s *Store) DeleteGroup(id int64) error {
	err := affected(s.db.Exec(`DELETE FROM groups WHERE id=?`, id))
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return ErrNotEmpty
	}
	return err
}

// --- categorie ---

func (s *Store) Categories() ([]Category, error) {
	rows, err := s.db.Query(`SELECT c.id, c.name, COUNT(k.id) FROM categories c
		LEFT JOIN skill_categories sc ON sc.category_id=c.id
		LEFT JOIN skills k ON k.id=sc.skill_id AND k.deleted_at IS NULL
		GROUP BY c.id ORDER BY c.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Category
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CreateCategory(name string) error {
	_, err := s.db.Exec(`INSERT INTO categories(name) VALUES(?)`, name)
	return wrap(err)
}

func (s *Store) DeleteCategory(id int64) error {
	return affected(s.db.Exec(`DELETE FROM categories WHERE id=?`, id))
}

func (s *Store) SetCategories(skillID int64, ids []int64) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM skill_categories WHERE skill_id=?`, skillID); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := tx.Exec(`INSERT INTO skill_categories VALUES(?,?)`, skillID, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// --- skill ---

const skillSelect = `SELECT k.id, k.group_id, k.name, g.name, k.active_version_id, v.number, k.deleted_at IS NOT NULL,
	COALESCE((SELECT group_concat(c.name, char(10)) FROM skill_categories sc
		JOIN categories c ON c.id=sc.category_id WHERE sc.skill_id=k.id), ''),
	COALESCE((SELECT substr(CAST(content AS TEXT), 1, 1500) FROM files WHERE version_id=k.active_version_id AND path='SKILL.md'), ''),
	(SELECT MAX(created_at) FROM versions WHERE skill_id=k.id),
	COALESCE((SELECT group_concat(g2.name, ', ') FROM skills k2 JOIN groups g2 ON g2.id=k2.group_id
		WHERE k2.name=k.name AND k2.id<>k.id AND k2.deleted_at IS NULL AND k.deleted_at IS NULL), '')
	FROM skills k JOIN groups g ON g.id=k.group_id JOIN versions v ON v.id=k.active_version_id `

type scanner interface{ Scan(...any) error }

func scanSkill(r scanner) (Skill, error) {
	var k Skill
	var cats, upd string
	err := r.Scan(&k.ID, &k.GroupID, &k.Name, &k.Group, &k.ActiveID, &k.ActiveNumber, &k.Deleted, &cats, &k.Preview, &upd, &k.Also)
	k.Updated, _ = time.Parse(time.RFC3339, upd)
	if cats != "" {
		k.Categories = strings.Split(cats, "\n")
		slices.Sort(k.Categories)
	}
	return k, wrap(err)
}

// Skills elenca le skill; la ricerca guarda il nome e il contenuto della versione attiva.
func (s *Store) Skills(f Filter) ([]Skill, error) {
	q := skillSelect + `WHERE (k.deleted_at IS NOT NULL) = ?`
	args := []any{f.Deleted}
	if f.Group > 0 {
		q += ` AND k.group_id=?`
		args = append(args, f.Group)
	}
	if f.Category > 0 {
		q += ` AND EXISTS(SELECT 1 FROM skill_categories WHERE skill_id=k.id AND category_id=?)`
		args = append(args, f.Category)
	}
	if f.Query != "" {
		q += ` AND (instr(lower(k.name), lower(?))>0 OR EXISTS(SELECT 1 FROM files
			WHERE version_id=k.active_version_id AND instr(lower(CAST(content AS TEXT)), lower(?))>0))`
		args = append(args, f.Query, f.Query)
	}
	order := ` ORDER BY k.name, g.name`
	if f.Recent {
		order = ` ORDER BY (SELECT MAX(created_at) FROM versions WHERE skill_id=k.id) DESC, k.name`
	}
	rows, err := s.db.Query(q+order, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Skill
	for rows.Next() {
		k, err := scanSkill(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) Skill(id int64) (Skill, error) {
	return scanSkill(s.db.QueryRow(skillSelect+`WHERE k.id=?`, id))
}

func addVersion(tx *sql.Tx, skillID int64, note, source string, files Files) (int64, error) {
	r, err := tx.Exec(`INSERT INTO versions(skill_id, number, note, source, created_at)
		SELECT ?, COALESCE(MAX(number),0)+1, ?, ?, ? FROM versions WHERE skill_id=?`,
		skillID, note, source, time.Now().UTC().Format(time.RFC3339), skillID)
	if err != nil {
		return 0, err
	}
	vid, err := r.LastInsertId()
	if err != nil {
		return 0, err
	}
	for path, content := range files {
		if content == nil {
			content = []byte{}
		}
		if _, err := tx.Exec(`INSERT INTO files VALUES(?,?,?)`, vid, path, content); err != nil {
			return 0, err
		}
	}
	_, err = tx.Exec(`UPDATE skills SET active_version_id=? WHERE id=?`, vid, skillID)
	return vid, err
}

func (s *Store) CreateSkill(groupID int64, name, note, source string, files Files) (id int64, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		r, err := tx.Exec(`INSERT INTO skills(group_id, name) VALUES(?,?)`, groupID, name)
		if err != nil {
			return err
		}
		if id, err = r.LastInsertId(); err != nil {
			return err
		}
		_, err = addVersion(tx, id, note, source, files)
		return err
	})
	return id, err
}

// AddVersion salva una nuova versione e la rende attiva. Le precedenti restano.
func (s *Store) AddVersion(skillID int64, note, source string, files Files) (vid int64, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		var one int
		if err := tx.QueryRow(`SELECT 1 FROM skills WHERE id=? AND deleted_at IS NULL`, skillID).Scan(&one); err != nil {
			return err
		}
		vid, err = addVersion(tx, skillID, note, source, files)
		return err
	})
	return vid, err
}

func (s *Store) Versions(skillID int64) ([]Version, error) {
	rows, err := s.db.Query(`SELECT id, skill_id, number, note, source, created_at
		FROM versions WHERE skill_id=? ORDER BY number DESC`, skillID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Version
	for rows.Next() {
		var v Version
		var at string
		if err := rows.Scan(&v.ID, &v.SkillID, &v.Number, &v.Note, &v.Source, &at); err != nil {
			return nil, err
		}
		v.CreatedAt, _ = time.Parse(time.RFC3339, at)
		out = append(out, v)
	}
	return out, rows.Err()
}

// Files restituisce i file di una versione, solo se appartiene alla skill indicata.
func (s *Store) Files(skillID, versionID int64) (Files, error) {
	rows, err := s.db.Query(`SELECT f.path, f.content FROM files f JOIN versions v ON v.id=f.version_id
		WHERE v.id=? AND v.skill_id=?`, versionID, skillID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := Files{}
	for rows.Next() {
		var p string
		var c []byte
		if err := rows.Scan(&p, &c); err != nil {
			return nil, err
		}
		out[p] = c
	}
	if len(out) == 0 && rows.Err() == nil {
		return nil, ErrNotFound
	}
	return out, rows.Err()
}

func (s *Store) Activate(skillID, versionID int64) error {
	return affected(s.db.Exec(`UPDATE skills SET active_version_id=?1 WHERE id=?2 AND deleted_at IS NULL
		AND EXISTS(SELECT 1 FROM versions WHERE id=?1 AND skill_id=?2)`, versionID, skillID))
}

// Copy crea in un altro gruppo una skill indipendente a partire dalla versione attiva.
func (s *Store) Copy(skillID, groupID int64) (int64, error) {
	k, err := s.Skill(skillID)
	if err != nil {
		return 0, err
	}
	files, err := s.Files(k.ID, k.ActiveID)
	if err != nil {
		return 0, err
	}
	note := fmt.Sprintf("copiata da %s v%d", k.Group, k.ActiveNumber)
	id, err := s.CreateSkill(groupID, k.Name, note, "copia", files)
	if err != nil {
		return 0, err
	}
	_, err = s.db.Exec(`INSERT INTO skill_categories SELECT ?, category_id FROM skill_categories WHERE skill_id=?`, id, k.ID)
	return id, err
}

func (s *Store) Delete(id int64) error {
	return affected(s.db.Exec(`UPDATE skills SET deleted_at=? WHERE id=? AND deleted_at IS NULL`,
		time.Now().UTC().Format(time.RFC3339), id))
}

func (s *Store) Restore(id int64) error {
	return affected(s.db.Exec(`UPDATE skills SET deleted_at=NULL WHERE id=? AND deleted_at IS NOT NULL`, id))
}

// --- account ---

// Account restituisce l'utente; il secondo valore dice se esiste.
func (s *Store) Account() (Account, bool, error) {
	var a Account
	err := s.db.QueryRow(`SELECT name, salt, hash FROM account WHERE id=1`).Scan(&a.Name, &a.Salt, &a.Hash)
	if errors.Is(err, sql.ErrNoRows) {
		return a, false, nil
	}
	return a, err == nil, err
}

func (s *Store) SetAccount(a Account) error {
	_, err := s.db.Exec(`INSERT INTO account(id, name, salt, hash) VALUES(1,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, salt=excluded.salt, hash=excluded.hash`,
		a.Name, a.Salt, a.Hash)
	return err
}

// AddCategory aggiunge una categoria senza toccare le altre della skill.
func (s *Store) AddCategory(skillID, categoryID int64) error {
	r, err := s.db.Exec(`INSERT OR IGNORE INTO skill_categories
		SELECT k.id, c.id FROM skills k, categories c WHERE k.id=? AND c.id=?`, skillID, categoryID)
	if err != nil {
		return wrap(err)
	}
	if n, _ := r.RowsAffected(); n == 0 {
		var one int
		if err := s.db.QueryRow(`SELECT 1 FROM skill_categories WHERE skill_id=? AND category_id=?`,
			skillID, categoryID).Scan(&one); err != nil {
			return ErrNotFound
		}
	}
	return nil
}

// Siblings elenca le skill con lo stesso nome in altri gruppi (cestino escluso).
func (s *Store) Siblings(skillID int64) ([]Skill, error) {
	rows, err := s.db.Query(`SELECT k2.id FROM skills k JOIN skills k2 ON k2.name=k.name AND k2.id<>k.id
		AND k2.deleted_at IS NULL WHERE k.id=? AND k.deleted_at IS NULL ORDER BY k2.group_id`, skillID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	var out []Skill
	for _, id := range ids {
		k, err := s.Skill(id)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, nil
}

// Token è l'accesso di un agente: vale per un solo gruppo.
type Token struct {
	ID, GroupID int64
	Name, Group string
	Created     time.Time
	LastUsed    time.Time
}

// CreateToken registra l'impronta di un token; il token in chiaro non si conserva.
func (s *Store) CreateToken(name string, groupID int64, hash []byte) error {
	_, err := s.db.Exec(`INSERT INTO tokens(name, group_id, hash, created_at) VALUES(?,?,?,?)`,
		name, groupID, hash, time.Now().UTC().Format(time.RFC3339))
	return wrap(err)
}

func (s *Store) Tokens() ([]Token, error) {
	rows, err := s.db.Query(`SELECT t.id, t.group_id, t.name, g.name, t.created_at, COALESCE(t.last_used, '')
		FROM tokens t JOIN groups g ON g.id=t.group_id ORDER BY g.name, t.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		var t Token
		var c, l string
		if err := rows.Scan(&t.ID, &t.GroupID, &t.Name, &t.Group, &c, &l); err != nil {
			return nil, err
		}
		t.Created, _ = time.Parse(time.RFC3339, c)
		t.LastUsed, _ = time.Parse(time.RFC3339, l)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteToken(id int64) error {
	return affected(s.db.Exec(`DELETE FROM tokens WHERE id=?`, id))
}

// TokenByHash trova il token e ne segna l'ultimo uso.
func (s *Store) TokenByHash(hash []byte) (Token, error) {
	var t Token
	err := s.db.QueryRow(`SELECT t.id, t.group_id, t.name, g.name FROM tokens t JOIN groups g ON g.id=t.group_id
		WHERE t.hash=?`, hash).Scan(&t.ID, &t.GroupID, &t.Name, &t.Group)
	if err != nil {
		return t, wrap(err)
	}
	s.db.Exec(`UPDATE tokens SET last_used=? WHERE id=?`, time.Now().UTC().Format(time.RFC3339), t.ID)
	return t, nil
}
