package db_test

import (
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// healthSteps records checks of one new connection, at seconds after start.
type healthSteps struct {
	t     *testing.T
	store core.ConnectionHealthStore
	id    string
	start time.Time
}

func (h healthSteps) at(seconds int) time.Time {
	return h.start.Add(time.Duration(seconds) * time.Second)
}

func (h healthSteps) record(seconds int, failure core.ConnectionFailure) (core.ConnectionHealth, bool) {
	h.t.Helper()
	return h.recordLate(seconds, seconds, failure)
}

// recordLate stores a check that started at one second and ended at another.
func (h healthSteps) recordLate(started, ended int, failure core.ConnectionFailure) (core.ConnectionHealth, bool) {
	h.t.Helper()
	health, recorded, err := h.store.RecordConnectionCheck(h.t.Context(), core.ConnectionCheck{
		Kind: core.ConnectionMediaServer, ID: h.id, At: h.at(started), WrittenAt: h.at(ended), Failure: failure,
	})
	if err != nil {
		h.t.Fatalf("RecordConnectionCheck: %v", err)
	}
	return health, recorded
}

func (h healthSteps) stored() (core.ConnectionHealth, bool) {
	h.t.Helper()
	values, err := h.store.ListConnectionHealth(h.t.Context())
	if err != nil {
		h.t.Fatalf("ListConnectionHealth: %v", err)
	}
	for _, value := range values {
		if value.ID == h.id {
			return value, true
		}
	}
	return core.ConnectionHealth{}, false
}

func (h healthSteps) wantSince(seconds int, failure core.ConnectionFailure) {
	h.t.Helper()
	got, _ := h.stored()
	if got.FailedSince == nil || !got.FailedSince.Equal(h.at(seconds)) || got.Failure != failure {
		h.t.Errorf("stored = %+v, want %q since second %d", got, failure, seconds)
	}
}

func runConnectionHealthEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	store, err := db.NewConnectionHealthStore(pool, driver)
	if err != nil {
		t.Fatalf("NewConnectionHealthStore: %v", err)
	}
	start := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	for name, test := range map[string]func(healthSteps){
		"the first failure keeps its time until an answer": testFirstFailureKeepsItsTime,
		"an older check changes nothing":                   testOlderCheckChangesNothing,
		"replicas at the same time keep the first failure": testReplicasKeepFirstFailure,
		"a wrong clock does not block later checks":        testWrongClockDoesNotBlock,
		"a forgotten connection is gone":                   testForgottenConnection,
		"invalid checks are refused":                       testInvalidConnectionChecks,
	} {
		t.Run("connection health: "+name, func(t *testing.T) {
			test(healthSteps{t: t, store: store, id: mustID(t), start: start})
		})
	}
}

func testFirstFailureKeepsItsTime(h healthSteps) {
	h.record(0, "")
	h.record(30, core.ConnectionUnreachable)
	h.record(60, core.ConnectionUnauthorized)
	h.record(90, core.ConnectionUnauthorized)
	h.wantSince(30, core.ConnectionUnauthorized)
	if got, _ := h.stored(); got.AnsweredAt == nil || !got.AnsweredAt.Equal(h.at(0)) || !got.CheckedAt.Equal(h.at(90)) {
		h.t.Errorf("stored = %+v, want answered at 0 and checked at 90", got)
	}
	if got, recorded := h.record(120, ""); !recorded || got.FailedSince != nil || got.Failure != "" {
		h.t.Errorf("after an answer = %+v, %t", got, recorded)
	}
	h.record(150, core.ConnectionUnreachable)
	h.wantSince(150, core.ConnectionUnreachable)
}

