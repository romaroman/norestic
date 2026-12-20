package main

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
	"time"

	_ "modernc.org/sqlite"
)

type config struct {
	Name, Location, CopySet, Group, Comment string
	URL, Password                           string
	Env                                     map[string]string
	Enabled                                 bool
	ScanMinutes, CheckMinutes, MaxAgeHours  int
	Daily, Weekly, Monthly, Yearly, Last    int
	Rate                                    float64
	Currency                                string
}

type snapshot struct {
	ID, Tree, Hostname, Username string
	Paths, Tags                  []string
	Time                         time.Time
	Start                        *time.Time
	Duration, Bytes, Files       *int64
}

type sample struct {
	Time            time.Time
	Raw             int64
	Unique, Logical *int64
}

type result struct {
	Scan, Check      string
	Scanned, Checked time.Time
	Snapshots        []snapshot
	History          []sample
	Locks            *int
	Warnings         []string
	Errors           []string
}

type repository struct {
	ID int64
	config
	result
	Active string
}

type store struct {
	*sql.DB
	cipher.AEAD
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

func openStore(dir, key string) (*store, error) {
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
	s := &store{db, aead}
	_, err = db.Exec(`PRAGMA busy_timeout=5000;
 CREATE TABLE IF NOT EXISTS admin(id INTEGER PRIMARY KEY CHECK(id=1), username TEXT NOT NULL, password BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS oidc_owner(id INTEGER PRIMARY KEY CHECK(id=1), issuer TEXT NOT NULL, subject TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS repos(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE NOT NULL, settings BLOB NOT NULL, state BLOB NOT NULL DEFAULT '{}');`)
	if err == nil {
		_, err = s.list()
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// The single row makes simultaneous first logins compete for the same seat.
func (s *store) claimOwner(issuer, subject string) (bool, error) {
	if _, err := s.Exec("INSERT INTO oidc_owner VALUES(1,?,?) ON CONFLICT(id) DO NOTHING", issuer, subject); err != nil {
		return false, err
	}
	var matches bool
	err := s.QueryRow("SELECT issuer=? AND subject=? FROM oidc_owner WHERE id=1", issuer, subject).Scan(&matches)
	return matches, err
}

func (s *store) list() ([]repository, error) {
	rows, err := s.Query("SELECT id,name,settings,state FROM repos ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var repos []repository
	for rows.Next() {
		var r repository
		var name string
		var settings, state []byte
		if err = rows.Scan(&r.ID, &name, &settings, &state); err != nil {
			return nil, err
		}
		plain, err := s.Open(nil, nil, settings, []byte(name))
		if err != nil {
			return nil, fmt.Errorf("cannot decrypt repository %d, check RESTIC_ENCRYPTION_KEY", r.ID)
		}
		if err = json.Unmarshal(plain, &r.config); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(state, &r.result); err != nil {
			return nil, err
		}
		if r.Scan == "" {
			r.Scan = "PENDING"
		}
		repos = append(repos, r)
	}
	return repos, rows.Err()
}

func (s *store) save(tx *sql.Tx, r repository) error {
	b, err := json.Marshal(r.config)
	if err != nil {
		return err
	}
	settings := s.Seal(nil, nil, b, []byte(r.Name))
	state, err := json.Marshal(r.result)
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

func (s *store) change(r repository, remove bool) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if remove {
		_, err = tx.Exec("DELETE FROM repos WHERE id=?", r.ID)
	} else {
		err = s.save(tx, r)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (r repository) Locked() bool { return r.Locks != nil && *r.Locks > 0 }
