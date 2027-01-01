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

**Dates in JSON answers.** 91 files, all with JSON answers, read a date in the form
`MM/dd/yyyy HH:mm:ss`, although the sites send ISO 8601. 89 of them say why in a comment, for example
[97d.yml, line 96](https://github.com/Prowlarr/Indexers/blob/ed76c8a33982323ed26881b330c68d103a95b83d/definitions/v11/97d.yml#L96):
`"2026-12-15T19:52:15.389850+00:00" is returned by Newtonsoft.Json.Linq as 12/15/2026 19:52:15`. So the
app for which they were written changes such a date before the first filter sees it. Bloom must do the
same when it reads JSON. What happens to an offset other than `+00:00` is not in the comments.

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
| `validfilename` | removes ``< > : " / \ | ? *`` and control characters | description: `aFile?Name>With<Invalid*Symbols` becomes `aFileNameWithInvalidSymbols`. The other characters: what Windows refuses |
| `diacritics` | `Ž` becomes `Z`. A letter of its own stays, such as `Đ` | description, with this example |
| `validate` | keeps the words of the list, in small letters, separated by ", ". Spaces and ``, / . ) ( ; [ ] " | :`` separate words. `_` stands for a space in a word | description, with its example. Each word once: Bloom |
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
| Oldest version for Bloom | 4.0, not confirmed | 16, which brought parameters for a job | 5.0 |
| ID of a job | given when it is added | a number, given when it is added | the hash, known before |
| Files of a failed or unfinished job | deleted only on request, and then the **whole folder** | the folder of most failed jobs is deleted **with the entry**, whole | on request, **only the files of the torrent**. A folder goes only when it is empty |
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
| Queued | Queued, Propagating | QUEUED, FETCHING | queuedDL, checkingDL, checkingResumeData |
| Downloading | Downloading, Fetching | DOWNLOADING | downloading, forcedDL, metaDL, forcedMetaDL, stalledDL |
| Paused | Paused | PAUSED | stoppedDL |
| Processing | QuickCheck, Verifying, Repairing, Extracting, Moving, Running | PP_QUEUED to PP_FINISHED | moving |
| Finished | Completed | SUCCESS/… | uploading, forcedUP, queuedUP, stalledUP, checkingUP, stoppedUP |
| Needs attention | | WARNING/… | |
| Failed | Failed | FAILURE/…, DELETED/… | error, missingFiles |
| Unknown | any other | any other | any other |
