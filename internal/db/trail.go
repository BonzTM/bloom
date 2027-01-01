package db

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db/postgres"
	"github.com/BonzTM/bloom/internal/db/sqlite"
)

// maxTrailSteps bounds one read. The newest steps win. Only a person who approves a
// request again and again can add so many.
const maxTrailSteps = 5000

// trailStepWriter records a step with the queries of one engine. A store that changes
// a request uses the one of its transaction, so a step is there when the change is.
type trailStepWriter func(ctx context.Context, requestID string, step core.TrailStep) error

func sqliteTrailWriter(q *sqlite.Queries) trailStepWriter {
	return func(ctx context.Context, requestID string, step core.TrailStep) error {
		row, err := newTrailRow(requestID, step)
		if err != nil {
			return err
		}
		return wrapDB("record trail step", q.RecordTrailStep(ctx, sqlite.RecordTrailStepParams{
			ID: row.ID, RequestID: row.RequestID, Step: row.Step, OccurredAt: formatSQLiteTime(row.OccurredAt), Failure: row.Failure,
			ConnectionKind: row.ConnectionKind, ConnectionID: row.ConnectionID, ConnectionName: row.ConnectionName,
		}))
	}
}

func postgresTrailWriter(q *postgres.Queries) trailStepWriter {
	return func(ctx context.Context, requestID string, step core.TrailStep) error {
		row, err := newTrailRow(requestID, step)
		if err != nil {
			return err
		}
		return wrapDB("record trail step", q.RecordTrailStep(ctx, postgres.RecordTrailStepParams(row)))
	}
}

func newTrailRow(requestID string, step core.TrailStep) (postgres.TrailStep, error) {
	if !core.ValidID(requestID) || !step.Name.Valid() || step.At == nil || step.At.IsZero() ||
		step.Failure != "" && !step.Failure.Valid() {
		return postgres.TrailStep{}, core.ErrInvalidArgument
	}
	id, err := core.NewID()
	if err != nil {
		return postgres.TrailStep{}, fmt.Errorf("create trail step id: %w", err)
	}
	row := postgres.TrailStep{
		ID: id, RequestID: nullableText(requestID), Step: string(step.Name),
		OccurredAt: core.NormalizeTime(*step.At), Failure: string(step.Failure),
	}
	if step.Connection != nil {
		row.ConnectionKind, row.ConnectionID, row.ConnectionName = string(step.Connection.Kind), step.Connection.ID, step.Connection.Name
	}
	return row, nil
}

type trail struct {
	list func(ctx context.Context, requestIDs []byte) ([]postgres.ListTrailStepsRow, error)
}

