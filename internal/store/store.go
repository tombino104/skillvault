// Package store è il magazzino: gruppi, skill, versioni immutabili e categorie.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound  = errors.New("elemento non trovato")
	ErrExists    = errors.New("esiste già un elemento con questo nome")
	ErrNotEmpty  = errors.New("il gruppo contiene ancora skill (anche nel cestino)")
	ErrLinked    = errors.New("l'agente è collegato a Hermes: prima scollegalo")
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
-- I vecchi token per gruppo non valgono più: non devono ereditare l'accesso completo.
DROP TABLE IF EXISTS tokens;
CREATE TABLE IF NOT EXISTS mcp_tokens(
  id INTEGER PRIMARY KEY, name TEXT NOT NULL,
  hash BLOB NOT NULL UNIQUE, created_at TEXT NOT NULL, last_used TEXT);
CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY, value TEXT NOT NULL);
-- Agenti collegati a Hermes, con la cartella in cui si pubblica.
CREATE TABLE IF NOT EXISTS hermes_agents(
  group_id INTEGER PRIMARY KEY, dir TEXT NOT NULL UNIQUE COLLATE NOCASE);
-- Le versioni non si riscrivono mai.
CREATE TRIGGER IF NOT EXISTS versions_immutable BEFORE UPDATE ON versions
  BEGIN SELECT RAISE(ABORT, 'le versioni sono immutabili'); END;
CREATE TRIGGER IF NOT EXISTS files_immutable BEFORE UPDATE ON files
  BEGIN SELECT RAISE(ABORT, 'le versioni sono immutabili'); END;
`

type Store struct{ db *sql.DB }

type Group struct {
	ID         int64
	Name       string
	Count      int
	CategoryID int64 // 0 = senza categoria
}

type Category struct {
	ID    int64
	Name  string
	Count int
}

type Skill struct {
	ID, GroupID, ActiveID int64
	Name, Group           string
	ActiveNumber, Latest  int // versione attiva e ultima creata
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
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=temp_store(2)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// migrate dà a ogni agente una categoria: la più usata tra le etichette che le sue skill
// avevano prima. La vecchia tabella skill_categories resta, non più letta.
func (s *Store) migrate() error {
	return s.tx(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('groups') WHERE name='category_id'`).Scan(&n); err != nil || n > 0 {
			return err
		}
		if _, err := tx.Exec(`ALTER TABLE groups ADD COLUMN category_id INTEGER REFERENCES categories(id) ON DELETE SET NULL`); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE groups SET category_id=(SELECT sc.category_id FROM skills k
			JOIN skill_categories sc ON sc.skill_id=k.id
			WHERE k.group_id=groups.id AND k.deleted_at IS NULL
			GROUP BY sc.category_id ORDER BY COUNT(*) DESC, sc.category_id LIMIT 1)`)
		return err
	})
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
	rows, err := s.db.Query(`SELECT g.id, g.name, COUNT(k.id), COALESCE(g.category_id, 0) FROM groups g
		LEFT JOIN skills k ON k.group_id=g.id AND k.deleted_at IS NULL
		GROUP BY g.id ORDER BY g.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Group
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name, &g.Count, &g.CategoryID); err != nil {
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
	if s.HermesDir(id) != "" {
		return ErrLinked
	}
	err := affected(s.db.Exec(`DELETE FROM groups WHERE id=?`, id))
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return ErrNotEmpty
	}
	return err
}

// HermesDir è la cartella in cui si pubblica l'agente; vuota se non è collegato.
func (s *Store) HermesDir(groupID int64) string {
	var dir string
	s.db.QueryRow(`SELECT dir FROM hermes_agents WHERE group_id=?`, groupID).Scan(&dir)
	return dir
}

