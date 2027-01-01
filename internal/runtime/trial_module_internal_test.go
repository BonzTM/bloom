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

// TrialSchema is the switch and the work of the trial module.
const TrialSchema = `
CREATE TABLE trial_switch (is_on INTEGER NOT NULL, change BIGINT NOT NULL);
INSERT INTO trial_switch (is_on, change) VALUES (0, 0);
CREATE TABLE trial_jobs (id INTEGER PRIMARY KEY, state TEXT NOT NULL, lease_until BIGINT NOT NULL)`

// TrialSettle is how long the answer to a switch waits.
func TrialSettle() time.Duration { return defaultSwitchTimings().settle }

// TrialDependencies adds the trial module to the real list of modules.
func TrialDependencies(pool *sql.DB, address string, lease time.Duration) Dependencies {
	trial := &trialModule{pool: pool, address: address, lease: lease}
	trial.gate = newModuleGate("trial", trial, defaultSwitchTimings())
	return Dependencies{listModules: func(wiring serviceWiring) []module {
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

func (m *trialModule) ModuleState(ctx context.Context, _ string) (core.ModuleState, error) {
	var on, change int64
	err := m.pool.QueryRowContext(ctx, `SELECT is_on, change FROM trial_switch`).Scan(&on, &change)
	return core.ModuleState{On: on == 1, Change: change}, err
}

func (m *trialModule) run(ctx context.Context) error {
	for {
		if err := m.sendNext(ctx); err != nil && ctx.Err() == nil && !errors.Is(err, core.ErrModuleOff) {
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

func (m *trialModule) record(ctx context.Context, job int, state string) error {
	_, err := m.pool.ExecContext(ctx, `UPDATE trial_jobs SET state = $1 WHERE id = $2`, state, job)
	return err
}
