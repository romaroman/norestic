package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/romaroman/norestic/internal/monitor"
)

type Store struct {
	db     *sql.DB
	cipher cipher.AEAD
}

func encryption(key string) (cipher.AEAD, error) {
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("expected a base64-encoded 32-byte encryption key")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func Open(dir, key string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "norestic.sqlite")
	if key == "" {
		file := filepath.Join(dir, "key")
		b, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				return nil, errors.New("existing database requires its original key")
			}
			raw := make([]byte, 32)
			rand.Read(raw)
			b = []byte(base64.StdEncoding.EncodeToString(raw))
			f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
			if err != nil {
				return nil, err
			}
			_, err = f.Write(b)
			if closeErr := f.Close(); err != nil {
				return nil, err
			} else if closeErr != nil {
				return nil, closeErr
			}
		} else if err != nil {
			return nil, err
		}
		key = strings.TrimSpace(string(b))
	}
	aead, err := encryption(key)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, cipher: aead}
	_, err = db.Exec(`PRAGMA busy_timeout=5000;
 CREATE TABLE IF NOT EXISTS admin(id INTEGER PRIMARY KEY CHECK(id=1), username TEXT NOT NULL, password BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS oidc_owner(id INTEGER PRIMARY KEY CHECK(id=1), issuer TEXT NOT NULL, subject TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS repos(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE NOT NULL, settings BLOB NOT NULL, state BLOB NOT NULL DEFAULT '{}');`)
	if err == nil {
		_, err = s.List()
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Ping() error  { return s.db.Ping() }

func (s *Store) List() ([]monitor.Repository, error) {
	rows, err := s.db.Query("SELECT id,name,settings,state FROM repos ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var repos []monitor.Repository
	for rows.Next() {
		var r monitor.Repository
		var name string
		var settings, state []byte
		if err = rows.Scan(&r.ID, &name, &settings, &state); err != nil {
			return nil, err
		}
		plain, err := s.cipher.Open(nil, nil, settings, []byte(name))
		if err != nil {
			return nil, fmt.Errorf("cannot decrypt repository %d, check RESTIC_ENCRYPTION_KEY", r.ID)
		}
		if err = json.Unmarshal(plain, &r.Config); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(state, &r.State); err != nil {
			return nil, err
		}
		if r.Scan == "" {
			r.Scan = "PENDING"
		}
		repos = append(repos, r)
	}
	return repos, rows.Err()
}

func (s *Store) save(tx *sql.Tx, r monitor.Repository) error {
	b, err := json.Marshal(r.Config)
	if err != nil {
		return err
	}
	settings := s.cipher.Seal(nil, nil, b, []byte(r.Name))
	state, err := json.Marshal(r.State)
	if err != nil {
		return err
	}
	if r.ID == 0 {
		_, err = tx.Exec("INSERT INTO repos(name,settings,state) VALUES(?,?,?)", r.Name, settings, state)
	} else {
		_, err = tx.Exec("UPDATE repos SET name=?,settings=?,state=? WHERE id=?", r.Name, settings, state, r.ID)
	}
	return err
}

func (s *Store) Save(r monitor.Repository) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.save(tx, r); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Delete(id int64) error {
	_, err := s.db.Exec("DELETE FROM repos WHERE id=?", id)
	return err
}
