package store

import (
	"database/sql"
	"errors"
)

// The single row makes simultaneous first logins compete for the same seat.
func (s *Store) ClaimOwner(issuer, subject string) (bool, error) {
	if _, err := s.db.Exec("INSERT INTO oidc_owner VALUES(1,?,?) ON CONFLICT(id) DO NOTHING", issuer, subject); err != nil {
		return false, err
	}
	var matches bool
	err := s.db.QueryRow("SELECT issuer=? AND subject=? FROM oidc_owner WHERE id=1", issuer, subject).Scan(&matches)
	return matches, err
}

// Admin returns an empty hash until local setup is complete.
func (s *Store) Admin() (name string, hash []byte, err error) {
	err = s.db.QueryRow("SELECT username,password FROM admin WHERE id=1").Scan(&name, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, nil
	}
	return
}

func (s *Store) CreateAdmin(name string, hash []byte) error {
	_, err := s.db.Exec("INSERT INTO admin VALUES(1,?,?)", name, hash)
	return err
}

func (s *Store) ChangePassword(hash []byte) error {
	_, err := s.db.Exec("UPDATE admin SET password=? WHERE id=1", hash)
	return err
}
