package harness

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

// OwnerPassword signs in the first administrator, "admin".
const OwnerPassword = "plum-orbit-lantern-42-quiet" //nolint:gosec // Fixed value for throwaway databases.

// Bloom is one installation: an address, a database and settings that stay the
// same while different binaries run on them, one after the other.
type Bloom struct {
	URL      string
	evidence string
	settings []string
	process  *exec.Cmd
	done     chan error
}

// Running tells whether Bloom was started and not ended.
func (b *Bloom) Running() bool { return b.process != nil }

// Kill ends the process at once, as a crash or a lost machine does.
func (b *Bloom) Kill() error {
	if b.process == nil {
		return nil
	}
	process := b.process
	b.process = nil
	if err := process.Process.Kill(); err != nil {
		return fmt.Errorf("kill bloom: %w", err)
	}
	if err := <-b.done; err == nil {
		return errors.New("bloom ended by itself before the kill")
	}
	return nil
}

// NewBloom prepares an installation. Settings are
// environment variables, and Bloom gets no others.
func NewBloom(ctx context.Context, database *Database, evidence string, settings ...string) (*Bloom, error) {
	address, err := freeAddress(ctx)
	if err != nil {
		return nil, err
	}
	return &Bloom{URL: "http://" + address, evidence: evidence, settings: append([]string{
		"BLOOM_HTTP_ADDR=" + address, "BLOOM_PUBLIC_URL=http://" + address,
		"BLOOM_OIDC_REDIRECT_URL=http://" + address + "/api/v1/auth/oidc/callback", "BLOOM_SESSION_COOKIE_SECURE=false",
		"BLOOM_SECRET_KEY=runtime-check-only-0123456789abcdef", "BLOOM_BOOTSTRAP_PASSWORD=" + OwnerPassword,
		"BLOOM_DB_DRIVER=" + database.Driver, "BLOOM_DB_DSN=" + database.DSN,
	}, settings...)}, nil
}

// freeAddress returns an address that is free and stays free while Bloom is stopped:
// the kernel never gives a port below its own range to somebody who asks for any.
func freeAddress(ctx context.Context) (string, error) {
	var last error
	for range 20 {
		address := fmt.Sprintf("127.0.0.1:%d", 20000+rand.IntN(12000)) //nolint:gosec // A port is no secret.
		listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
		if err == nil {
			err = listener.Close()
		}
		if err == nil {
			return address, nil
		}
		last = err
	}
	return "", fmt.Errorf("find a free port: %w", last)
}

// Migrate applies the migrations of a binary, which is the first step of each start.
func (b *Bloom) Migrate(ctx context.Context, binary string) error {
	migrate := exec.CommandContext(ctx, binary, "-migrate")
	if err := b.run(migrate, "migrate.log", nil); err != nil {
		return err
	}
	if err := migrate.Wait(); err != nil {
		return fmt.Errorf("the migration failed, see migrate.log: %w", err)
	}
	return nil
}

// Start applies the migrations of a binary, runs it and waits until it is ready.
// More settings count for this start only, before the ones of the installation.
func (b *Bloom) Start(ctx context.Context, binary string, settings ...string) error {
	if err := b.Migrate(ctx, binary); err != nil {
		return err
	}
	process := exec.Command(binary) //nolint:noctx // Stop ends it, not a context.
	if err := b.run(process, "server.log", settings); err != nil {
		return err
	}
	b.process, b.done = process, make(chan error, 1)
	go func() { b.done <- process.Wait() }()
	return b.waitReady(ctx)
}

// run starts a command with nothing but the settings of this installation, so a
// variable of the developer cannot name a real server.
func (b *Bloom) run(command *exec.Cmd, log string, more []string) error {
	file, err := os.OpenFile(filepath.Join(b.evidence, log), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", log, err)
	}
	// The last value of a variable counts.
	command.Env, command.Stdout, command.Stderr = slices.Concat(b.settings, more), file, file
	// Ctrl-C reaches only the harness, which then stops Bloom itself.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := errors.Join(command.Start(), file.Close()); err != nil {
		return fmt.Errorf("start bloom: %w", err)
	}
	return nil
}

func (b *Bloom) waitReady(ctx context.Context) error {
	err := Eventually(ctx, 30*time.Second, func(ctx context.Context) error { return b.Get(ctx, http.StatusOK, "/readyz") })
	if err != nil {
		return fmt.Errorf("bloom was not ready, see server.log: %w", err)
	}
	return nil
}

// Get reads a path without a session. Another status is an error.
func (b *Bloom) Get(ctx context.Context, status int, path string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, b.URL+path, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	if response.StatusCode != status {
		err = fmt.Errorf("%s answers %d", path, response.StatusCode)
	}
	return errors.Join(err, response.Body.Close())
}

// Stop ends the process as an operator does, and kills it when it does not stop.
func (b *Bloom) Stop() error {
	if b.process == nil {
		return nil
	}
	process := b.process
	b.process = nil
	if err := process.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("stop bloom: %w", err)
	}
	select {
	case err := <-b.done:
		if err != nil {
			return fmt.Errorf("bloom did not end cleanly, see server.log: %w", err)
		}
		return nil
	case <-time.After(20 * time.Second):
		return errors.Join(errors.New("bloom ignored SIGTERM"), process.Process.Kill(), <-b.done)
	}
}