// HermesLinks elenca gli agenti collegati, con le loro cartelle.
func (s *Store) HermesLinks() (map[int64]string, error) {
	rows, err := s.db.Query(`SELECT h.group_id, h.dir FROM hermes_agents h JOIN groups g ON g.id=h.group_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var dir string
		if err := rows.Scan(&id, &dir); err != nil {
			return nil, err
		}
		out[id] = dir
	}
	return out, rows.Err()
}

func (s *Store) LinkHermes(groupID int64, dir string) error {
	return s.tx(func(tx *sql.Tx) error {
		// Il ripristino di un backup può aver tolto agenti che erano collegati.
		if _, err := tx.Exec(`DELETE FROM hermes_agents WHERE group_id NOT IN (SELECT id FROM groups)`); err != nil {
			return err
		}
		return affected(tx.Exec(`INSERT INTO hermes_agents SELECT id, ? FROM groups WHERE id=?`, dir, groupID))
	})
}

func (s *Store) UnlinkHermes(groupID int64) error {
	return affected(s.db.Exec(`DELETE FROM hermes_agents WHERE group_id=?`, groupID))
}

// --- categorie ---

func (s *Store) Categories() ([]Category, error) {
	rows, err := s.db.Query(`SELECT c.id, c.name, COUNT(k.id) FROM categories c
		LEFT JOIN groups g ON g.category_id=c.id
		LEFT JOIN skills k ON k.group_id=g.id AND k.deleted_at IS NULL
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

// SetGroupCategory mette l'agente in una categoria; 0 lo lascia senza.
func (s *Store) SetGroupCategory(groupID, categoryID int64) error {
	return affected(s.db.Exec(`UPDATE groups SET category_id=NULLIF(?,0) WHERE id=?`, categoryID, groupID))
}

// --- skill ---

const skillSelect = `SELECT k.id, k.group_id, k.name, g.name, k.active_version_id, v.number,
	(SELECT MAX(number) FROM versions WHERE skill_id=k.id), k.deleted_at IS NOT NULL,
	COALESCE((SELECT substr(CAST(content AS TEXT), 1, 1500) FROM files WHERE version_id=k.active_version_id AND path='SKILL.md'), ''),
	(SELECT MAX(created_at) FROM versions WHERE skill_id=k.id),
	COALESCE((SELECT group_concat(g2.name, ', ') FROM skills k2 JOIN groups g2 ON g2.id=k2.group_id
		WHERE k2.name=k.name AND k2.id<>k.id AND k2.deleted_at IS NULL AND k.deleted_at IS NULL), '')
	FROM skills k JOIN groups g ON g.id=k.group_id JOIN versions v ON v.id=k.active_version_id `

type scanner interface{ Scan(...any) error }

func scanSkill(r scanner) (Skill, error) {
	var k Skill
	var upd string
	err := r.Scan(&k.ID, &k.GroupID, &k.Name, &k.Group, &k.ActiveID, &k.ActiveNumber, &k.Latest, &k.Deleted, &k.Preview, &upd, &k.Also)
	k.Updated, _ = time.Parse(time.RFC3339, upd)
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
		q += ` AND g.category_id=?`
		args = append(args, f.Category)
	}
	for _, word := range strings.Fields(f.Query) {
		q += ` AND (instr(lower(k.name), lower(?))>0 OR EXISTS(SELECT 1 FROM files
			WHERE version_id=k.active_version_id AND instr(lower(CAST(content AS TEXT)), lower(?))>0))`
		args = append(args, word, word)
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
	return s.CreateSkill(groupID, k.Name, note, "copia", files)
}

func (s *Store) Delete(id int64) error {
	return affected(s.db.Exec(`UPDATE skills SET deleted_at=? WHERE id=? AND deleted_at IS NULL`,
		time.Now().UTC().Format(time.RFC3339), id))
}

func (s *Store) Restore(id int64) error {
	return affected(s.db.Exec(`UPDATE skills SET deleted_at=NULL WHERE id=? AND deleted_at IS NOT NULL`, id))
}

// EmptyTrash elimina per sempre le skill nel cestino, con la loro cronologia.
func (s *Store) EmptyTrash() (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	const gone = `(SELECT id FROM skills WHERE deleted_at IS NOT NULL)`
	for _, q := range []string{
		`DELETE FROM files WHERE version_id IN (SELECT id FROM versions WHERE skill_id IN ` + gone + `)`,
		`DELETE FROM versions WHERE skill_id IN ` + gone,
		`DELETE FROM skill_categories WHERE skill_id IN ` + gone,
	} {
		if _, err := tx.Exec(q); err != nil {
			return 0, err
		}
	}
	r, err := tx.Exec(`DELETE FROM skills WHERE deleted_at IS NOT NULL`)
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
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
	ID       int64
	Name     string
	Created  time.Time
	LastUsed time.Time
}

// CreateToken registra l'impronta di un token; il token in chiaro non si conserva.
func (s *Store) CreateToken(name string, hash []byte) error {
	_, err := s.db.Exec(`INSERT INTO mcp_tokens(name, hash, created_at) VALUES(?,?,?)`,
		name, hash, time.Now().UTC().Format(time.RFC3339))
	return wrap(err)
}

func (s *Store) Tokens() ([]Token, error) {
	rows, err := s.db.Query(`SELECT id, name, created_at, COALESCE(last_used, '') FROM mcp_tokens ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		var t Token
		var c, l string
		if err := rows.Scan(&t.ID, &t.Name, &c, &l); err != nil {
			return nil, err
		}
		t.Created, _ = time.Parse(time.RFC3339, c)
		t.LastUsed, _ = time.Parse(time.RFC3339, l)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteToken(id int64) error {
	return affected(s.db.Exec(`DELETE FROM mcp_tokens WHERE id=?`, id))
}

// TokenByHash trova il token e ne segna l'ultimo uso.
func (s *Store) TokenByHash(hash []byte) (Token, error) {
	var t Token
	err := s.db.QueryRow(`SELECT id, name FROM mcp_tokens WHERE hash=?`, hash).Scan(&t.ID, &t.Name)
	if err != nil {
		return t, wrap(err)
	}
	s.db.Exec(`UPDATE mcp_tokens SET last_used=? WHERE id=?`, time.Now().UTC().Format(time.RFC3339), t.ID)
	return t, nil
}
