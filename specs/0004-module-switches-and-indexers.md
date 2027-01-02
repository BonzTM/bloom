# 0004. Module switches, and search across indexers

- Status: shipped
- Owner: BonzTM
- Criteria approved by, on: BonzTM, 2027-01-01

Slice 3 of [spec 0002](0002-modules-and-engines.md) has four specs: this one,
[0005](0005-downloaders.md) for downloads, [0006](0006-trail-alerts-keys-and-backup.md) for the
platform, and [0007](0007-sites-without-an-api.md) for sites without an API. The facts are in
[the research](../docs/research/indexers-and-download-clients.md).

## Problem

Bloom cannot find a release. It hands each request to another app, which asks the sites. That
step broke for 8 days in October 2026, and no page said so (spec 0002). Bloom also has no way
to add a module that an operator can leave off.

## Outcome

An operator turns on **Indexers** and adds sites that speak Newznab or Torznab. They search all of
them at once, or from a title page. They see what each site has, which one failed, and why. They save
the file of a release and give it to their download client by hand, until spec 0005.

Bloom shows what the sites say. It ranks nothing, chooses nothing, and never searches by itself.

## Homes Of The Criteria Of Spec 0002

- **Here:** AC-4 is IX-1, AC-5 is IX-2, AC-7 is IX-3. Later modules run the same checks again.
- **0005:** AC-6 is DL-2, because it needs two modules with a switch.
- **0006:** AC-8 is OP-5, AC-9 is OP-1, AC-10 is OP-7.

AC-7 also names engines and libraries. They come in slice 5, whose spec must prove that half.

## Rules For Every Site

Specs 0005 and 0007 use these rules and do not repeat them.

| Topic | Rule |
|---|---|
| **Limits** | the operator can set searches and file fetches for each 24 hours. Empty means none. One call at a time for each site, 2 seconds apart |
| **Search** | ends after 30 seconds. At most 100 results and 10 MiB for each site. Results stay for 24 hours |
| **Wait** | 1 minute after a failure. After more in a row: 5, 10, 20, 40, then 60 minutes. A `Retry-After` wins, up to 24 hours. A refused credential waits 6 hours. **Test** ends a wait |
| **Health** | comes from real calls. After 15 minutes without one, Bloom makes one light check, outside the limits |
| **Credentials** | a key, cookie, or password goes only to the **origin** of the site: scheme, host, and port. A change of the origin needs the credential again |

| A call, link, or redirect to | Result |
|---|---|
| the origin of the site, also when it is private | allowed |
| another public host | refused, until the operator allows it for this site. Then without any credential |
| another private host, or another port of this one | refused |
| loopback, link-local, or cloud metadata | refused, also as the address of a site |
| HTTP after HTTPS, or a sixth redirect | refused |
| a magnet link from a torrent site | allowed |

Every address of a name must pass, and Bloom connects to the one that it checked. The address of a
download client, a source, or a helper is entered by the operator. So it can be private, as for a site,
and gets the same check. Clients and helpers get no redirects.

## Acceptance Criteria

Proofs use the built binary with test sites on both databases, unless they say otherwise.

