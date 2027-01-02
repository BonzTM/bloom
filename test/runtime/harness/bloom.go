package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// OwnerPassword signs in the first administrator, "admin".
const OwnerPassword = "plum-orbit-lantern-42-quiet" //nolint:gosec // Fixed value for throwaway databases.

// SecretKey is the BLOOM_SECRET_KEY of each installation.
const SecretKey = "runtime-check-only-0123456789abcdef"

// Bloom is one installation: an address, a database and settings that stay the
// same while different binaries run on them, one after the other.
type Bloom struct {
	URL string
	// Prepare runs in each start, between the migrations and the program.
	Prepare  func(context.Context) error
	evidence string
	settings []string
	process  *exec.Cmd
	done     chan error
}

// Beside returns another installation with the same settings, except for its address
// and its database.
func (b *Bloom) Beside(ctx context.Context, database *Database) (*Bloom, error) {
	address, err := freeAddress(ctx)
	if err != nil {
		return nil, err
	}
	return &Bloom{URL: "http://" + address, evidence: b.evidence, settings: append(slices.Clone(b.settings),
		"BLOOM_HTTP_ADDR="+address, "BLOOM_PUBLIC_URL=http://"+address, "BLOOM_BOOTSTRAP_PASSWORD=",
		"BLOOM_OIDC_REDIRECT_URL=http://"+address+"/api/v1/auth/oidc/callback",
		"BLOOM_DB_DRIVER="+database.Driver, "BLOOM_DB_DSN="+database.DSN)}, nil
}

// MoveTo changes the database of a stopped installation. Its address stays.
func (b *Bloom) MoveTo(database *Database) {
	b.settings = append(b.settings, "BLOOM_DB_DRIVER="+database.Driver, "BLOOM_DB_DSN="+database.DSN)
}

// Command prepares a command of Bloom that the caller runs. It has no terminal.
func (b *Bloom) Command(ctx context.Context, binary string, settings []string, arguments ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, binary, arguments...)
	command.Env = slices.Concat(b.settings, settings)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return command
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

// Dump ends the process so that it writes what each part of it does into server.log.
// It is for a check that has already failed.
func (b *Bloom) Dump() error {
	if b.process == nil {
		return errors.New("bloom does not run")
	}
	process := b.process
	b.process = nil
	if err := process.Process.Signal(syscall.SIGQUIT); err != nil {
		return fmt.Errorf("end bloom with a dump: %w", err)
	}
	select {
	case err := <-b.done:
		if err == nil {
			return errors.New("bloom ended well and without a dump")
		}
		return nil
	case <-time.After(20 * time.Second):
		return errors.Join(errors.New("bloom ignored SIGQUIT"), process.Process.Kill(), <-b.done)
	}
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
		"BLOOM_SECRET_KEY=" + SecretKey, "BLOOM_BOOTSTRAP_PASSWORD=" + OwnerPassword,
		"BLOOM_DB_DRIVER=" + database.Driver, "BLOOM_DB_DSN=" + database.DSN,
	}, settings...)}, nil
}

// taken has each address that an installation of this run got. One that has not
// started yet does not listen, so its port still looks free.
var taken sync.Map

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
		if _, used := taken.LoadOrStore(address, true); used && err == nil {
			err = fmt.Errorf("%s belongs to another installation", address)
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

// Backup writes a backup to a file, as an operator does, and returns how much memory
// the command needed. It may leave nothing in its temporary folder.
func (b *Bloom) Backup(ctx context.Context, binary, file, temporary string) (peak int64, err error) {
	out, err := os.Create(file)
	if err != nil {
		return 0, fmt.Errorf("create the backup: %w", err)
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	return b.BackupTo(ctx, binary, out, temporary)
}

// BackupTo is Backup into a writer. While the writer does not take more, the backup stands
// still with its snapshot open.
func (b *Bloom) BackupTo(ctx context.Context, binary string, out io.Writer, temporary string) (peak int64, err error) {
	backup := exec.CommandContext(ctx, binary, "backup")
	log := new(bytes.Buffer)
	backup.Env = slices.Concat(b.settings, []string{"TMPDIR=" + temporary, "SQLITE_TMPDIR=" + temporary})
	backup.Stdout, backup.Stderr = out, log
	if err = backup.Start(); err != nil {
		return 0, fmt.Errorf("start the backup: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- backup.Wait() }()
	peak, err = watchMemory(backup.Process.Pid, done)
	err = errors.Join(err, os.WriteFile(filepath.Join(b.evidence, "backup.log"), log.Bytes(), 0o600))
	if err != nil {
		return 0, fmt.Errorf("the backup failed, see backup.log: %w", err)
	}
	if peak == 0 {
		return 0, errors.New("the memory of the backup is unknown, because it ended too early or this is not Linux")
	}
	return peak, nil
}

// watchMemory reads the highest use of memory until the process ends. The resource
// usage of an ended process is no help: in Linux it begins with the one of its parent.
func watchMemory(process int, done <-chan error) (peak int64, err error) {
	for {
		select {
		case err := <-done:
			return peak, err
		case <-time.After(5 * time.Millisecond):
		}
		status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", process))
		if err != nil {
			continue // It has just ended, and done says how.
		}
		_, rest, found := strings.Cut(string(status), "VmHWM:")
		if fields := strings.Fields(rest); found && len(fields) > 0 {
			if kib, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
				peak = max(peak, kib*1024)
			}
		}
	}
}

// Start applies the migrations of a binary, runs it and waits until it is ready.
// More settings count for this start only, before the ones of the installation.
func (b *Bloom) Start(ctx context.Context, binary string, settings ...string) error {
	if err := b.Migrate(ctx, binary); err != nil {
		return err
	}
	if b.Prepare != nil {
		if err := b.Prepare(ctx); err != nil {
			return fmt.Errorf("prepare the start: %w", err)
		}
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

// Runs reports whether Start had success, and nothing has ended the process on purpose since.
func (b *Bloom) Runs() bool { return b.process != nil }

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
