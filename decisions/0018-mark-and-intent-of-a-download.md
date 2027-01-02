# 0018. Prove what is ours with a mark, and record the intent before each send

- **Status:** Accepted
- **Date:** 2027-01-02
- **Owner:** BonzTM

## Context

Bloom gives releases to SABnzbd, NZBGet, and qBittorrent, and follows them there
([spec 0005](../specs/0005-downloaders.md)). Three facts make that hard:

- **An answer can get lost.** The client can have the job although Bloom saw a failure, or died. No
  client takes a key from the caller that would make a second call harmless.
- **An ID is not enough.** A client can use the number of an old job again, and qBittorrent can change the
  ID of a torrent once. Others use the same client and the same category.
- **A backup is older than the clients.** What waited in it can have been sent after it.

A second job costs the limits of a site, disk space, and, on a tracker, the ratio of an account. A missing
job costs a click.

## Decision

1. **Each download has a mark of 128 random bits, and at most one job.** The mark is in the name of the job
   at SABnzbd and NZBGet, and in a tag and the folder at qBittorrent. Bloom finds its jobs by it, and compares
   the ID and the mark before each change. What has no mark does not belong to Bloom.
2. **The intent is in the database before the call.** Only a clear answer that no job exists takes it away: no
   connection was made, or the client itself refused. Everything else is **uncertain**: a lost answer, a
   process that died, and a download that waited in a restored backup.
3. **Bloom never sends an uncertain download again.** It looks for the mark without an end. A person can
   choose **Send again**, which makes a new download with a new mark, or **Give up**.
4. **A job that is seen wins.** It makes its download follow it from every phase, also after Give up. A
   retry therefore has its own mark, and a late job never counts for the wrong download. After Give up, Bloom
   looks for the job for 24 hours, and longer while it asks the client about other downloads anyway.
5. **Every step is one conditional change in the database.** A process claims a download for a limited time,
   and the time of its intent names its call. So a slow process cannot overwrite a newer decision, and two
   processes never make the same call.
6. **What decides about a send is counted, not timed.** Each download knows how many restores the database had
   when it was made, and each look at a client has a number. A restore can move the records to a host whose
   clock is behind, and there an old record would look new. Times only say how long to wait. A wait that is
   longer than any real one ends at once.
7. **The sealed reference to the file stays while the download can be sent or retried.** It goes away when
   the job finished, with Give up, and when the site was removed.

## Consequences

- Killed between the intent and the call, Bloom has no job and does not know it. A person decides. This is
  the price for never making a second one.
- One open download for a release and a client is kept with a lock on the row of the client, and not
  with a unique index. Somebody can start a failed job again at the client while a newer download is
  open. That is true, so the database must be able to store it.
- **Send again** is refused while another download of the release is open at that client. Somebody can have started
  an older job again there.
- A client cannot be removed while one of its downloads waits or is uncertain, because nobody could find its
  job any more. Downloads that the client has keep its name and their last state.
- After a restore, each download that waited needs a look at the client, and a decision when its mark is
  not there.

## Alternatives

- **Send again after some time.** It makes second jobs exactly when a client is slow.
- **Look for the same title instead of a mark.** Titles repeat, clients change them, and others add the same
  release.
- **Make waiting downloads uncertain in the restore command.** A restore is exact
  ([ADR 0014](0014-backup-independent-of-the-database.md)), and a step there can be forgotten by another way
  to restore. The claim itself compares the number of restores.
