package restic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"syscall"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

var snapshotID = regexp.MustCompile("^[a-f0-9]{64}$")

func ValidID(id string) bool { return snapshotID.MatchString(id) }

type Client struct {
	Binary  string
	Timeout time.Duration
}

func (cli Client) run(ctx context.Context, c monitor.Config, out io.Writer, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, cli.Timeout)
	defer cancel()
	op := args[0]
	if op != "unlock" {
		args = append([]string{"--no-lock"}, args...)
	}
	cmd := exec.CommandContext(ctx, cli.Binary, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	for _, k := range []string{"PATH", "HOME", "TMPDIR", "TZ", "RCLONE_CONFIG", "SSH_AUTH_SOCK", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "RESTIC_REPOSITORY="+c.URL, "RESTIC_PASSWORD="+c.Password)
	for k, v := range c.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		// Backend stderr can include passwords and private paths.
		return fmt.Errorf("restic %s: %w", op, err)
	}
	return nil
}

func (cli Client) read(ctx context.Context, c monitor.Config, dest any, args ...string) error {
	var b bytes.Buffer
	if err := cli.run(ctx, c, &b, append(args, "--json")...); err != nil {
		return err
	}
	if json.Unmarshal(b.Bytes(), dest) != nil {
		return fmt.Errorf("invalid restic %s response", args[0])
	}
	return nil
}

func (cli Client) Check(ctx context.Context, c monitor.Config) error {
	return cli.run(ctx, c, io.Discard, "check", "--read-data")
}

func (cli Client) Unlock(ctx context.Context, c monitor.Config) error {
	return cli.run(ctx, c, io.Discard, "unlock")
}

func (cli Client) Dump(ctx context.Context, c monitor.Config, id string, dst io.Writer) error {
	if !ValidID(id) {
		return errors.New("expected a full snapshot ID")
	}
	return cli.run(ctx, c, dst, "dump", id, "/")
}