// NewTrailStore constructs the reader of recorded steps for one engine.
func NewTrailStore(pool *sql.DB, driver config.Driver) (core.TrailReader, error) {
	switch driver {
	case config.DriverSQLite:
		return trail{list: sqliteTrailSteps(sqliteQueries(pool))}, nil
	case config.DriverPostgres:
		q := postgres.New(pool)
		return trail{list: func(ctx context.Context, requestIDs []byte) ([]postgres.ListTrailStepsRow, error) {
			return q.ListTrailSteps(ctx, postgres.ListTrailStepsParams{RequestIdsJson: requestIDs, RowLimit: maxTrailSteps})
		}}, nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}

func sqliteTrailSteps(q *sqlite.Queries) func(context.Context, []byte) ([]postgres.ListTrailStepsRow, error) {
	return func(ctx context.Context, requestIDs []byte) ([]postgres.ListTrailStepsRow, error) {
		rows, err := q.ListTrailSteps(ctx, sqlite.ListTrailStepsParams{RequestIdsJson: string(requestIDs), RowLimit: maxTrailSteps})
		if err != nil {
			return nil, err
		}
		result := make([]postgres.ListTrailStepsRow, 0, len(rows))
		for _, row := range rows {
			at, err := parseSQLiteTime(row.OccurredAt)
			if err != nil {
				return nil, err
			}
			result = append(result, postgres.ListTrailStepsRow{
				RequestID: row.RequestID, Step: row.Step, OccurredAt: at, Failure: row.Failure,
				ConnectionKind: row.ConnectionKind, ConnectionID: row.ConnectionID, ConnectionName: row.ConnectionName,
			})
		}
		return result, nil
	}
}

func (s trail) RecordedSteps(ctx context.Context, requestIDs []string) (map[string][]core.TrailStep, error) {
	steps := make(map[string][]core.TrailStep, len(requestIDs))
	if len(requestIDs) == 0 {
		return steps, nil
	}
	encoded, err := json.Marshal(requestIDs)
	if err != nil {
		return nil, fmt.Errorf("encode request ids: %w", err)
	}
	newestFirst, err := s.list(ctx, encoded)
	if err != nil {
		return nil, fmt.Errorf("list trail steps: %w", err)
	}
	for _, row := range newestFirst {
		if step, known := trailStep(row); known {
			steps[row.RequestID.String] = append(steps[row.RequestID.String], step)
		}
	}
	for _, list := range steps {
		slices.SortStableFunc(list, func(a, b core.TrailStep) int {
			return cmp.Or(a.At.Compare(*b.At), cmp.Compare(a.Name.Order(), b.Name.Order()))
		})
	}
	return steps, nil
}

// trailStep skips a step of a later version, and keeps a step whose failure or
// connection it does not know.
func trailStep(row postgres.ListTrailStepsRow) (core.TrailStep, bool) {
	at := core.NormalizeTime(row.OccurredAt)
	step := core.TrailStep{Name: core.TrailStepName(row.Step), At: &at, Failure: core.TrailFailure(row.Failure)}
	if step.Failure != "" && !step.Failure.Valid() {
		step.Failure = core.TrailInternal
	}
	if kind := core.ConnectionKind(row.ConnectionKind); kind.Valid() {
		step.Connection = &core.Connection{Kind: kind, ID: row.ConnectionID, Name: row.ConnectionName}
	}
	return step, step.Name.Valid()
}

// trailWriter writes in the transaction of a change to a request.
func (s *requests) trailWriter(tx *sql.Tx) trailStepWriter {
	if s.sqlite != nil {
		return sqliteTrailWriter(s.sqlite.WithTx(tx))
	}
	return postgresTrailWriter(s.postgres.WithTx(tx))
}

// keepKnownSteps records the times that a request holds and the next change overwrites.
// They are missing when an older binary made the request or changed it.
func (s *requests) keepKnownSteps(ctx context.Context, tx *sql.Tx, id string) error {
	request, err := s.requestInTransaction(ctx, tx, id)
	if errors.Is(err, core.ErrNotFound) {
		return nil // The change itself finds that out.
	}
	if err != nil {
		return err
	}
	for _, step := range core.KnownRequestSteps(request) {
		if step.At == nil {
			continue
		}
		recorded, err := s.countStepsAt(ctx, tx, id, step)
		if err != nil {
			return fmt.Errorf("find trail step: %w", err)
		}
		if recorded > 0 {
			continue
		}
		if err := s.trailWriter(tx)(ctx, id, step); err != nil {
			return err
		}
	}
	return nil
}

func (s *requests) countStepsAt(ctx context.Context, tx *sql.Tx, id string, step core.TrailStep) (int64, error) {
	if s.sqlite != nil {
		return s.sqlite.WithTx(tx).CountTrailStepsAt(ctx, sqlite.CountTrailStepsAtParams{
			RequestID: nullableText(id), Step: string(step.Name), OccurredAt: formatSQLiteTime(*step.At),
		})
	}
	return s.postgres.WithTx(tx).CountTrailStepsAt(ctx, postgres.CountTrailStepsAtParams{
		RequestID: nullableText(id), Step: string(step.Name), OccurredAt: core.NormalizeTime(*step.At),
	})
}

// recordChange writes the message about a change of a request, and its step.
func (s *requests) recordChange(ctx context.Context, tx *sql.Tx, name core.TrailStepName, event core.RequestEvent) error {
	if err := s.insertNotificationEvent(ctx, tx, event); err != nil {
		return err
	}
	return s.trailWriter(tx)(ctx, event.RequestID, eventStep(name, event))
}

// recordCreation writes a step for each event of a new request.
func recordCreation(ctx context.Context, write trailStepWriter, events []core.RequestEvent) error {
	for _, event := range events {
		name := core.StepRequested
		if event.Type == core.RequestEventApproved {
			name = core.StepApproved
		}
		if err := write(ctx, event.RequestID, eventStep(name, event)); err != nil {
			return err
		}
	}
	return nil
}

func eventStep(name core.TrailStepName, event core.RequestEvent) core.TrailStep {
	at := event.At
	return core.TrailStep{Name: name, At: &at, Failure: event.Failure, Connection: event.Connection}
}

// transitionStep names the step of a change that TransitionRequest can make.
func transitionStep(to core.RequestStatus) core.TrailStepName {
	switch to {
	case core.RequestApproved:
		return core.StepApproved
	case core.RequestDeclined:
		return core.StepDeclined
	case core.RequestAvailable:
		return core.StepAvailable
	default:
		return core.StepFailed
	}
}
