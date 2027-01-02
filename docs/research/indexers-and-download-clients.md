# Indexers and download clients

Facts for specs [0004](../../specs/0004-module-switches-and-indexers.md),
[0005](../../specs/0005-downloaders.md), and [0007](../../specs/0007-sites-without-an-api.md). Read on
2027-01-01 from documents and source code. Nothing was run against a real site or client.

## 1. Newznab and Torznab

- [Newznab functions](https://inhies.github.io/Newznab-API/functions/),
  [errors](https://newznab.readthedocs.io/en/latest/misc/api.html), and the
  [Torznab 1.3 draft](https://torznab.github.io/spec-1.3-draft/torznab/Specification-v1.3.html).
- The key is part of the address of a call, so logs and traces can leak it.
- The list of abilities usually needs no key. Only a search proves the key.
- Prowlarr names 18 Newznab and 3 Torznab sites, and has a generic entry for each.

## 2. The definition set

Source: [Prowlarr/Indexers at ed76c8a](https://github.com/Prowlarr/Indexers/tree/ed76c8a33982323ed26881b330c68d103a95b83d)
of 2026-12-29. License: not declared. The
[README](https://github.com/Prowlarr/Indexers#definitions-from-jackett) says that most files come from
Jackett, in a daily sync.

| Measure | Value |
|---|---|
| Definitions | 577: 576 in format version 11, which is current, and 1 in version 12 |
| Size | 3.6 MB, and 65 KB for the largest file |
| Archive of the repository | 0.7 MB, or 4.1 MB and 635 entries when unpacked. GitHub serves it through a redirect from `github.com` to `codeload.github.com` |
| Answers | web page 393, JSON 148, XML 36 |
| Login | GET 158, pasted cookie 138, form 127, none 79, POST 75 |
| Pairs of answer and login in use | 10 |
| Filters in use | 22 |
| With a captcha, always a picture | 43 |
| That mention a bot-check helper | 54 |
| That name a fixed other host, or a host from a setting, in a path | at most 6 |
| With an `http` address | 85 |
| With expressions that need to look around, or other syntax that Go refuses | 38 |
| With selectors that the Go library cascadia clearly refuses | 2. Eight more need the template to be filled first |

| Step | Definitions that declare no more than this |
|---|---|
| JSON and XML, without a login form | 181 (31%) |
| + web pages, with a cookie, GET, or no login | 348 (60%) |
| + form and POST login | 485 (84%) |
| + captcha | 523 (91%) |
| + helper | 577 (100%) |

These numbers say what the files declare. They do not say that a site works.

Bloom can use 571 of them (99.0%). CI counts that for each pull request, and demands at least 549. The others have a
selector or a template that Bloom cannot read: 97d, ebookbay, puntotorrent, siambit, tasmanit, and unlimitz.

**Dates in JSON answers.** 91 files, all with JSON answers, read a date in the form
`MM/dd/yyyy HH:mm:ss`, although the sites send ISO 8601. 89 of them say why in a comment, for example
[97d.yml, line 96](https://github.com/Prowlarr/Indexers/blob/ed76c8a33982323ed26881b330c68d103a95b83d/definitions/v11/97d.yml#L96):
`"2026-12-15T19:52:15.389850+00:00" is returned by Newtonsoft.Json.Linq as 12/15/2026 19:52:15`. So the
app for which they were written changes such a date before the first filter sees it. Bloom must do the
same when it reads JSON. What happens to an offset other than `+00:00` is not in the comments. Bloom
changes the date to UTC first.

**Other values in JSON answers.** The files compare `true` and `false` as `True` and `False` (141 of each), and
a factor of 1.0 as a text without a dot: 31 of them tell free results by
`down_multiplier:contains(.)`. A list becomes one text with commas, as the description asks for genres.

**Web pages.** The files are written for
[Jackett at 5b90129](https://github.com/Jackett/Jackett/blob/5b90129dc31d25ebd17ab1dfec263124ac71ed08/src/Jackett.Common/Indexers/Definitions/CardigannIndexer.cs),
which reads pages with AngleSharp. What the description of the format leaves open is from its source, read on
2027-01-02:

- `:contains` tells small and capital letters apart
  ([AngleSharp](https://github.com/AngleSharp/AngleSharp/blob/main/src/AngleSharp/Css/Dom/Internal/TextContainsMatcher.cs)).
  The Go library cascadia does not, so Bloom gives it an expression.
- A selector can find the row itself, and not only what is in it.
- `after` moves the content of the next rows into the row before the fields are read.
- `dateheaders` looks at each element before the row, and then before the parent of the row.
- A relative link starts at the page of the search.
- With `download`, the link of a result leads to a page. `before` is a call ahead of it, whose status does not matter.
  The first of `selectors` that leads to a torrent counts. `infohash` makes a magnet link. Jackett adds public trackers
  to that link, and Bloom does not.

**What each filter means.** "Description" is the
[description of the format](https://github.com/Jackett/Jackett/wiki/Definition-format#filters), read on
2027-01-01. "Files" are the public definitions at the version above. "Bloom" is a choice that neither of them
decides.

| Filter | Meaning | From |
|---|---|---|
| `append`, `prepend` | adds the text, which can be a template | description |
| `replace` | replaces every match of the text, and nothing for an empty text | description. Empty text: Bloom |
| `re_replace` | replaces every match of the expression, with the syntax of .NET for the groups: `$1`, `${name}`, `$$` | description, which refers to .NET |
| `regexp` | the first group of the first match. Without a match or a group, an empty text | description. Empty text: Bloom |
| `split` | the part with that number from 0. The separator is one character. A negative number counts from the end | description. Negative: files (`nyaasi`, `["=", -1]`). A missing part is an error, so that an optional field gets its default: Bloom |
| `trim` | removes spaces, or each character of the argument, at both ends | description: "a set of specified characters" |
| `tolower`, `toupper` | small or capital letters | description |
| `querystring` | the decoded value of that name in an address. Only text after `?` counts | description. Without the name, an empty text: Bloom |
| `urldecode`, `urlencode` | as in the query of an address, so a space is `+`, in the encoding of the site | description. Encoding: files of sites that are not in UTF-8, such as `p2pbg` |
| `htmldecode` | `&amp;` and the like become characters | description |
| `base64decode` | text from base64. Both alphabets, with or without `=` at the end | description, whose example has no `=`. Alphabets: Bloom |
| `validfilename` | removes ``< > : " / \ \| ? *`` and control characters | description: `aFile?Name>With<Invalid*Symbols` becomes `aFileNameWithInvalidSymbols`. The other characters: what Windows refuses |
| `diacritics` | `Ž` becomes `Z`. A letter of its own stays, such as `Đ` | description, with this example |
| `dateparse`, `timeparse` | reads the value in a form of .NET. Without a zone it is in UTC. A value that does not fit stays, for the next filter | description for the form. The value stays: files, which try one form after the other |
| The same, without a year or a day | the last such date or time, and never one after the search. A site that does not name its zone can be 14 hours ahead | Bloom. Files: `bluebird`, `btetree`, and `1337x` have dates without a year |
| `timeago` | goes back by each amount with an English unit: `2 hours and 1 day` | description |
| `fuzzytime` | `now`, `Today`, `Yesterday`, a weekday with a time, seconds since 1970, a date without a year, or what `timeago` reads. `Yesterday` alone is 24 hours before the search. The month comes before the day | description, with these examples. The argument for the British order is refused, because no public file has it |
| `validate` | keeps the words of the list, in small letters, separated by ", ". Spaces and ``, / . ) ( ; [ ] " \| :`` separate words. `_` stands for a space in a word | description, with its example. Each word once: Bloom |
| `andmatch` | keeps a row whose title has all words of the search. With a number, only that many characters of the search count | description: "contain all words from the search string". A word can be a part of a longer one, and marks such as in `é` do not count: Bloom |

Go libraries that Bloom would add: [cascadia](https://github.com/andybalholm/cascadia)
(BSD-2-Clause) for selectors, and [regexp2](https://github.com/dlclark/regexp2) (MIT) for expressions,
with a time limit. Both are pure Go and had changes in December 2026 or later.

## 3. Sites with their own code

48 in [Prowlarr at 1314881](https://github.com/Prowlarr/Prowlarr/tree/1314881651a95fa726c6c0edd7207c5162113a02/src/NzbDrone.Core/Indexers/Definitions),
without obsolete ones.

| Group | Sites |
|---|---|
| 1. Radarr or Sonarr have them too: 5 | BroadcastheNet, FileList, HDBits, IPTorrents, PassThePopcorn |
| 2. Gazelle family: 8 | AlphaRatio, BrokenStones, DesiGaane, DICMusic, GazelleGames, GreatPosterWall, Orpheus, Redacted |
| 3. AvistaZ family: 5 | AnimeZ, AvistaZ, CinemaZ, ExoticaZ, PrivateHD |
| 4. Others with an API or a feed: 13 | AnimeBytes, BeyondHD, Headphones, Knaben, MTeamTp, MyAnonamouse, Nebulance, NzbIndex, SceneHD, SubsPlease, TorrentDay, TorrentsCSV, TorrentSyndikat |
| 5. Others, read from web pages: 17 | Anidex, Anidub, BakaBT, BitHDTV, ImmortalSeed, Libble, NorBits, PixelHD, PreToMe, RevolutionTT, RuTracker, Shazbat, SpeedCD, Toloka, TorrentBytes, Uniotaku, XSpeeds |

20 more entries exist in one of the other apps only:

- 17 with own code in [Jackett at 5b90129](https://github.com/Jackett/Jackett/tree/5b90129dc31d25ebd17ab1dfec263124ac71ed08/src/Jackett.Common/Indexers/Definitions):
  Anilibria, AudioBookBay, BigBbs, BrasilTracker, Crumbs, DivxTotal, DonTorrent, EpubLibre, EraiRaws,
  HDRTorrent, LostFilm, Magnetico, MejorTorrent, RevoPeers, Simurg, TamilMV, and TVStore. The names were
  compared by file name only.
- 3 generic kinds: RSS feeds, TorrentPotato, and Fanzub.

## 4. Bot checks

[FlareSolverr](https://github.com/FlareSolverr/FlareSolverr) opens a page in a real Chrome, and returns
the page and its cookies. "Web browsers consume a lot of memory." Prowlarr's
[guide](https://wiki.servarr.com/prowlarr/faq) says that the helper and the app must use the same public
address for the cookies to work.

## 5. Download clients

| | SABnzbd | NZBGet | qBittorrent |
|---|---|---|---|
| Sign-in | API key. The "NZB key" can only add | user and password. The "restricted user" can do what Bloom needs | API key from Web API 2.14.1, before that user and password |
| Oldest version for Bloom | 4.2.0, see [below](#sabnzbd-420-and-521) | 16, see [below](#nzbget-164-211-and-263) | 5.0 |
| ID of a job | given when it is added | a number, given when it is added | the hash, known before |
| Files of a failed or unfinished job | deleted only on request, and then the **whole folder**. Before 4.2.0, a failed job always loses it | the folder of most failed jobs is deleted **with the entry**, whole | on request, **only the files of the torrent**. A folder goes only when it is empty |
| Files of a finished job | no deletion through the API | no deletion through the API | as above |

Sources:

- SABnzbd: [API](https://sabnzbd.org/wiki/configuration/5.2/api),
  [history](https://github.com/sabnzbd/sabnzbd/blob/develop/sabnzbd/api.py), and
  [removal of a folder](https://github.com/sabnzbd/sabnzbd/blob/develop/sabnzbd/filesystem.py).
- NZBGet: [adding](https://nzbget.com/documentation/api/append/),
  [changes](https://nzbget.com/documentation/api/editqueue/), and
  [removal from the history](https://github.com/nzbgetcom/nzbget/blob/develop/daemon/queue/HistoryCoordinator.cpp).
- qBittorrent: [Web API](https://github.com/qbittorrent/qBittorrent/wiki/WebUI-API-(qBittorrent-5.0)),
  [its changes](https://github.com/qbittorrent/qBittorrent/blob/master/WebAPI_Changelog.md), and
  [removal in libtorrent](https://github.com/arvidn/libtorrent/blob/RC_2_0/src/storage_utils.cpp).
- qBittorrent adds the trackers of a second copy to the first one only when
  [that option](https://github.com/qbittorrent/qBittorrent/blob/release-5.0.0/src/base/bittorrent/sessionimpl.cpp)
  is on. It is off by default.

### States

| State in Bloom | SABnzbd | NZBGet | qBittorrent |
|---|---|---|---|
| Queued | in the queue: Queued, Propagating, Checking, Grabbing, and each "Downloading" after the first | QUEUED, FETCHING | queuedDL, checkingDL, checkingResumeData |
| Downloading | in the queue: the first Downloading or Fetching | DOWNLOADING | downloading, forcedDL, metaDL, forcedMetaDL, stalledDL |
| Paused | Paused, and the jobs of a paused queue without the priority Force | PAUSED, and QUEUED in a paused queue with a priority below 900 | stoppedDL |
| Processing | in the history: Queued, QuickCheck, Verifying, Repairing, Fetching, Extracting, Moving, Running | PP_QUEUED to PP_FINISHED, QS_QUEUED, QS_EXECUTING | moving |
| Finished | Completed | SUCCESS/… | uploading, forcedUP, queuedUP, stalledUP, checkingUP, stoppedUP |
| Needs attention | | WARNING/… | |
| Failed | Failed | FAILURE/…, DELETED/… | error, missingFiles |
| Unknown | any other | any other | any other |

### SABnzbd 4.2.0 and 5.2.1

Checked on 2027-01-01 with the real programs in containers, and a made-up news server. 4.0.0 and 4.1.0
ran too, for the first point.

- **Before 4.2.0, a failed job cannot be removed without its files.** The API has `del_files`, but 4.0.0
  and 4.1.0 ignore it for one job in the history, and delete its folder with everything in it, also a
  file of somebody else. 4.2.0 and 5.2.1 leave all files of an unfinished, a failed, and a finished job.
- **The key can go into the body of a POST**, so it needs to be in no address.
- **A wrong key and the NZB key get the same answer**, `403` with "API Key Incorrect". An upload without a
  file tells them apart: the NZB key gets "expects one parameter". That adds nothing.
- **An unknown category is no error.** The job gets the default category. `get_cats` lists the real ones, in
  small letters.
- **A host name that SABnzbd does not know** gets `403` with "Hostname verification failed". It is a setting
  of SABnzbd, and no wrong key.
- **"Downloading" is the word for each job of a queue that runs**, also for those that wait. The first one downloads, and with several news servers a later one can get
  articles too. Only its bytes show that, from one answer to the next. In a paused
  queue, the jobs say "Queued", and only the queue says that it is paused.
- **A name is cut** after about 245 characters. A name with a slash, `{{`, or `password=` is cut there,
  because SABnzbd reads a password from the rest.
- **"Completed" does not mean complete.** For a release without repair files, of which one of three files
  was missing, 4.2.0 said "Completed" and 5.2.1 said "Failed".
- **The place of a finished job can be a file.** That happens for a job with one file.
- **An ID is `SABnzbd_nzo_…` in 4.2.0, and a UUID in 5.2.1.** A priority is a number or a word.
- **From 4.3.0 on (by its source, and seen in 5.2.1), a job that is taken out of the history stays in an
  archive**, unless the call has `archive=0`. The history shows archived jobs only with `archive=1`.

### NZBGet 16.4, 21.1, and 26.3

Checked on 2027-01-01 with the programs of both projects in containers, and a made-up news server. 15.0
ran too, for the oldest version.

- **Before 16, a broken NZB file leaves nothing behind.** Its answer is `0`. Since 16, it has a number and a job
  with "FAILURE/SCAN". The number `-1` is for a file that NZBGet could not store: seen with a name that
  is too long, and by its source also with a full disk.
- **The restricted user can do all that Bloom needs.** The user that only adds gets "Access denied" as an
  answer with `200`. A wrong login gets `401` with nothing in it, and bans nobody.
- **The settings have each password in plain text** for the main user, and stars for the restricted one.
- **An escape such as `\u65e5` in a name is read wrongly.** A name with some of them loses its end. The same
  characters as plain UTF-8 stay, except that an emoji becomes a dot.
- **A category with an emoji cannot be used.** Its name has a dot there in each answer and in each call. The name
  with the dot is no category, so the files would go to another folder.
- **Only the part after the last slash counts as the name.** Characters that Windows does not take become `_`.
- **An unknown category is no error**, as at SABnzbd. The job keeps the word.
- **The same file twice is "DELETED/COPY"**, without a download. The mode `FORCE` prevents that for the own job.
- **A removal deletes the folder, with files of others in it**, when the repair, the unpacking, or the password
  failed. It depends on `ParStatus`, `UnpackStatus`, and `DeleteStatus`, not on the shown status: a failed job
  that somebody marked as good says "SUCCESS/GOOD", and its folder is deleted too.
- **An unfinished job loses its files** with its entry. Files of others stay there.
- **"HistoryDelete" only hides a job.** It stays as the kind `DUP` with its name, in `history` with `true`.
  16.4 writes the lower half of its size with a sign, so 3 GB is negative there.
- **After a failed unpacking, `FinalDir` names the folder for finished files, and nothing is in it** (21.1 and 26.3). The files are in
  `DestDir`.
- **A paused queue does not show in its jobs.** They say "QUEUED", and only `status` says that it is paused.
- **21.1 loses a pause** that comes before the first part of a job has arrived. The answer is `true`, and the
  job goes on. A second pause after that part works. A pause while a job is unpacked says `true` and does nothing.

### qBittorrent 5.0.0, 5.2.0, and 5.3.2

Checked on 2027-01-01 with the official images in containers, without any tracker. 4.6.7 ran too: it has
the words "paused" and not "stopped", so it is too old.

- **The port of the address must be its own port**, and it must know the host name. It answers any other
  with `401` and "Unauthorized", before it looks at the login. A container with another outside port has this.
- **Without a login, the answer is `403` and "Forbidden".** So a call without one tells a wrong host name from
  a wrong password, which has `401` too since 5.2. Before, a wrong password had `200` and "Fails.".
- **Five wrong passwords ban the address for an hour**, also for the right one. A key still works then, and a
  wrong key bans nobody.
- **Keys exist since 5.2.0**, as `Authorization: Bearer`. An older version and a wrong key answer the same.
- **The cookie has another name since 5.2**, with the port in it. A session ends after an hour or a restart.
- **The states "stalledDL" and "metaDL" say little.** A paused session leaves its torrents at "stalledDL", and
  a folder without the right to write shows it first too. A magnet link has the size 0 until its data comes.
  Files that disappeared show as "missingFiles" only after a restart.
- **With a folder for unfinished downloads, `save_path` is not where the files are.** `download_path` is,
  until the torrent is finished. Afterwards it is still in the answer, so only `content_path` tells the truth.
  With the setting `incomplete_files_ext`, an unfinished file ends in `.!qB` on the disk, but not in the list.
- **5.0.0 counts the padding of a torrent in its size**, so the size can be more than that of the files.
- **With merging on, a second copy answers "Fails." (`409` since 5.2), and still adds its trackers** to the
  torrent that is there. The setting is off by default.
- **An unknown category is made without a word.** In the manual mode, its folder has no effect. In the
  automatic mode, it is the given path, a path below the general one, or its name there when it has none.
- **The ID of a hybrid torrent depends on the build.** The official images of 5.0.0 and 5.2.0 use the version 1
  hash and refuse a pure version 2 torrent. The one of 5.3.2 takes it, and uses the version 2 hash.
- **The ID of a magnet link can change.** In 5.3.2, a link with the version 1 hash has that as its ID. When its
  data comes from another computer and it is a hybrid torrent, its ID is the version 2 hash. The tag stays.
- **A hybrid torrent is found by its ID only.** The filter `hashes` returns nothing for its other hash, but
  adding a magnet link with that one is refused. Each torrent has both as `infohash_v1` and `infohash_v2`.
- **With a folder for unfinished downloads, a torrent lies in it directly**, outside of its own folder.
  `downloadPath` gives it one there, in all three versions.
- **A removal always answers `200`**, also for a torrent that is not there.
- **A removal without files leaves all of them.** One with files takes only those of the torrent. Files of
  others and their folder stay, and so does the torrent's own folder when it is empty. 5.0.0 moves the files
  to `.Trash-1000`, and 5.3.2 deletes them: the setting `torrent_content_remove_option` decides.
- **Another torrent with the same file still says that it is complete** after that file is deleted.
