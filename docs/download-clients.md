# Download clients

Download clients are the programs that download files: SABnzbd, NZBGet, and qBittorrent. Bloom keeps
the ones that you have, watches whether they work, and sends them releases from a search. You
[send a release](#send-a-release) from the results of a search, and [Downloads](#follow-the-downloads) shows what came of it.

You need `admin.settings` to add and change clients, and `downloads.manage` to follow the downloads.

## Turn it on

1. Open **Settings → Modules**.
2. Choose **Turn on** for **Indexers**, and then for **Downloaders**, which needs it.
3. Choose **Set up download clients**.

**Settings → Download clients** is in the menu only while the module works. When you turn it off, no new
call starts, and Bloom keeps your clients and their passwords.

**Does not work** on the Modules page means that **Downloaders** is on and Indexers is off. An older version of
Bloom can leave it so. Turn on Indexers again.

## Add a client

WARNING: qBittorrent blocks an address for an hour after five wrong passwords. Check the password
before you try again.

1. In your client, make a category that is only for Bloom.
2. Choose **Add download client**, and then the kind.
3. Enter a name, and the address as Bloom reaches it. It can be in your own network.
4. Enter what the client asks for:

   | Client | Oldest version | What to enter |
   |---|---|---|
   | SABnzbd | 4.2.0 | the API key. The NZB key is not enough |
   | NZBGet | 16 | a user and its password. The restricted user is enough |
   | qBittorrent | 5.0.0 | a user and its password, or from 5.2.0 on an API key without a user |

5. Choose **Show categories**, and then the category.
6. Choose **Check and save**.

Bloom signs in, and checks the version and the category. A client that does not pass is not saved:

| Bloom says | What to do |
|---|---|
| the client refuses this key, or this user or password | copy it again from the settings of the client |
| this key or user can only add jobs | enter the API key of SABnzbd, or another user of NZBGet |
| this version is too old | update the client |
| the client does not have this category | choose **Show categories**, or add it in the client |
| the client does not accept the host name or the port | allow the host name in the client, or enter its IP address. qBittorrent also wants the port that it uses itself, so give its container the same port outside |

NZBGet cannot pass on an emoji in the name of a category. Give the category another name there.

## Watch, change, or remove a client

- **State** says whether the client works. Bloom asks every 30 seconds. Two failed checks in a row count as a
  failure, and the home page lists it too.
- **Login refused** is only for qBittorrent. Bloom does not try the password again by itself, so that
  qBittorrent does not block it. Enter the new password with **Edit**, or repair it in qBittorrent and choose
  **Test**.
- **Edit** keeps the stored password or key when you leave the field empty. Another kind, user, scheme, host, or
  port needs it again.
- **Test** signs in again, and says which version answers. When qBittorrent merges trackers, it says that
  Bloom will give it no torrents. Turn off that setting.
- **Remove** also deletes the password or key in Bloom. The client and its jobs go on.

Bloom never shows a stored password or key.

## Send a release

You need `downloads.manage` and `releases.search` for this.

1. Open [**Find releases**](indexers.md#find-releases), or choose it on the page of a movie or a series.
2. Choose **Send to** beside a result. When several clients take this kind of release, Bloom asks which one.

- SABnzbd and NZBGet take NZB files, and qBittorrent takes torrents. Above the results, Bloom says when you have no
  client for some of them.
- Bloom adds the download at once and sends it then. Choose **See it** to follow it.
- A second click for the same release and client sends nothing new while the first download is open. When it has ended,
  the release is sent again.
- Each file counts for the daily limit of files of the site.
- A result that somebody [blocked](#block-a-release) has no **Send to**, and says **Blocked**.

Scripts can use [the API](api.md#send-a-release-to-a-download-client).

## Follow the downloads

**Downloads** is in the menu for everybody with `downloads.manage`, while the module works. It has every download
that Bloom sent, the newest first, in three views, and the releases that are [blocked](#block-a-release) in a fourth one:

| View | What is in it |
|---|---|
| **Needs you** | uncertain, stalled, missing, failed, a job that the client holds for your attention, one that you removed and whose files are left, or one that finished 14 days ago and that nobody handled |
| **Running** | everything that goes on by itself |
| **Ended** | finished, given up, paused by Bloom, or handled, and every job whose client you removed from Bloom |

- **Details** has the name of the release, its site, the name of the job or its tag, and the folder where the client put the files. Bloom does not
  move them. Move them into your library yourself.
- The page reads the list again every few seconds. Bloom asks the clients every 10 seconds while a download runs,
  however many people look.
- **Last seen** is when the client last spoke of the job. While a client does not answer, its downloads keep their
  last state.
- **Give up** ends a download that waits, was not sent, or is uncertain. It removes nothing at the client.
  If its job shows up there within a day, Bloom follows it again.

**Stalled** means that the client says that it downloads, and no part of it came for 60 minutes. Each client has its own
time under **Stalled after** in its settings. Time in a queue, in a pause, or without an answer of the client does not
count. Bloom only shows it: look in the client whether it still has a source. qBittorrent before 5.3 does not tell
Bloom that it is paused as a whole, so its downloads can show as stalled then.

**Missing** means that the client has not had the job for 5 minutes, although it was not done. Somebody can have removed
it there. **Retry** sends the release again. When the first job comes back, there are two. A finished or failed
download stays what it is, and says **Not at** the client **any more**.

**Handled** says that you dealt with what a job left: you moved its files, or you do not want them. It is there for a
job that finished, failed, is missing, or needs attention, and for one whose client you removed. It changes nothing at the
client, and the download stays under **Ended** with its folder. You can then send the same release again. When somebody starts the job again at the client within a
day, Bloom follows it again. Moving its files in qBittorrent does not count as that. Without **Handled**, a finished download comes back to **Needs you** after 14 days.

**Retry** sends the release of a download that failed or is missing once more, to the same client, also after you removed the failed job, with or without its files. It is a new download with
the same title, and the old one goes to **Ended**. It fetches the file again, so it also counts for a daily limit of the site.
You need `releases.search` too. The row says why when Bloom cannot do it: the client was removed, the site does not have the
file any more, or a failed torrent is still in qBittorrent, which takes no torrent twice. Remove that one first with **Remove…**. The new
torrent has a folder of its own, so it never takes files that are left of the old one, and begins from zero.

SABnzbd has settings for duplicates. They do not stop a retry of a failed job. A release that SABnzbd **finished** before can be
refused, paused, or failed there when you send it again, and Bloom shows which.

**Remove…** takes a job out of its client. Bloom first asks the client, and then says where the files are and what
it can do. It keeps the files, except when you choose to delete those of a torrent.

| | What Bloom offers |
|---|---|
| SABnzbd, each job that it does not check, unpack, or move now | **Remove the job, keep its files**. What an unfinished job has stays in the folder of SABnzbd for incomplete downloads |
| NZBGet, finished | **Remove the job, keep its files** |
| NZBGet, waiting, downloading, or paused | **Pause it there**. NZBGet would delete what it has of the job. The job and its folder stay, and Bloom follows it no more. When somebody resumes it within a day, Bloom follows it again |
| NZBGet, failed or held for your attention | nothing, because NZBGet can delete the whole folder with the job, also files of others. Look at the folder, and remove the job in NZBGet |
| qBittorrent, each torrent whose files it does not move now | **Remove the job, keep its files**. It is not seeded any more after that. What an unfinished torrent has stays too, and a file can have the ending `.!qB`. You can also choose to delete its files, see below |

1. Choose **Remove…**, and read the question. When the job changes before you answer, Bloom does nothing and says so. When
   it ends while NZBGet pauses it, it does not count as paused, and **Downloads** shows how it ended.
2. Choose what it offers. When its files stay, the download comes to **Needs you** as **Removed**, because they still
   take space.
3. Deal with the files, and choose **Handled**.

**To delete the files of a torrent:**

WARNING: the files are gone for everybody who uses them, also for your media library, when it plays them from this
folder. Bloom cannot bring them back.

1. In the question, choose **Delete them too**. It shows how many files there are, their size, and the first 20.
2. Read the list, and choose **Delete**. Bloom reads everything again directly before. When one file is not as you saw it,
   or the question was open for more than 10 minutes, Bloom deletes nothing and says so.
3. Bloom looks into the folder afterwards. Only when the files are gone, the download goes to **Ended** with them.
   Otherwise it comes to **Needs you** and names the folder, because qBittorrent does not say when it cannot delete.
   Only a file that Bloom saw before, and does not see after, counts as gone. So a download with a hidden file, with a
   folder that qBittorrent may not read, or with files in more than 50 folders comes to **Needs you** too. A file of which nothing was ever written, because
   nobody wanted it or it had not begun, does not count.

qBittorrent has a setting that moves the files to a trash instead. It is on in 5.0.0, and off in later versions. Then the
question and the download say so, because the files still take space there. In a container, that trash can fail, and the files stay where they are. Bloom tells you then.

Only the files of this torrent go, and folders that are empty then. Files of others in the same folder stay. Bloom
offers no deletion when another torrent of this qBittorrent has one of the files, when more than 50 others lie in the
same folder, while the files are checked, or when qBittorrent finds none of them. Then a disk can be away, and the files
are there again when it is back. It cannot see a second client that uses the same folder, a link to one of
the files, or a file that somebody puts there under the same name. SABnzbd and NZBGet can only delete a whole folder,
with files of others in it, so Bloom never asks them to.

Some sites with torrents want each of them seeded for a time, or up to a ratio. When the site said so with the result,
the question has its wish and what the torrent has so far. Bloom only tells you. Many sites are content with one of
the two. Bloom cannot know that, so it warns when either is missing. It knows nothing about a download from
before this version, or from a site that does not say it, so look at the rules of the site yourself.

When the answer of the client is lost, Bloom does not ask again. It says so, looks whether the job is gone, and offers
**Remove…** again when it is still there. When the files were to go too, look yourself whether they are gone.

**Uncertain** means that the client can have the job, but its answer was lost. Bloom goes on looking for it and
never sends it again by itself.

1. Choose **Send again**. The question says what to look for in your client: the name of the job, or the tag of the
   torrent in qBittorrent.
2. If it is there, choose **Cancel** and wait. Bloom finds it by its mark, when nobody has removed that from the name or the tags.
3. If it is not there, choose **Send again**. Sending also needs `releases.search`.

WARNING: when the client has the first job all the same, **Send again** makes a second one.

## Block a release

Block a release that is broken, fake, or not what its name says. Nobody can send it then, until somebody unblocks it.
Bloom never blocks anything by itself.

1. Choose **Block…** beside a download under **Needs you** or **Ended**, or beside a result of a search. For a result, you
   need `releases.search` too.
2. Choose **Block**.

- It changes nothing at the client, and removes no files.
- A download that failed, is missing, or was removed then counts as handled, and goes to **Ended**. Its row still has the
  folder of the files.
- Other downloads of this release that wait are not sent any more. They go to **Needs you** as **Not sent**, because
  somebody else can have sent them.
- You can still save the file of a blocked release from the results.

**Blocked** lists each blocked release with its site, who blocked it, and when. **Unblock** lets everybody send it again.
Everybody with `downloads.manage` can unblock it.

Bloom knows a release by its name at its site, and a torrent also by its content, when Bloom had its file. So these things
can still be sent:

- the same Usenet release from another site
- a release that somebody uploaded again
- the same files in another torrent
- the same torrent from another site, when you blocked a result that Bloom never sent
- a release of a site that you removed and added again
