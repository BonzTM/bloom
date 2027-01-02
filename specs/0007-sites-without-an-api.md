# 0007. Sites without an API

- Status: shipped
- Owner: BonzTM
- Criteria approved by, on: BonzTM, 2027-01-01

Part of slice 3 in [spec 0002](0002-modules-and-engines.md). It extends the module of
[spec 0004](0004-module-switches-and-indexers.md). Limits, waits, health, addresses, credentials,
results, and permissions are there, and this spec changes none of them. The counts and names are in
[the research](../docs/research/indexers-and-download-clients.md#2-the-definition-set).

## Problem

Most torrent sites have no Newznab or Torznab address. The owner decided on 2027-01-01: "we should
support what radarr, sonarr, prowlarr etc supports".

## Outcome

The operator turns on **Indexers**, and the list of sites is there. They pick one and enter their login.
It then works like any other site in the search. A site that Bloom cannot use yet is in the same list,
with the reason.

## What "Supported" Covers

| Kind | Sites | When |
|---|---|---|
| Newznab and Torznab | any | spec 0004 |
| Definition file | 577 in [Prowlarr/Indexers](https://github.com/Prowlarr/Indexers/tree/ed76c8a33982323ed26881b330c68d103a95b83d), format 11 and 12 | slice 3 |
| Own code, [groups 1 to 3](../docs/research/indexers-and-download-clients.md#3-sites-with-their-own-code) | 18 of 48 | slice 3 |
| Own code, groups 4 and 5 | 30 of 48 | beside slice 4 |
| Only in one of the other apps, or a generic kind | 20 | beside slice 4 |

## Terms And Numbers

| Term | Meaning |
|---|---|
| **Set** | the definitions of one source at one version, in the database, with address, version, SHA-256, date, and license. The license of the default source shows as "not declared" |
| **Source** | at first the public repository Prowlarr/Indexers. Bloom downloads its archive when Indexers goes on, and looks for a new version once a day. The operator can name another source, or upload a `.zip`. Nothing of it is in Bloom's repository or image |
| **In use** | the last definition that worked for a configured site. It stays until the site is removed or a newer one works, also when its set is gone |
| **Limits of a set** | 32 MiB unpacked, 5,000 entries, 256 KB for a file, 20 levels deep |
| **Limits of work** | 1 second and 10 MiB of output for each answer. All definitions together use at most 2 processors and 128 MiB. At the limit, the work itself stops |
| **Helper** | an optional outside service that opens a page in a real browser and passes its bot check. The operator runs it. It is off at first |

The address rules of spec 0004 hold for the source and the helper, and the helper can run on a private
network. A source may redirect only to hosts that the operator allowed. For the default source, these are
`github.com` and `codeload.github.com`. Neither ever gets a credential, a cookie, or an address with a
secret of a site.

## Acceptance Criteria

Proofs use the built binary with test sites and a test source on both databases. No check calls a real
site.

| ID | Given and when | Then | Proof |
|---|---|---|---|
| SD-1 | Indexers is off for a day, and then goes on. In other runs the source is away, sends a cut archive, or redirects to another host, and two processes start. The address of the source goes through each case of IX-10 | 0 calls while it is off. Then the set is there within 2 minutes, loaded once, with its source, version, date, license, and count. Otherwise the page says why, Bloom tries again by the waits of spec 0004, and sites with an API work all the time | calls at the source, and 0 at each refused address. Control: a good source |
| SD-2 | Bloom loads the 577 definitions of the version above | at least 549 (95%) load: each instruction, selector, expression, and filter is understood. Each other one is in the list with its name and reason | CI downloads that version, checks its SHA-256, and counts. Control: an unknown instruction is not counted as loaded |
| SD-3 | a person adds, searches, and saves a file at test sites: one for each of the 10 pairs of answer and login, one for each of the 22 filters, and 10 that combine them | exactly the expected titles, sizes, dates in UTC, categories, and file | 42 hand-written sites. Control: a changed page makes its check fail |
| SD-4 | searches run for a day on a site whose login ends, one with a wrong password, one with an old cookie, and one with a captcha | the first signs in again once. The second is asked once and then waits, so that the account is not locked. The third says that it needs a new cookie. The fourth shows the picture and works after the answer. Other sites work | sign-ins at each site |
| SD-5 | a definition names another host in a path, a link, or a login | the address rules of spec 0004 hold: 0 credentials there, and 0 calls until the operator allows it | as IX-10 and IX-11, with passwords and cookies |
| SD-6 | hostile sets and files: too large when unpacked, 5,001 entries, 21 levels, a path outside, text that expands a million times, and an expression, selector, and template without end. Then 100 slow definitions at once, each within its own limit | each is refused or stopped at its limit, and its work ends. The good site next to them answers within 10 seconds | time, memory, and processor during the run. Control: the good site alone |
| SD-7 | a configured site works with version 1, is gone in 2, broken in 3, and good in 4. Bloom is killed during an update, two processes update at once, and the operator goes back to the set before | the site works all the time: with version 1 until 4 works, and the list says why. A set is used as a whole or not at all. Login and limits stay | four versions. Control: a good new file is used at once |
| SD-8 | a new definition changes the scheme, host, or port of a configured site | the site keeps its old definition until the operator approves the new origin **and** enters the login again. The new origin gets 0 credentials before that | each of the three changes, with encoded secrets. Control: after both steps it gets them |
| SD-9 | a site has a bot check. The helper is off, then on, then away. Its own address goes through each case of IX-10, and it also answers with a redirect | off: the site says that it needs the helper, which gets 0 calls. On: it is used only for sites that the operator selected, and only after the check showed. It gets the plain address of the page, never an address, page, or cookie with a secret. Its cookies go back only to the origin that it opened. Away: only these sites fail. A site that cannot work this way is listed as not supported, with this reason | calls at a test helper, and 0 at each refused address and after the redirect. Control: a helper at a private address works, and its cookie lets the search pass |
| SD-10 | a person uses each of the 18 sites of groups 1 to 3 | each works at its own test site. The 50 other entries are in the list as "not supported yet" | 18 checks, and 68 entries that are each in a check or have a reason |
| SD-11 | an account without `admin.settings` names a source, uploads a set, adds a site, allows a host, approves an origin, or sets the helper | `403`, nothing changes, and the security log has it | Control: an administrator can |
| SD-12 | there are a set, a site that uses it, and a helper. Bloom goes back and is upgraded again | [one step back](0004-module-switches-and-indexers.md#rules-for-every-pull-request) holds. An older version does not show a site that it does not know as broken. Then all is as it was | `make verify-upgrade` |

SD-2 says what Bloom can read. Only **Test** with the operator's own login shows that a real site works.

## Non-Goals

- Definitions written by Bloom, and an editor for them.
- Solving a bot check inside Bloom, and running the helper.

## Must Not Change

- Everything in spec 0004. A site with an API needs no set and no helper.
- Spec 0002 allows new bridges for download clients only. The helper is its one exception.
- No code is copied from another project.

## Decided By The Owner, 2027-01-01

- Prowlarr/Indexers is the default source, downloaded at run time. Another source and an upload are
  possible.
- The helper is allowed. It is off at first.
- The first 18 sites with own code close slice 3. The rest follow beside slice 4.

## Proposed Decisions (ADR)

| Title | Recommendation |
|---|---|
| Site definitions are data that Bloom downloads | never in the repository or image, and only within the limits above |
| Two new libraries, for selectors and for expressions | the two in the research, both pure Go |

## Pull Requests

[The rules for pull requests](0004-module-switches-and-indexers.md#rules-for-every-pull-request) apply.
Each needs the one before it. From spec 0004, number 1 needs its number 1, number 3 needs its number 3,
and number 4 needs its number 7.

1. Read a definition within its limits: SD-6 for files, and the count of SD-2 as a report.
2. Templates, filters, and dates: SD-3 for filters.
3. Download, upload, and keep a set: SD-1, and SD-6, SD-11, and SD-12 for sets.
4. The list of sites, and JSON and XML answers: SD-3, SD-5, SD-6 as a whole, SD-11 and SD-12 for
   sites, and the list of SD-10. Updates stay off until number 5. **Sites work from here.**
5. Updates: SD-7, SD-8, and SD-11 for a new origin.
6. Web pages and cookies: SD-3, SD-4.
7. Login forms: SD-3, SD-4.
8. Captcha: SD-4. From here CI demands the 95% of SD-2. A definition that needs the helper
   counts when Bloom understands that it does.
9. The helper: SD-9, and SD-11 and SD-12 as a whole.
10. BroadcastheNet, FileList, HDBits, and PassThePopcorn: SD-10.
11. IPTorrents: SD-10.
12. The Gazelle family: SD-10.
13. The AvistaZ family: SD-10. **Slice 3 is done.**

About 10 more follow beside slice 4.

## Known differences

Where Bloom does something else than the text above, or the text leaves something open. For each one, the
decision of the owner is open.

- **SD-3:** the built program has 21 test sites with a definition, and not 42. Each pair of answer and login has one. The
  filters are proven one by one in tests of the code, and not with a site for each.
- **SD-7:** a good newer file is not used at once. Bloom tries it first with the login of the site, and uses it within some
  minutes when it works.
- **SD-9:** the 18 sites of SD-10 cannot use the helper. Bloom refuses to save one of them with it.
- **SD-9:** the list does not say "not supported" at a site that the helper cannot help. The reason shows after somebody
  saves, tests, or searches the site.
