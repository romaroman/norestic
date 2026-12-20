package store

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestImport(t *testing.T) {
	db, err := Open(t.TempDir(), "")
	must(t, err)
	defer db.Close()
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	cipher, err := encryption(key)
	must(t, err)
	secret := base64.StdEncoding.EncodeToString(cipher.Seal(nil, nil, []byte("old-password"), nil))
	file := filepath.Join(t.TempDir(), "export.json")
	raw := fmt.Sprintf(`{"version":1,"repositories":[{"name":"old","location":"West","copySet":"Archive","url":"s3:example/bucket","password":%q,"env":{"S3_SECRET_KEY":%q},"scanMinutes":45,"history":[{"time":"2026-10-01T00:00:00Z","raw":234}]}]}`, secret, secret)
	must(t, os.WriteFile(file, []byte(raw), 0600))
	t.Setenv("NORESTIC_LEGACY_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if db.ImportLegacy(file) == nil {
		t.Error("accepted wrong key")
	}
	t.Setenv("NORESTIC_LEGACY_KEY", key)
	must(t, db.ImportLegacy(file))
	if db.ImportLegacy(file) == nil {
		t.Error("overwrote data")
	}
	rows, err := db.List()
	must(t, err)
	if len(rows) != 1 || rows[0].Location != "West" || rows[0].CopySet != "Archive" || rows[0].Password != "old-password" || rows[0].Env["AWS_SECRET_ACCESS_KEY"] != "old-password" || rows[0].History[0].Raw != 234 {
		t.Error("import lost data")
	}
	var b []byte
	must(t, db.db.QueryRow("SELECT settings FROM repos").Scan(&b))
	if bytes.Contains(b, []byte("old-password")) {
		t.Error("plaintext stored")
	}
}
