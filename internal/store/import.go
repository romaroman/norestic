package store

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

// Spring stored base64(nonce || ciphertext || tag) for sensitive values only.
func legacySecret(s, key string) (string, error) {
	if key == "" || s == "" {
		return s, nil
	}
	k, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return "", err
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", errors.New("invalid encrypted legacy value")
	}
	plain, err := aead.Open(nil, nil, b, nil)
	return string(plain), err
}

func (s *Store) ImportLegacy(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var export struct {
		Version      int
		Repositories []monitor.Repository
	}
	if err = json.Unmarshal(raw, &export); err != nil {
		return err
	}
	if export.Version != 1 || len(export.Repositories) == 0 {
		return errors.New("expected a nonempty export from deploy/export.sql")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err = tx.QueryRow("SELECT count(*) FROM repos").Scan(&n); err != nil {
		return err
	}
	if n != 0 {
		return errors.New("import requires an empty repository list")
	}
	keys := map[string]string{
		"S3_ACCESS_KEY": "AWS_ACCESS_KEY_ID", "S3_SECRET_KEY": "AWS_SECRET_ACCESS_KEY", "S3_REGION": "AWS_DEFAULT_REGION",
		"REST_USERNAME": "RESTIC_REST_USERNAME", "REST_PASSWORD": "RESTIC_REST_PASSWORD",
		"AZURE_ACCOUNT_NAME": "AZURE_ACCOUNT_NAME", "AZURE_ACCOUNT_KEY": "AZURE_ACCOUNT_KEY", "AZURE_ENDPOINT_SUFFIX": "AZURE_ENDPOINT_SUFFIX",
	}
	key, ok := os.LookupEnv("NORESTIC_LEGACY_KEY")
	if !ok {
		return errors.New("set NORESTIC_LEGACY_KEY to the old key or explicitly empty for plaintext")
	}
	for i, r := range export.Repositories {
		r.ID = 0
		if r.Location == "" {
			r.Location = "Default"
		}
		export.Repositories[i].Location = r.Location
		r.Password, err = legacySecret(r.Password, key)
		if err != nil {
			return fmt.Errorf("legacy password decryption failed: %w", err)
		}
		props := r.Env
		r.Env = map[string]string{}
		for k, v := range props {
			name, ok := keys[k]
			if !ok {
				return fmt.Errorf("unsupported legacy option %q, migrate it to mounted configuration before importing", k)
			}
			switch k {
			case "S3_ACCESS_KEY", "S3_SECRET_KEY", "REST_PASSWORD", "AZURE_ACCOUNT_KEY":
				v, err = legacySecret(v, key)
				if err != nil {
					return err
				}
			}
			r.Env[name] = v
		}
		if err = r.Validate(0, export.Repositories[:i]); err != nil {
			return err
		}
		r.Scanned = time.Time{}
		if r.Scan == "IN_PROGRESS" {
			r.Scan = "PENDING"
		}
		if r.Check == "IN_PROGRESS" {
			r.Check = ""
		}
		r.Warnings = r.Config.RetentionWarnings(r.Snapshots, time.Now())
		if err = s.save(tx, r); err != nil {
			return err
		}
	}
	return tx.Commit()
}
