package db_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// dbFault says what happens to one write.
type dbFault string

const (
	// faultStop ends the process right after the write.
	faultStop dbFault = "stop after"
	// faultLost stores the write, and the answer does not arrive.
	faultLost dbFault = "lost answer of"
	// faultNever drops the connection before the write arrives.
	faultNever dbFault = "never arrived"
	// faultLate stores the write some time after the connection dropped.
	faultLate dbFault = "late arrival of"
)

var (
	errConnectionLost = errors.New("connection lost")
	errProcessStopped = errors.New("the process has stopped")
	writePattern      = regexp.MustCompile(`(?i)\b(INSERT INTO|UPDATE|DELETE FROM)\b`)
)

// faultPlan breaks one write: the one with the number at, or the transaction that
// has the text match. A stopped process does nothing any more.
type faultPlan struct {
	mu      sync.Mutex
	fault   dbFault
	at      int
	match   string
	next    *faultPlan // It starts to count when this one is done.
	count   int
	hit     bool
	stopped bool
}

func (p *faultPlan) done() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hit && (p.next == nil || p.next.hit)
}

func (p *faultPlan) dead() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopped || (p.next != nil && p.next.stopped)
}

// write returns the fault of this write, if it has one.
func (p *faultPlan) write(statements string) dbFault {
	p.mu.Lock()
	defer p.mu.Unlock()
	current := p
	if p.hit {
		if current = p.next; current == nil || current.hit {
			return ""
		}
	}
	current.count++
	if current.count != current.at && (current.match == "" || !strings.Contains(statements, current.match)) {
		return ""
	}
	current.hit, current.stopped = true, current.fault == faultStop
	return current.fault
}

// onFaultyPool runs work on a pool over the connections of a healthy one, and then
// gives those back.
func onFaultyPool(t *testing.T, healthy *sql.DB, plan *faultPlan, work func(*sql.DB)) {
	t.Helper()
	pool := sql.OpenDB(faultyConnector{healthy, plan})
	defer func() {
		if err := pool.Close(); err != nil {
			t.Errorf("close the faulty pool: %v", err)
		}
	}()
	work(pool)
}

type faultyConnector struct {
	healthy *sql.DB
	plan    *faultPlan
}

func (c faultyConnector) Driver() driver.Driver { return c.healthy.Driver() }

func (c faultyConnector) Connect(ctx context.Context) (driver.Conn, error) {
	if c.plan.dead() {
		return nil, errProcessStopped
	}
	borrowed, err := c.healthy.Conn(ctx)
	if err != nil {
		return nil, err
	}
	conn := &faultyConn{borrowed: borrowed, plan: c.plan}
	err = borrowed.Raw(func(raw any) error {
		var ok bool
		if conn.raw, ok = raw.(rawConn); !ok {
			return errors.New("the driver lacks a context interface")
		}
		return nil
	})
	return conn, err
}

type rawConn interface {
	driver.Conn
	driver.ExecerContext
	driver.QueryerContext
	driver.ConnBeginTx
}

type faultyConn struct {
	borrowed *sql.Conn
	raw      rawConn
	plan     *faultPlan
	inTx     bool
	text     string // The statements of the open transaction.
	broken   bool
	late     chan struct{} // It closes when a late write has arrived.
}

func (c *faultyConn) IsValid() bool { return !c.broken && !c.plan.dead() }

func (c *faultyConn) CheckNamedValue(value *driver.NamedValue) error {
	if checker, ok := c.raw.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(value)
	}
	return driver.ErrSkip
}

func (c *faultyConn) Prepare(query string) (driver.Stmt, error) { return c.raw.Prepare(query) }
func (c *faultyConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

// Close gives a connection back, or ends it with its open transaction.
func (c *faultyConn) Close() error {
	if c.late != nil {
		<-c.late
	}
	if c.broken || c.inTx {
		_ = c.borrowed.Raw(func(any) error { return driver.ErrBadConn }) //nolint:errcheck // It always fails: that closes the connection.
		return nil
	}
	return c.borrowed.Close()
}

func (c *faultyConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	if err := c.usable(); err != nil {
		return nil, err
	}
	tx, err := c.raw.BeginTx(ctx, options)
	c.inTx, c.text = err == nil, ""
	return &faultyTx{c, tx}, err
}

func (c *faultyConn) usable() error {
	if c.plan.dead() {
		return errProcessStopped
	}
	if c.broken {
		return errConnectionLost
	}
	return nil
}

func (c *faultyConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.usable(); err != nil {
		return nil, err
	}
	c.text += query
	return c.raw.QueryContext(ctx, query, args)
}

func (c *faultyConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (result driver.Result, err error) {
	if err = c.usable(); err != nil {
		return nil, err
	}
	exec := func() error { result, err = c.raw.ExecContext(ctx, query, args); return err }
	switch {
	case strings.HasPrefix(query, "BEGIN"):
		c.inTx, c.text = true, ""
		return result, exec()
	case query == "ROLLBACK":
		c.inTx = false
		return result, exec()
	case query == "COMMIT":
		err = c.store(c.text, exec)
		c.inTx = c.inTx && err != nil
		return result, err
	case c.inTx || !writePattern.MatchString(query):
		c.text += query
		return result, exec()
	default:
		err = c.store(query, exec)
		return result, err
	}
}

// store runs one write with the fault that the plan has for it.
func (c *faultyConn) store(statements string, write func() error) error {
	if !writePattern.MatchString(statements) {
		return write()
	}
	fault := c.plan.write(statements)
	if fault == "" {
		return write()
	}
	if fault == faultNever {
		return errConnectionLost
	}
	if fault == faultLate {
		c.broken, c.late = true, make(chan struct{})
		time.AfterFunc(300*time.Millisecond, func() { _ = write(); close(c.late) }) //nolint:errcheck // The checks read the result.
		return errConnectionLost
	}
	if err := write(); err != nil {
		return err
	}
	c.inTx = false
	return errConnectionLost
}

type faultyTx struct {
	conn *faultyConn
	tx   driver.Tx
}

func (t *faultyTx) Commit() error {
	if err := t.conn.usable(); err != nil {
		return err
	}
	err := t.conn.store(t.conn.text, t.tx.Commit)
	if err == nil {
		t.conn.inTx = false
	} else {
		t.conn.broken = true
	}
	return err
}

func (t *faultyTx) Rollback() error {
	if err := t.conn.usable(); err != nil {
		return err
	}
	t.conn.inTx = false
	return t.tx.Rollback()
}
