# 0013. Start and stop the workers of a module while Bloom runs

- **Status:** Accepted
- **Date:** 2027-01-01
- **Owner:** BonzTM

## Context

New modules have a switch, stored in the database ([ADR 0012](0012-modules-in-one-binary.md),
item 6). That decision does not say how a module starts and stops. Specs 0004 and 0005 set the
limits in IX-2 and DL-14:

- After the answer to the switch, no process starts a call for the module.
- Calls under way end within 30 seconds.
- Recorded work is not lost, and does not run twice.

Several processes can share one database, and they do not know each other. SQLite cannot send a
message to another process, so a way that needs one would break the parity of
[ADR 0004](0004-sqlite-default-postgres-parity.md). A process can also be slow, or lose the
database, at the moment of the switch.

## Decision

Bloom starts and stops a module without a restart. Each process reads the switch from the database
before each outside call, and the answer to the switch waits until every older reading has expired.

1. **Each call passes the gate of its module.** The gate (`core.ModuleGate`) reads the switch, and
   then starts the call at once. A reading is valid for 2 seconds. A retry or a redirect is a new
   call. Claims, limits, and waits come before the gate.
2. **The answer to the switch waits 4 seconds after the change is stored.** A call that an older
   reading allowed has then started, and every process has read the change.
3. **Each process has one supervisor for each switch.** It reads the switch every second. It starts the
   workers when the module is on, and ends their context when it is off. New workers start only
   after the earlier ones ended, so a process never runs a worker twice.
4. **A call under way gets 20 more seconds,** and records its result in that time. Then its context
   ends. Reading takes at most 3 seconds, so this is at most 23 seconds after the change. The calls
   of a person's request have the same limit.
5. **Without an answer from the database, the module counts as off** in that process. It starts no
   call, its workers stop, and they start again with the next good reading.
6. **Recorded work stays in the database, with a lease,** as for the workers of today. A worker that
   the gate refuses gives its claim back. A call that was ended has an unknown result, and its module
   must find out before it repeats the call.

A module without a switch has no gate and no supervisor. This is so for every module of today: its workers start and
stop with Bloom, as before. When Bloom itself stops, every call under way ends at once, as before.

The operation that stores a switch must wait as item 2 says, and the connection checks of such a
module must pass its gate. Both come with the first module that has a switch.

## Consequences

- **Good:** the promise needs no list of processes, no clock that is equal on two machines, and no
  message. It is the same on both databases.
- **Good:** a process that lost the database cannot go on with calls that it may not make.
- **Bad:** the operator waits 4 seconds for the answer. The page must show that.
- **Bad:** each switch costs one small read each second in each process, and one before each call.
- **Bad:** a short failure of the database pauses the module for about a second.
- **Limit:** a process that the system freezes after the reading, and before the first byte of the
  call, for more than the last second of the 4, can send that one call late. Only the other side
  could refuse it.
- **Does not apply:** a migration, a setting, or a public contract. This decision adds none.
- **Review when:** a module has calls that need more than 20 seconds to end well, or 4 seconds are
  too long for operators.

Rollback is an older image. It does not have the modules with a switch, so it makes no calls for them.

## Proof

Tests in `internal/runtime` turn the switch at 20 moments between two readings, each with the
slowest allowed reading, and count the calls after the answer. Another test runs two Blooms on one
database, on SQLite and on PostgreSQL. A module that exists only in tests goes off in the middle of
its work, stays off over a restart, and goes on again. Each job arrives exactly once. Specs 0004 and
0005 prove the same for the real modules.

## Alternatives

- **Restart Bloom after a switch.** Rejected: it interrupts people and the work of all other
  modules, and another process would still not know.
- **Only read the switch every few seconds.** Rejected: a slow reading leaves a process that goes on
  without knowing it. Spec 0004 recommends a check before each call.
- **Check before each call, and answer at once.** Rejected: a call can start between the check and
  its first byte, after the answer.
- **`LISTEN` and `NOTIFY` of PostgreSQL.** Rejected: SQLite has nothing like it, and a lost
  connection loses the message.
- **Hold a database lock during each call.** Rejected: a search of 30 seconds would hold a
  transaction that long. SQLite has one writer, so it would stop all other work.
- **Record each process and wait for its confirmation.** Rejected: a process that died would block
  the switch until its entry expires, which is the same wait with more parts.
- **End calls under way at once.** Rejected: the other side may have accepted the work, and Bloom
  would not know it.
