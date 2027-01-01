package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// The trial module exists only in tests. It has a switch, and one worker that sends
// each recorded job to an outside service once, as a real module must do it.

// TrialSchema is the work of the trial module. Its switch is where every switch is.
const TrialSchema = `
CREATE TABLE trial_jobs (id INTEGER PRIMARY KEY, state TEXT NOT NULL, lease_until BIGINT NOT NULL)`

// TrialDependencies adds the trial module to the real list of modules.
func TrialDependencies(pool *sql.DB, address string, lease time.Duration) Dependencies {
	return Dependencies{listModules: func(wiring serviceWiring) []module {
		trial := &trialModule{pool: pool, address: address, lease: lease}
		trial.gate = newModuleGate("trial", wiring.platform.switches, defaultSwitchTimings())
		return append(listModules(wiring), module{
			name: "trial", gate: trial.gate, workers: []worker{{name: "trial sender", run: trial.run}},
		})
	}}
}

type trialModule struct {
	pool    *sql.DB
	address string
	lease   time.Duration
	gate    *moduleGate
}

// run goes on while the database is busy, as every worker of Bloom does. Each other
// failure ends it, so that a test sees it.
func (m *trialModule) run(ctx context.Context) error {
	for {
		err := m.sendNext(ctx)
		passing := errors.Is(err, core.ErrModuleOff) || errors.Is(err, core.ErrDatabaseBusy)
		if err != nil && ctx.Err() == nil && !passing {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (m *trialModule) sendNext(ctx context.Context) error {
	job, err := m.claim(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("claim a job: %w", err)
	}
	sent := false
	err = m.gate.Do(ctx, func(ctx context.Context) error {
		sent = true
		if callErr := m.call(ctx, job); callErr != nil {
			return callErr
		}
		return m.record(ctx, job, "done")
	})
	if !sent {
		// The worker may have been told to stop, and the job must not wait for its lease.
		recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		err = errors.Join(err, m.record(recordCtx, job, "waiting"))
	}
	return err
}

func (m *trialModule) claim(ctx context.Context) (job int, err error) {
	const free = `(state = 'waiting' OR (state = 'running' AND lease_until < $1))`
	now := time.Now()
	err = m.pool.QueryRowContext(ctx, `UPDATE trial_jobs SET state = 'running', lease_until = $2
WHERE id = (SELECT MIN(id) FROM trial_jobs WHERE `+free+`) AND `+free+` RETURNING id`,
		now.UnixMilli(), now.Add(m.lease).UnixMilli()).Scan(&job)
	return job, err
}

func (m *trialModule) call(ctx context.Context, job int) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/jobs/%d", m.address, job), http.NoBody)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusTeapot {
		panic("the trial module panics")
	}
	return response.Body.Close()
}

// record tries again while the database is busy. Otherwise a job that the service has
// would be sent again after its lease. Each try waits for the database itself.
func (m *trialModule) record(ctx context.Context, job int, state string) error {
	for {
		_, err := m.pool.ExecContext(ctx, `UPDATE trial_jobs SET state = $1 WHERE id = $2`, state, job)
		if !errors.Is(err, core.ErrDatabaseBusy) || ctx.Err() != nil {
			return err
		}
	}
}
