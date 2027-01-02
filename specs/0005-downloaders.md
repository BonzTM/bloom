# 0005. Downloaders: one queue for every download client

- Status: shipped
- Owner: BonzTM
- Criteria approved by, on: BonzTM, 2027-01-01

Part of slice 3 in [spec 0002](0002-modules-and-engines.md). It needs
[spec 0004](0004-module-switches-and-indexers.md), and uses its rules for addresses, credentials,
and secrets. States, versions, and sources are in
[the research](../docs/research/indexers-and-download-clients.md#5-download-clients).

## Problem

Downloads disappear from view. In December 2026, blocked downloads dropped out of the queues of
the apps that should import them, and 1.8 TB of files stayed behind (spec 0002).

## Outcome

An operator connects SABnzbd, NZBGet, or qBittorrent, and sends a release there from the search.
One page shows every download that Bloom started, until somebody has dealt with it.

Before slices 4 and 5, **a person does both ends by hand**: they choose each release, and move the
finished files into the library. Bloom says where the client put them.

## Terms And Numbers

| Term | Meaning |
|---|---|
| **Mark** | a unique code for each download. It is in the job name at SABnzbd and NZBGet, and in a tag and the folder name at qBittorrent |
| **Ours** | the ID **and** the mark match. Bloom checks both before each change, because a client can use an ID again |
| **Intent** | the record that Bloom is about to call the client. It is stored before the call |
| **Uncertain** | there is an intent without a clear result, or a restored send without its mark at the client. Bloom keeps looking for the mark, and never sends again. A person chooses **Send again** or **Give up** |
| **Stalled** | the client says that it downloads, but no byte came for 60 minutes. The operator can set 15 minutes to 7 days. Time in a queue, in a pause, or without an answer does not count |
| **Missing** | the client answers, but for 5 minutes the job is not in its queue or history. This is for a job that had not ended: a finished or failed one keeps its state, because clients clear their history by themselves |
| **Leftover** | failed, missing, or finished 14 days ago, and nobody handled it |
| **Blocked** | a person said that this release must not be sent again. It matches the ID at the site or the hash |

Bloom sends by itself in three cases only: there is no intent yet, no connection was made, or the client
clearly refused the job. A download that was waiting in a restored backup is different: Bloom looks for
its mark first, also without an intent. Found: it follows that job. Not found: it is uncertain.

Bloom fetches the file of a release and hands it over, so a client never gets an address or key of a
site. Only a magnet link goes to qBittorrent as it is.

## What A Person Can Remove

| | SABnzbd | NZBGet | qBittorrent |
|---|---|---|---|
| Remove the job, files stay | yes | only a finished one. Removing another one can delete its whole folder | yes |
| Delete the files | no | no | yes: it deletes only the files of the torrent |
| What Bloom offers otherwise | it names the folder that stays | it pauses the job, stops following it, and says that the job and the folder stay | |

## Acceptance Criteria

Proofs use the built binary with a test client of each kind on both databases, unless they say
otherwise. "Jobs" are the jobs that a client accepted in total.

| ID | Given and when | Then | Proof |
|---|---|---|---|
| DL-1 | an upgraded installation runs. Then a client is added and the module turned off | IX-1 and IX-3 hold for **Downloaders** | the same checks |
| DL-2 | the operator turns on Downloaders while Indexers is off. Later both are on, and they turn off Indexers | `409` twice. The first names Indexers as missing, the second names Downloaders. Nothing changes | and 100 times, with only Indexers on, both changes at once: one succeeds, one gets `409`. Downloaders is never on without Indexers |
| DL-3 | the operator saves right data, a wrong key, the NZB key, an old version, and an unknown category | only the first is saved. The others get `422` with 4 different reasons | API test, browser |
| DL-4 | a person sends a result and clicks twice | 1 job, in the chosen category and with the mark. The page shows it within 15 seconds, with its title if it came from a title page | jobs |
| DL-5 | two processes run, and Bloom is killed: before the intent, between the intent and the call, and after the client accepted. Or the answer is lost, or the job shows at the client after 3 minutes | killed before the intent: 1 job after the restart. In between: 0 jobs, and uncertain. Afterwards: 1 job, found by its mark. Never 2 | jobs, for each client and case |
| DL-6 | an accepted job is unknown to Bloom, and the history is cleared or the mark removed. Also: a backup from before the intent is restored after the client accepted, once with the mark there and once with the history cleared, and two processes start | it is uncertain after a day and a restart, with 0 further sends. After the restore: 0 further sends in both runs. The first follows the job, the second is uncertain. **Send again** asks, and then makes 1 more job | jobs, moved clock. Controls: a clear refusal is sent again by Bloom, and a new download after the restore is sent once |
| DL-7 | others have jobs in the same category and with a used ID. A person adds a torrent just before Bloom, or at the same moment, with the merging of trackers on and off | they are never listed or changed, and no call uses "all". The torrent shows "already at the client, not ours". With merging on, Bloom refuses torrents for this client and says why | calls, jobs and trackers before and after. Control: Bloom's own job does change |
| DL-8 | a job in each state, one in an unknown state, and one broken record | each has the state of the research table, and the unknown one shows **Unknown**. The broken one is reported with its reason, and the others are current | one row for each state |
| DL-9 | 3 sends wait for a client that is away for 10 minutes, and another client works | its downloads keep their last state and its time. None becomes missing, stalled, or failed. No file is fetched, and nothing moves to the other client. Then each is sent once | calls |
| DL-10 | 61 minutes pass for a download without progress, one that is paused, one in a queue, and one with a byte after 59 minutes | only the first shows **Stalled**, with the time of its last byte. It is not removed | moved clock |
| DL-11 | a person retries a failed download, blocks another, and searches again | 1 new job. The blocked release is marked, and sending it gets `409` with `release_blocked`, until it is unblocked | jobs |
| DL-12 | a person removes an unfinished, a failed, and a finished download at each client. Files of others are inside and next to each folder. In other cases two torrents share files, or the folder changed after the question | Bloom offers only what the table above allows, and names the job, size, and folder in the question. Files of others never change. With shared files or a changed folder it deletes nothing, and says why. A torrent that the site wants seeded longer gets a warning | real programs of all three clients: names and checksums of all files. Control: the torrent's own files are gone |
| DL-13 | 20 downloads finished, failed, went missing, or were removed with files left. 30 days pass | each is on the page with its last folder, until a person says **Handled** or its files are deleted. Sent equals active, leftover, and handled together | moved clock |
| DL-14 | one send waits, one was just accepted, and one runs. The module goes off, Bloom restarts, and an hour later the module goes on | after the answer to the switch, Downloaders starts 0 calls and asks for 0 files. The client works on. Then each state is right, and the waiting one is sent once | calls by module |
| DL-15 | a member, and an account with only `releases.search`, call each route | `403`, and nothing changes. The second can still search. The security log has who sent, retried, blocked, or removed what | Control: an owner can |
| DL-16 | test secrets are in a client credential and a torrent file | IX-10 and IX-11 hold for clients | the same checks |
| DL-17 | one download runs, one send waits, and one has an intent and was accepted. Bloom goes back and is upgraded again | [one step back](0004-module-switches-and-indexers.md#rules-for-every-pull-request) holds. Then the states are right, the waiting one was sent once in total, and the third is found | `make verify-upgrade` |

## Permissions

`admin.settings` covers clients. The new `downloads.manage` covers the queue and all actions. Sending
also needs `releases.search`.

## Non-Goals

- Choosing a release, trying the next one, importing, and moving files.
- Automatic cleanup. It comes with slice 5, when Bloom knows what was imported.
- Unpacking in Bloom, sharing on several trackers, more clients, and a fallback client.
- Changing the settings of a client.

## Must Not Change

- Requests go to Radarr and Sonarr, and their downloads are not in this queue.
- Jobs and files of others at the same client.

## Decided By The Owner, 2027-01-01

- An unclear send is never repeated. A person decides.
- Files are deleted only after a person confirms. Automatic cleanup is slice 5.

## Proposed Decision (ADR)

**Prove what is ours with a mark, and record the intent before each send.** Later slices build on both.

## Pull Requests

[The rules for pull requests](0004-module-switches-and-indexers.md#rules-for-every-pull-request) apply.
Each needs the one before it, except that 5 and 6 both need only 4, and can be built side by side.

1. The dependency between modules, and Downloaders as a module: DL-1 for the switch, DL-2.
2. SABnzbd: the connection and its states: DL-1 as a whole, DL-3, DL-8, DL-16.
3. Send in the API, with intent and recovery: DL-4 to DL-7, DL-9, DL-14, DL-15 for sending, DL-17. The
   restored send of DL-6 joins here, or in B2 of spec 0006 if that is later. This one
   can be larger than 400 lines, because a send must not exist without its recovery.
4. The queue page: DL-4 in the browser. **Sending is usable from here.**
5. qBittorrent: DL-3 to DL-9, DL-16, and DL-17 for it.
6. NZBGet: the same.
7. Stalled, missing, and leftover downloads, after 5 and 6: DL-10, and DL-13 without removal.
8. Retry and block: DL-11, and DL-15 for both.
9. Remove: DL-12, and DL-13 and DL-15 as a whole.

## Known differences

None at a criterion. Two points are easy to miss:

- **Missing** is narrower than in the first text of this spec, and the table of terms says so now. A finished or failed job
  keeps its state when the client has it no more, because clients clear their history by themselves.
- A failed job at NZBGet cannot be removed by Bloom, as the table of what a person can remove says. NZBGet can delete the
  whole folder with it, also files of others. Bloom says so and leaves the job alone.