| ID | Given and when | Then | Proof |
|---|---|---|---|
| IX-1 | an upgraded and a new installation run. Then a site is added, and the module is off for 10 minutes | **Indexers** starts off, and no menu shows it. Its routes answer `404` with `module_disabled` to everyone signed in, and `401` to a visitor. The site gets 0 calls | Control: once on, it gets a call within 1 minute |
| IX-2 | two processes run a search, and one site has not answered. The operator turns the module off, restarts Bloom, and turns it on | after the answer to the switch, no process starts a call. Calls under way end within 30 seconds. The search shows "stopped" and keeps its results. After the restart the module is off, with 0 calls in 10 minutes. Then sites, used limits, and waits are as before, and the search does not run again | calls and records |
| IX-3 | an account without `admin.settings` switches a module, or adds, changes, tests, or deletes a site | `403`, the same state after a reload, and one line in the security log for each attempt | each route. Control: an administrator can |
| IX-4 | the operator saves a right key, a wrong key, a web page, and the wrong protocol | only the first is saved, with its media kinds. The others get `422` with 3 different reasons | API test, browser |
| IX-5 | a search asks four sites: 3 results, none, `500`, and no answer | the 3 results show within 5 seconds, and the search ends within 30. Each site shows 3, 0, or its reason. If all fail, the page says that no site answered, not that nothing was found | browser |
| IX-6 | a site sends 100 results: one has no link, one a size that is no number, one a broken title. Another sends no XML, and one sends 11 MiB | 97 results, and "3 skipped" with each reason. The other two sites fail alone | count |
| IX-7 | a site has a limit of 5 searches and 2 file fetches. Two processes start 10 searches at once, Bloom restarts, and a person fetches 3 files | exactly 5 searches and 2 fetches arrive, never closer than 2 seconds. The page says which limit is reached, and until when | times of the calls. Control: without a limit, all 10 arrive within 30 seconds |
| IX-8 | one site works, one answers `429` with 600 seconds, and one refuses the key. Later all work | 0 calls to the second for 600 seconds, and to the third for 6 hours or until **Test**. Each shows its failure and since when, until its next good call. The first works all the time, and `/readyz` stays `200` | moved clock |
| IX-9 | a person saves a Usenet result, a torrent, and a magnet link | they get the `.nzb`, the `.torrent`, and the link, and each is in the security log. A result older than 24 hours gets `410`, not `404`. A web page, or more than 100 MiB, is refused with the reason | file contents |
| IX-10 | save, test, search, fetch, and redirect to each row of the second table. Also to a name that turns private after the check, a name with one public and one private address, and the IPv6 form of a private address | refused: 0 connections at the target. Allowed other hosts: the file arrives, with 0 credentials and cookies | table test, and real private addresses. Control: the origin gets its credential |
| IX-11 | test secrets are in a key, a link, and a redirect, also percent-encoded. Every action works once and fails once | they are in no API answer, log, security event, metric, trace, or readable column. Only a file or link that a person saves can hold one | Control: the same search finds the site's name there, and the secret at the site |
| IX-12 | the upgrade runs, then one step back, then the upgrade again | only `owner` gets `releases.search`. A member gets `403` and no menu entry. [One step back](#rules-for-every-pull-request) holds. Then the switch, sites, limits, and custom roles are as they were | `make verify-upgrade` |
| IX-13 | a person starts from a movie and an episode. One site can search by ID, and one cannot | the first is asked by ID. The second by name with year, or season and episode. No site gets a parameter that it does not offer | recorded calls |

## Permissions

`admin.settings` covers the switch, sites, and limits. The new `releases.search` covers search,
results, and files.

## Non-Goals

- Ranking and filters by quality (slice 4), and automatic search (slice 5). Open for slice 5: some sites
  allow 150 calls in an hour, and Bloom has a limit for 24 hours only. That is enough while only people search.
- Connections to other indexer apps, and offering these sites to other apps.
- Announcements from a tracker's chat. Bloom must be able to choose first.
- A switch for a feature of today.

## Must Not Change

- Requests go to Radarr and Sonarr, and none uses these sites.
- Routes, error codes, permission names, and what a member can do.
- The 30-second check of media servers and download managers.

## Proposed Decision (ADR)

**Start and stop the workers of a module while Bloom runs.** ADR 0012 does not say how. Recommendation:
no restart, and each process checks the switch before each outside call.

## Decided By The Owner, 2027-01-01

| Question | Decision |
|---|---|
| May a switch cancel a search that a person waits for? | Yes, with its results kept. This is an exception to AC-5. Recorded work is never lost: see 0005 |
| Who gets the new permissions of slice 3? | Only `owner`. Others need a custom role |

## Rules For Every Pull Request

Specs 0005 to 0007 use these too.

- **Proof.** Each one proves its criteria for the operations that it adds, with their access, failure, and
  upgrade checks. The whole criterion runs when its last part is there. Another implementation, such as a
  second client, runs the same checks again.
- **One step back.** Two older versions are tested. The release just before goes on with what it
  supports. It keeps records and work that it does not know, and makes 0 calls for them. The last release
  without the feature makes 0 calls for it, and accepts no credential of it. After the second upgrade,
  all records are there, and pending work goes on by its own rules.

## Pull Requests

Each needs the one before it.

1. The client for both protocols: IX-6, IX-10, and IX-11 for its calls. Nothing is visible.
2. Workers that start and stop. Nothing is visible. Proof: `make verify-workers`.
3. The switch and the list of sites: IX-1, IX-3, IX-4, and IX-12 for the switch.
4. Waits and health: IX-8.
5. Search in the API: IX-2, IX-5, IX-7 for searches, and IX-12 for the permission.
6. The search page and the title page: IX-5 in the browser, IX-13. **Search is usable from here.**
7. Save a file: IX-7 for files, IX-9, and IX-11 as a whole.

## Known differences

Where Bloom does something else than the text above, or the text leaves something open. For each one, the
decision of the owner is open.

- **IX-7:** an account runs at most 3 searches at once. The fourth one gets `429` until one of them has ended. So
  10 searches at once need at least 4 accounts.
- **IX-8:** the failure of a refused key stays until a search works, and not until the next good call. Most sites tell
  everybody what they offer, so a good answer to that says nothing about the key.
- **IX-9:** a result gets `410` for 7 days. Then Bloom has forgotten its search, and the answer is `404`.
- **IX-9:** the limit for a file is 100 MiB, as written. Bloom holds the file in memory, so a file of that size needs
  about 300 MiB for a moment, and about 700 MiB when it goes to a download client. A lower limit is the open question.
