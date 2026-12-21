package store

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Setting legge un'impostazione, o il valore predefinito.
func (s *Store) Setting(key, def string) string {
	var v string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v); err != nil {
		return def
	}
	return v
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// Backup scrive una copia coerente del database in un file nuovo.
func (s *Store) Backup(path string) error {
	_, err := s.db.Exec(`VACUUM INTO ?`, path)
	return err
}

// RestoreBackup rimette agenti, categorie, skill e versioni com'erano nella copia.
// Account, token e impostazioni restano quelli di adesso.
func (s *Store) RestoreBackup(path string) error {
	// Si lavora su una copia, aperta prima con Open perché abbia lo schema di oggi.
	src, err := os.Open(path)
	if err != nil {
		return ErrNotFound
	}
	defer src.Close()
	tmp, err := os.CreateTemp(filepath.Dir(path), "work-*.db")
	if err != nil {
		return err
	}
	defer func() {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			os.Remove(tmp.Name() + suffix)
		}
	}()
	_, err = io.Copy(tmp, src)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	old, err := Open(tmp.Name())
	if err != nil {
		return err
	}
	if err := old.Close(); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS old`, tmp.Name()); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), `DETACH DATABASE old`)
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`PRAGMA defer_foreign_keys=ON`,
		`DELETE FROM skill_categories`, `DELETE FROM files`, `DELETE FROM versions`,
		`DELETE FROM skills`, `DELETE FROM groups`, `DELETE FROM categories`,
		`INSERT INTO categories(id, name) SELECT id, name FROM old.categories`,
		`INSERT INTO groups(id, name, category_id) SELECT id, name, category_id FROM old.groups`,
		`INSERT INTO skills(id, group_id, name, active_version_id, deleted_at) SELECT id, group_id, name, active_version_id, deleted_at FROM old.skills`,
		`INSERT INTO versions(id, skill_id, number, note, source, created_at) SELECT id, skill_id, number, note, source, created_at FROM old.versions`,
		`INSERT INTO files(version_id, path, content) SELECT version_id, path, content FROM old.files`,
		`INSERT INTO skill_categories SELECT * FROM old.skill_categories`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// NewSkill è una skill da creare in SplitSkill.
type NewSkill struct {
	Name  string
	Files Files
}

// SplitSkill sposta nel cestino una skill e crea al suo posto le parti, tutto o niente.
func (s *Store) SplitSkill(id int64, parts []NewSkill) error {
	return s.tx(func(tx *sql.Tx) error {
		var group int64
		if err := tx.QueryRow(`SELECT group_id FROM skills WHERE id=? AND deleted_at IS NULL`, id).Scan(&group); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE skills SET deleted_at=? WHERE id=?`, time.Now().UTC().Format(time.RFC3339), id); err != nil {
			return err
		}
		for _, p := range parts {
			r, err := tx.Exec(`INSERT INTO skills(group_id, name) VALUES(?,?)`, group, p.Name)
			if err != nil {
				return err
			}
			sid, err := r.LastInsertId()
			if err != nil {
				return err
			}
			if _, err := addVersion(tx, sid, "ricavata dividendo una skill", "divisione", p.Files); err != nil {
				return err
			}
		}
		return nil
	})
}

// RenameSkill cambia il nome di una skill; le versioni restano.
func (s *Store) RenameSkill(id int64, name string) error {
	return affected(s.db.Exec(`UPDATE skills SET name=? WHERE id=? AND deleted_at IS NULL`, name, id))
}
