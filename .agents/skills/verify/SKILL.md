---
name: verify
description: Prove a change to Bloom by starting the built binary with an empty database and using it as an operator or a member does, through the API and the browser. Use before a commit that changes behavior, when asked to verify Bloom, or to reproduce a bug from a user's side. Tests alone are not this proof.
---

# Verify Bloom

`make verify` proves the code. This skill proves the program: the one binary that an operator starts, with the embedded frontend, its database and its log.

## Safety rules

- Never point the driver or a manual run at a real Bloom database, a real media server, Sonarr, Radarr or a notification channel. A run can create users, send requests and send messages.
- Use a local stub for an external system. Say in the report which system was a stub. Bloom refuses loopback addresses, so bind the stub to a private address of this machine, such as the one of the Docker bridge, and not to all interfaces.
- Never print a real key or password. The driver uses fixed test values.

## 1. Run the driver

```bash
make web-ci web-build      # after a change in web/, or on a new checkout
EVIDENCE_DIR="$(mktemp -d)" make verify-runtime
```

It builds the binary, applies the migrations to an empty SQLite database, starts Bloom on a free loopback port and stops it at the end. The evidence stays. Each line is `PASS` or `FAIL`, the check, and its evidence file. Exit 1 means that a check failed. Exit 2 means that nothing was proven.

For a change to SQL or migrations, run `scripts/verify-runtime.sh --postgres` too. It uses its own disposable container. The driver ignores every `BLOOM_*` variable of your shell except `BLOOM_BIN`.

## 2. Drive the change itself

The driver covers sign-in, accounts, permissions, sessions, shutdown and the log. It does not know your change. Start an instance that stays up, and find the row of your change:

```bash
scripts/verify-runtime.sh --keep   # prints the address, the login and a cookie file
```

| Feature | Where a user finds it | What proves it |
|---|---|---|
| accounts and roles | `/admin/accounts`, `/admin/roles` | the change is there after a reload, and an account without the permission gets 403 |
| invites | `/admin/invites`, then `/invite/<code>` in a signed-out browser | the new user exists on the media server stub, and a used or expired code is refused |
| media servers, libraries | `/admin/media-servers`, `/admin/libraries` | the items of the stub are listed, and an unreachable server shows an error and not an empty list |
| playback and statistics | `/admin/playback`, `/admin/statistics`, `/statistics` | the numbers match the sessions that the stub reported, also after a restart |
| discovery and requests | `/`, `/search`, `/my-requests`, `/admin/requests` | the request reaches the download stub once, also when it is sent twice |
| notifications | `/admin/notifications`, `/notifications` | the stub received one message with the expected text, and each person who wants a request event got their own email |
| own contact | `/notifications`, then the link `/confirm-email/<code>` of the message | the address is confirmed after the link, and the code of another account gets 404 |
| imports | `/admin/imports` | the counts match the file, and a second import adds nothing |

- For a screen, use the browser. Look at it at a phone width and a desktop width. Keep a screenshot before and after the action.
- For a write, read the result back through a second path: a reload, another account or the database.
- Drive one wrong input and one account without the permission.
- A page that needs data that you cannot create is not verified. Say so. Do not weaken the check.

## 3. Compare with the base

For a bug fix, show the failure first. Build the base commit in a second worktree and run the same steps with `BLOOM_BIN=<that binary>`. A check that passes on both sides proves nothing about the fix.

When you add a check to the driver, break the code in a scratch copy and confirm that the check fails.

## Report

Give a table with the claim, the steps, the result on the base, the result on the change and the evidence file. Then list what you did not verify and why. Never leave that list out. Write "none" if it is empty.
