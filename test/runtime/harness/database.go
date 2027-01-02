// Package harness runs the built Bloom binary for the runtime checks: an empty
// database, a clean environment, the process and a signed-in client.
package harness

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const postgresImage = "postgres:16-alpine"

// Database is an empty database that the harness made. It never takes the
// address of an existing one, because the checks write accounts with known passwords.
type Database struct {
	Driver, DSN string
	// idFile gets the ID of the container when Docker has made it. Close removes
	// only that one: a name could belong to someone else.
	idFile string
}

// NewDatabase makes a database for "sqlite" or "postgres". A SQLite database is a file in
// the folder. With inMemory, PostgreSQL keeps its files in memory. Call Close also after an error.
func NewDatabase(ctx context.Context, engine, folder string, inMemory bool) (*Database, error) {
	switch engine {
	case "sqlite":
		path := filepath.Join(folder, "bloom.db")
		return &Database{
			Driver: engine,
			DSN:    "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)",
		}, nil
	case "postgres":
		database := &Database{Driver: engine, idFile: filepath.Join(folder, "container-id")}
		return database, database.startPostgres(ctx, inMemory)
	default:
		return &Database{}, fmt.Errorf("unknown database %q", engine)
	}
}

// starting lets one PostgreSQL server be made after the other. Linux gives each container
// as much of the processor as all processes of the checks together. With 16 at once, a
// password hash of Bloom took up to 6.7 seconds on a CI runner, and now less than one.
var starting = make(turns, 1)

type turns chan struct{}

// take waits for a place, and returns the function that gives it back.
func (t turns) take(ctx context.Context) (leave func(), err error) {
	select {
	case t <- struct{}{}:
		return func() { <-t }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for a place to start PostgreSQL: %w", ctx.Err())
	}
}

func (d *Database) startPostgres(ctx context.Context, inMemory bool) error {
	leave, err := starting.take(ctx)
	if err != nil {
		return err
	}
	defer leave()
	// An interrupt must not stop this command halfway: Close could then miss the container.
	run := []string{"run", "-d", "--rm", "--cidfile", d.idFile, "--name", "bloom-workers-" + strings.ToLower(rand.Text())}
	if inMemory {
		run = append(run, "--tmpfs", "/var/lib/postgresql/data")
	}
	run = append(run, "-p", "127.0.0.1::5432", "-e", "POSTGRES_USER=bloom", "-e", "POSTGRES_PASSWORD=bloom",
		"-e", "POSTGRES_DB=bloom", postgresImage)
	if _, err = docker(context.WithoutCancel(ctx), 3*time.Minute, run...); err != nil {
		return err
	}
	container, err := d.container()
	if err != nil {
		return err
	}
	// -h 127.0.0.1 skips the server that only runs the init scripts.
	err = Eventually(ctx, time.Minute, func(ctx context.Context) error {
		_, readyErr := docker(ctx, 10*time.Second, "exec", container,
			"pg_isready", "-q", "-h", "127.0.0.1", "-U", "bloom", "-d", "bloom")
		return readyErr
	})
	if err != nil {
		return fmt.Errorf("PostgreSQL was not ready: %w", err)
	}
	address, err := docker(ctx, 10*time.Second, "port", container, "5432/tcp")
	if err != nil {
		return err
	}
	d.DSN = "postgres://bloom:bloom@" + strings.Fields(address)[0] + "/bloom?sslmode=disable"
	return nil
}

// Another returns a new empty database on the same PostgreSQL server.
func (d *Database) Another(ctx context.Context, name string) (*Database, error) {
	container, err := d.container()
	if err != nil {
		return nil, err
	}
	if _, err := docker(ctx, 20*time.Second, "exec", container, "createdb", "-h", "127.0.0.1", "-U", "bloom", name); err != nil {
		return nil, err
	}
	return &Database{Driver: d.Driver, DSN: strings.Replace(d.DSN, "/bloom?", "/"+name+"?", 1)}, nil
}

// container returns the ID of the container that this run made, or nothing.
func (d *Database) container() (string, error) {
	if d.idFile == "" {
		return "", nil
	}
	id, err := os.ReadFile(d.idFile)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the container ID: %w", err)
	}
	return strings.TrimSpace(string(id)), nil
}

// Close removes the container. The caller removes the folder of a SQLite database.
func (d *Database) Close() error {
	container, err := d.container()
	if err != nil || container == "" {
		return err
	}
	_, err = docker(context.Background(), time.Minute, "rm", "-f", container)
	return err
}

func docker(ctx context.Context, limit time.Duration, arguments ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	output, err := exec.CommandContext(ctx, "docker", arguments...).Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
	}
	if err != nil {
		return "", fmt.Errorf("docker %s: %w", arguments[0], err)
	}
	return string(output), nil
}

// Eventually repeats check until it returns nil, the limit passes or ctx ends. The
// check gets a context that ends with the limit, and a success after it does not
// count. The error has the last reason from before the limit.
func Eventually(ctx context.Context, limit time.Duration, check func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var reason error
	for {
		err := check(ctx)
		if ctx.Err() != nil {
			return fmt.Errorf("after %s: %w", limit, cmp.Or(reason, err, ctx.Err()))
		}
		if err == nil {
			return nil
		}
		reason = err
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
	}
}
