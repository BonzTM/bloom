# 0012. Build Bloom from modules in one binary

- **Status:** Accepted
- **Date:** 2026-12-31
- **Owner:** BonzTM

## Context

[Spec 0002](../specs/0002-modules-and-engines.md) grows Bloom from invites, statistics, and
requests to the whole set of apps that find and organize media. That is about 20 areas.

Today no service package imports another service. Each one uses `internal/core`, and some use
`internal/telemetry`. No check protects that. The wiring does not scale:
`internal/runtime/runtime.go` has 1,570 lines, and each background worker is a separate
parameter of the function that starts them. When a download manager stops answering, no page
names that connection or says since when.

The choice is hard to reverse, because tables, routes, and permissions follow it.

## Decision

We build Bloom from modules that are compiled into the one binary and wired by hand.

1. **A module describes itself.** It gives its name, routes, permissions, workers, connection
   checks, and the capabilities that it provides and needs. `internal/runtime` lists the
   modules in code. Nothing registers itself, and there is no `init()`.
2. **Modules meet only in `internal/core`.** A capability is an interface there, with one to
   three methods, as for every outside service today. A module never imports another module.
   A check in `make verify` refuses it.
3. **An engine is an implementation of a capability.** A built-in engine and a
   bridge to an outside app implement the same interface. Each library names the engine that it
   uses.
4. **There is one database and one migration sequence.** Each table has one owner: a module, or
   the platform. A module changes only its own tables. It changes a table of the platform only
   through an operation that the platform offers, such as adding a message to the queue in the
   same transaction. A query in `internal/db` can read tables of several modules, because some
   rules need one transaction ([ADR 0011](0011-library-aware-requests.md)).
5. **Each connection has its own health.** A failed outside service marks its connection, with
   the time. It never changes `/readyz`, which covers the program and its database. A worker
   treats such a failure as a result to record and retry, not as a reason to stop.
6. **New modules have a switch, stored in the database.** The features of today have none.

Existing routes, error codes, permission names, and tables keep their names. The change is
made in small steps, and each one leaves Bloom ready for release.

## Consequences

- **Good:** adding a module to the program is one entry in one list. The module still brings
  its interfaces, migrations, routes, pages, and tests.
- **Good:** the rule against imports between modules is checked and not only written down.
- **Good:** an engine can be replaced without a change in the modules that use it.
- **Bad:** each new module needs a release of Bloom. Nobody can add one from outside.
- **Bad:** a crash or a memory leak in one module affects all of them. Limits on work and
  memory stay necessary in each module.
- **Bad:** shared read queries tie tables of several modules together. A schema change must
  look for readers in other modules.
- **Review when:** an operator needs a module that Bloom will not ship, or one module needs
  other hardware or another release schedule than the rest.

Rollback is an older image. The model itself needs no schema change. A table for switches or
connection health is added under the rules of
[ADR 0004](0004-sqlite-default-postgres-parity.md), and an older version ignores it.

## Proof

The owner checks this decision with slice 2 of spec 0002: the import check refuses a module that
imports another one, and AC-1 to AC-3 pass.

## Alternatives

- **One service for each area.** Rejected: it brings back the separate settings, credentials,
  and network failures that spec 0002 removes.
- **Go plugins loaded at runtime.** Rejected: the program and each plugin need the same
  compiler and dependency versions, and they need cgo, which Bloom does not use.
- **Plugins as separate processes.** Rejected for now: a public plugin contract is a promise,
  and Bloom does not know its own module boundaries well enough yet. The interfaces of item 2
  keep this possible.
- **One schema for each module.** Rejected: one SQLite file has no namespaces as PostgreSQL has,
  so the two databases would need different queries (ADR 0004).
- **One database for each module.** Rejected: a transaction over several databases is not
  safe against a crash in SQLite with the write-ahead log that ADR 0004 asks for, and
  PostgreSQL has no simple form of it.
- **More packages without a module list.** Rejected: that is the design of today, and it does
  not give switches, health, or a check on imports.
