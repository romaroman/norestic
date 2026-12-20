package restic

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

func TestDumpRequiresFullID(t *testing.T) {
	cli := Client{Binary: "unused", Timeout: time.Second}
	if err := cli.Dump(t.Context(), monitor.Config{}, "abcdef01", io.Discard); err == nil || !strings.Contains(err.Error(), "full snapshot ID") {
		t.Fatal("short ID reached the CLI")
	}
}

func TestProcessIsolation(t *testing.T) {
	t.Setenv("OIDC_CLIENT_SECRET", "must-not-be-inherited")
	script := filepath.Join(t.TempDir(), "restic")
	err := os.WriteFile(script, []byte(`#!/bin/sh
test -z "$OIDC_CLIENT_SECRET" || exit 1
test "$RESTIC_PASSWORD" = "sample-password" || exit 2
case "$*" in
  "--no-lock check --read-data") exit 0 ;;
  unlock) echo "private backend output" >&2; exit 3 ;;
  *) exit 4 ;;
esac
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	cli := Client{Binary: script, Timeout: 5 * time.Second}
	cfg := monitor.Config{Password: "sample-password"}
	if err := cli.Check(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if err := cli.Unlock(t.Context(), cfg); err == nil || err.Error() != "restic unlock: exit status 3" {
		t.Errorf("unexpected public error %v", err)
	}
}
