# Statistics and history

Bloom records what every user watches from the moment you add a media server.

- **Playback** shows live streams and recent history.
- **Playback → Activity** lists every watch, with search, filters, and a CSV download.
- **Statistics** shows totals, top titles, active people, play methods, transcode
  reasons, busy hours, and streams at the same time.
- **Libraries** shows what each library has, what is new, and what nobody plays.
- **My statistics** shows a person their own numbers.

A person needs a linked media user to see their own numbers. See
[Accounts and sign-in](accounts.md).

## How Bloom counts

```mermaid
flowchart LR
    poll["Ask Jellyfin<br/>what is playing"] --> seen{"Session<br/>there?"}
    seen -- "yes" --> record["Record time, position,<br/>and stream details"]
    record --> poll
    seen -- "missing 3 times" --> close["Close the watch"]
    close -- "same title within<br/>5 minutes" --> record

    classDef step fill:#1e3a5f,stroke:#60a5fa,color:#ffffff
    classDef choice fill:#7c3aed,stroke:#c4b5fd,color:#ffffff
    classDef good fill:#14532d,stroke:#4ade80,color:#ffffff
    class poll,record step
    class seen choice
    class close good
```

- Bloom asks every 5 seconds during playback and every 30 seconds otherwise.
- One recorded watch is one play. Watch time leaves out pauses.
- Bloom can miss a play that is shorter than the time between two checks.
- A player that stalls but does not pause counts as watching.
- Open watches survive a restart.
- Reports can be up to 30 seconds old.
- Bloom repairs the names that a session reports. It removes zero bytes, replaces other
  control characters by a space, and cuts a name after 500 bytes.
- When the identifier of a session has a control character or another wrong form, Bloom skips
  that session and records all others. An open watch that can belong to it stays open, and
  ends at the latest after the resume window (`BLOOM_PLAYBACK_RESUME_WINDOW`), at the time when
  Bloom last saw it. The log says `media server record skipped` with the reason, once an hour
  for the same fault.

Change the intervals under [Playback](configuration.md#playback-and-statistics).

## Control a stream

With `admin.settings`, open **Stream details** on a playing card to send a message or
stop the stream. Some players accept no commands, and Bloom then says so.

## Leave people or libraries out

Open **Settings → Media servers → Exclusions**. Bloom stops recording the chosen users
and libraries and hides their existing history. It deletes nothing, so the history
returns when you remove the exclusion.

While a library is excluded, Bloom does not record a new item until the next catalog sync
finds it.

## Delete history

With `admin.settings`, select rows and delete them.

WARNING: Deletion is permanent. A later import does not bring the rows back.

A watch that is open or has just ended cannot be deleted yet.

## Import history

Open **Settings → Imports**. An import continues after a restart. You can run it again
without creating duplicates. When an import and Bloom recorded the same play, Bloom's own
record stays.

| Source | What you need | What you get |
|---|---|---|
| Playback Reporting plugin | the plugin on that Jellyfin server | date, user, title, device, play method, and duration |
| Statistics backup file | a `.jsonl` backup of another statistics tool that contains the table `jf_playback_activity`, up to 256 MiB | the same, with runtime and series details |
| Bloom export | a `.zip` from another Bloom, up to 256 MiB | the complete watch record |
| Jellyfin play state | the API only: source `jellyfin_userdata` | one entry for each user and title, without watch time |

Imported watches have no pauses, position timeline, or count of streams at the same
time. In a backup file, start times are estimates, because such a file stores when a play
ended and how long it was.

## Export history

**Settings → Imports → Export** downloads all watches as one `.zip`. It needs
`admin.settings` and `stats.read.all`. Import that file on another Bloom to move your
history, also between SQLite and PostgreSQL.

Bloom recognizes each watch of the file by the record that it first came from. So an
export adds nothing to the Bloom that it came from, and you can import the original
source before or after it. A Bloom that took an export with an earlier version did not
keep these records. There, Bloom compares the person, the item, the times, the device,
and the play method. When it is not certain that two records are the same play, it keeps
both.

After you delete a watch and install the Playback Reporting plugin again, Bloom refuses a
new play if it has the same person, title, and row number in the plugin as the deleted
watch, and starts within a day of it.

Earlier versions could add plays twice when you imported an export. Bloom does not delete
them. To find candidates, download the CSV on the Activity page and sort it by
`person_id`, `title`, and `started_at`. Look at rows with the same three values, of which
one has `bloom_export` in `import_source`, and compare their device and their
`ended_at`. They are not always one play: the CSV shows no fractions of a second, and one
person can start a title on two devices at the same time.

With several media servers, export each one by itself, because an import puts every watch
on the server that you choose. Open
`/api/v1/exports/watches?media_server_id=<id>` while you are signed in.

The CSV download on the Activity page keeps your filters and stops at 100,000 rows.

## Library catalog

Bloom reads all libraries at startup and once an hour. **Sync now** on the Libraries page
starts a read at once. The catalog provides library pages, recently added titles, and
the "in the library" state of requests.

- Items that leave Jellyfin are archived, so that history keeps their names.
- When Bloom cannot store an item, it skips that item and logs
  `library catalog item skipped` with the reason. Correct the metadata in Jellyfin, and
  the next sync stores it.
- While an item has an invalid identifier, Bloom archives no other missing item that it checks
  in the same step. Bloom links nobody by name while a user has an invalid name or identifier.

### Growth of a library

The page of a library shows how many movies and series it had at the end of each day, and
how many came and left. Days follow the time zone of your browser, as on the other
statistics pages. Periods longer than a year are shown by week or month.

- Totals start with the first catalog sync that completes after the upgrade that brings this
  page. Earlier days show additions only, and the page says so. Additions before the upgrade
  are approximate, because Bloom then recorded only when it first saw a title.
- A change counts on the day when a catalog sync finds it, and not at the moment in
  Jellyfin. Only a sync that completes counts. So a number for a past day never changes.
- What the first completed sync of a library finds is in the total and is no addition. So a
  new media server does not look like thousands of new titles.
- A title that moves to another library leaves the first one and is an addition in the other.
- An excluded library shows nothing. Its record stays, and titles that came in the meantime
  count with the next sync after you include it again.
- A title that moves into an excluded library still counts in the library that it left.
- When you change the exclusions while a sync runs, the additions and removals of that day can
  be wrong.
- When you remove a media server, Bloom deletes the record of its libraries.