func testOlderCheckChangesNothing(h healthSteps) {
	h.record(40, "")
	if _, recorded := h.record(30, core.ConnectionUnreachable); recorded {
		h.t.Error("a check that started earlier replaced a newer one")
	}
	if got, _ := h.stored(); got.FailedSince != nil || !got.CheckedAt.Equal(h.at(40)) {
		h.t.Errorf("stored = %+v, want the answer at 40", got)
	}
	// A check that takes long ends after others that started more than a minute later.
	h.record(90, core.ConnectionUnreachable)
	h.record(120, core.ConnectionUnreachable)
	if _, recorded := h.recordLate(50, 125, ""); recorded {
		h.t.Error("a late answer from before the outage cleared the failure")
	}
	h.wantSince(90, core.ConnectionUnreachable)
}

func testReplicasKeepFirstFailure(h healthSteps) {
	h.record(0, core.ConnectionUnreachable)
	var replicas sync.WaitGroup
	for second := range 20 {
		replicas.Go(func() {
			_, _, err := h.store.RecordConnectionCheck(h.t.Context(), core.ConnectionCheck{
				Kind: core.ConnectionMediaServer, ID: h.id, At: h.at(second + 1), WrittenAt: h.at(second + 1), Failure: core.ConnectionUnreachable,
			})
			if err != nil {
				h.t.Errorf("RecordConnectionCheck: %v", err)
			}
		})
	}
	replicas.Wait()
	h.wantSince(0, core.ConnectionUnreachable)
	if got, _ := h.stored(); !got.CheckedAt.Equal(h.at(20)) {
		h.t.Errorf("checked at %s, want the newest check", got.CheckedAt)
	}
}

func testWrongClockDoesNotBlock(h healthSteps) {
	h.record(24*3600, core.ConnectionUnreachable)
	if _, recorded := h.record(0, core.ConnectionUnreachable); !recorded {
		h.t.Fatal("a stored time of tomorrow refused the check of today")
	}
	h.wantSince(0, core.ConnectionUnreachable)
	// AC-3 gives an answer 2 minutes to show, also after a small correction.
	h.record(4*60, core.ConnectionUnreachable)
	if got, recorded := h.record(30, ""); !recorded || got.FailedSince != nil {
		h.t.Errorf("after a correction by 4 minutes the answer gave %+v, %t", got, recorded)
	}
	// Two replicas whose clocks differ a little keep the order of their checks.
	h.record(50, "")
	if _, recorded := h.record(20, core.ConnectionUnreachable); recorded {
		h.t.Error("a check 30 seconds older replaced a newer one")
	}
}

func testForgottenConnection(h healthSteps) {
	h.record(0, "")
	if err := h.store.ForgetConnection(h.t.Context(), core.ConnectionDownloadManager, h.id); err != nil {
		h.t.Fatal(err)
	}
	if _, found := h.stored(); !found {
		h.t.Error("forgetting another kind removed the connection")
	}
	if err := h.store.ForgetConnection(h.t.Context(), core.ConnectionMediaServer, h.id); err != nil {
		h.t.Fatal(err)
	}
	if _, found := h.stored(); found {
		h.t.Error("the forgotten connection is still stored")
	}
}

func testInvalidConnectionChecks(h healthSteps) {
	valid := core.ConnectionCheck{Kind: core.ConnectionMediaServer, ID: h.id, At: h.start, WrittenAt: h.start}
	for name, change := range map[string]func(*core.ConnectionCheck){
		"kind":    func(c *core.ConnectionCheck) { c.Kind = "printer" },
		"ID":      func(c *core.ConnectionCheck) { c.ID = "1" },
		"time":    func(c *core.ConnectionCheck) { c.At = time.Time{} },
		"end":     func(c *core.ConnectionCheck) { c.WrittenAt = time.Time{} },
		"failure": func(c *core.ConnectionCheck) { c.Failure = "dial tcp 10.0.0.1:7878: refused" },
	} {
		check := valid
		change(&check)
		if _, _, err := h.store.RecordConnectionCheck(h.t.Context(), check); !errors.Is(err, core.ErrInvalidArgument) {
			h.t.Errorf("wrong %s: %v, want ErrInvalidArgument", name, err)
		}
	}
}
