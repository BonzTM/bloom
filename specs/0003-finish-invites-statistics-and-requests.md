# 0003. Finish invites, statistics, and requests

- Status: approved
- Owner: BonzTM
- Criteria approved by, on: BonzTM, 2026-12-31, for AC-1 to AC-14 and both lists of gaps

This is slice 1 of spec 0002. It lists each gap that is left, and says if it is closed, left for
later, or dropped. The slice is done when G-1 to G-8 are closed.

## Problem

Invites, statistics, and requests are the parts of Bloom that exist. A comparison with the usual
apps for these jobs on 2026-12-30 found what Bloom lacked. Eight changes have closed most of it
since then. The gaps below are left at commit `b0d19a3`.

To see which of them matter, the operator's own use of such apps was read on 2026-12-31.

## Outcome

For invites, statistics, and requests, Bloom does everything that the operator and their members
use today. This spec only builds Bloom. It does not move, change, or stop another app.

## Gaps To Close

| ID | Gap in Bloom today | Do people use it in such an app? |
|---|---|---|
| G-1 | Bloom does not choose the numbering type of a series, and Sonarr's lookup does not mark anime. So anime is added as an ordinary series. The person must also know which profile is for anime | Yes. Anime goes to its own profile, with anime numbering |
| G-2 | Bloom knows who asked for a title and who follows it, but has no address for a person. Each message goes to the fixed recipients of a channel, once for each person | Yes. People are named in Discord messages, and some get email |
| G-3 | Nobody can report a problem with a title, such as wrong audio or missing subtitles | Yes, each year since 2022, with comments |
| G-4 | Approval without waiting needs `requests.approve`, which also shows and decides the requests of everyone, and removes the quota | Yes |
| G-5 | A person can follow a title, but no page lists what they follow. A movie and a series with the same TMDB number count as one | Yes, as a watchlist |
| G-6 | After signup, the page tells a guest how to sign in and links the server. The operator cannot add help of their own | Yes, a few short pages |
| G-7 | No report shows how a library grows. `docs/requirements.md` asks for it | Not known |
| G-8 | Peak streams miss a watch that was paused for more than two days ([#197](https://github.com/BonzTM/bloom/issues/197)) | Not known |

## Gaps To Drop

"Later" means that spec 0002 has a place for it. "Dropped" means that nobody plans it.

| Gap | Decision | Use, and reason |
|---|---|---|
| IP address and place of each stream | dropped | It is personal data, and no report in Bloom needs it. Bloom does not record it, and an import leaves it out |
| Scheduled backup | later, slice 3 | The operator's database has a daily backup outside Bloom |
| API keys | later, slice 3 | None is in use |
| Size and path of files, removing files from a request | later, slice 5 | They belong to the modules that own files and cleanup |
| Requests on behalf of someone, changing the profile of a waiting request | later, Requests module | Use is not known. The operator can decline with a reason, and the person asks again |
| Messages in the browser, more notification services | later, Platform | A few old browser subscriptions. No other service is on |
| Messages when a person joins, a playback ends, a title is added, or a new version exists, and a monthly summary | later, Platform | None is on |
| Sign-in with a code from the media server | later, Platform | Use is not known. A password and single sign-on work |
| Sign-in with LDAP or a passkey | dropped | Not in use. Single sign-on can offer passkeys |
| Pages before signup, and steps that a guest must confirm | dropped | Not in use. G-6 covers the help after signup |
| Invites by email, one invite for several servers | dropped | Invites are rare, and there is one server |
| Own rows on the discovery page | dropped | Only the standard rows are in use |
| Approval without waiting for movies only, series only, or 4K only | dropped | Not in use. G-4 covers all kinds, and quotas differ by kind |
| List of blocked titles, rules that change a request | dropped | Both are empty |
| Genres for one person, a daily chart split by library, sorting history by column | dropped | Use is not known. Filters by person and library answer most of these questions |
| Translations, installing Bloom on a phone | dropped | Non-goals of spec 0002 |

## Acceptance Criteria

| ID | Gap | Given | When | Then | Proof |
|---|---|---|---|---|---|
| AC-1 | G-1 | an ordinary profile, and one for anime with its own quality, folder, and tags | a member asks for a title that TMDB marks as anime, and Bloom restarts between the approval and the sending | the anime profile was chosen first, and the member could change it. Sonarr has the series once, with the quality, folder, tags, and numbering type of the chosen profile. An ordinary series gets `standard`. Without an anime profile, the form chooses as today | running program with a test Sonarr, one title for each case |
| AC-2 | G-1 | a series that Sonarr already has | a member asks for another season | that season is monitored and searched. The numbering type, folder, quality, and the other seasons stay. There is no second series | test Sonarr, record before and after |
| AC-3 | G-2 | a person who asked for a title, one who follows it, and one with no part in it. Each has a Discord ID and a confirmed email address | the title becomes available | the shared channel gets one message. On Discord it names the first two and nobody else. Those two get one email each, at their own address. The third gets nothing. A message is not sent again after Bloom has stored that it was delivered. Before that, it can repeat, as ADR 0009 allows | test Discord and mail server |
| AC-4 | G-2 | a person who turned the message off, one with an address that is not confirmed, and one who removes their contact while a message waits | a request event happens, and then each of them starts to play something | for the request, none of them is named or gets an email, and the channel still gets its message. For playback, everything stays as today: whoever turned that message off is in no message to any channel. Choices and followed titles from before the upgrade still count | the same test servers, with a person who gets both messages as control |
| AC-5 | G-2 | a Discord ID or an email address of one person | another account without `users.manage` tries to read, change, or confirm it, or someone reads the log | the answer is `403` or `404`, nothing changes, and the contact is in no answer and no log line. The person sees their own and can remove it | API test and log search, with the person as control |
| AC-6 | G-3 | a title in the library | a member reports a problem with video, audio, subtitles, or something else, for a season or an episode where it applies | people who handle reports see it in one list. The shared channel gets one message with the title and a link, without the text or the name of the member. The member and the handlers can comment. Each time it is resolved, the member gets one message at each contact that they allow: email by default, and a mention on Discord only if they turned that on, because the channel then sees who reported the problem. Without such a contact, the member sees the state on their page | browser check with two accounts, test channel |
| AC-7 | G-3 | a report of one person | another person who does not handle reports opens or changes it | the answer is `404`, and nothing changes | API test, with a handler as control |
| AC-8 | G-4 | an account with the new permission and without `requests.approve` | it asks for a title within its quota, and then beyond it | the first is approved at once. The second is refused as for everyone. It cannot see or decide the request of another person. An approver still has no limit | API test, with an ordinary member and an approver as controls |
| AC-9 | G-5 | a person who follows a movie and a series with the same TMDB number | they open their list and remove the movie | both were listed, each with its state. The series stays. Then both titles become available, and the person gets one message for the series and none for the movie. The same holds with the kinds reversed. An entry from before the upgrade still works for both kinds, and the list asks which one is meant. Following gives no right to request. Nobody else can read the list | browser check, API test with a second account, upgrade test |
| AC-10 | G-6 | a help text for each of two servers | a guest finishes signup on one of them, and later opens the help again while signed in with an account that is linked to that server | they see the text of that server below the sign-in help of today. An account without a link to that server, and an anonymous visitor, do not get it. Scripts, event handlers, and `javascript:` links in the text do not run | browser check, API test for each reader |
| AC-11 | G-7 | a library with 10 titles after the upgrade. Then 2 are added on day 1, 1 leaves on day 2, and the same one returns on day 3 | the operator opens the growth of these days | the totals at the end of each day are 12, 11, and 12. A title is a movie or a series, not an episode. Days follow the time zone of the statistics page. Days before the upgrade show additions only, and the page says so | database suite on both engines |
| AC-12 | G-8 | two watches that play at the same time after one of them was paused, once for 3 days and once for 30 days | the operator opens peak streams for that day, and for a day within the pause | the first shows 2. The second counts only the stream that played. A stream that starts at the exact moment when another ends does not overlap it, and an overlap of 0.8 seconds does count. People who are left out of statistics do not count | test on both engines that fails at `b0d19a3` |
| AC-13 | all | an account without the permission for a new page or setting | it opens or changes it | the answer is `403`, and nothing changes. AC-7 has its own answer | API test for each new route |
| AC-14 | all | an installation on each database. After the upgrade, the owner and a member get each new permission | the operator goes back one version, and then upgrades again | on the older version both can sign in, open their roles, and do what they could before. Nobody can do more. Every record of before is usable. After the second upgrade, the new permissions are there again | the older and the newer binary, on both databases |

## Non-Goals

- New sources, engines, or switches. Spec 0002 has them.
- Moving data from another app, beyond the history import that Bloom has. Stopping another app.

## Must Not Change

- Existing API routes, error codes, and permission names. New ones can be added.
- `requests.approve` still approves its own requests at once, without a quota.
- What people chose under **My notifications**, and the titles that they follow.
- Bloom never stores the password of a guest.
- Watch history and contact data stay visible only to their owner and to people with the
  permission for them.

## Decisions

The owner decided these on 2026-12-31.

| Question | Decision |
|---|---|
| Who sets a Discord ID? | A person with `users.manage`. Bloom cannot check who owns an ID, and a wrong one disturbs a stranger. |
| May everyone see the reports of others? | No. A person who reports a problem that is already open is told so, without the name of the other person. |
| How does a person learn that their report is resolved? (2026-12-31) | Each person chooses: email by default, and a mention on Discord only if they turned that on. The setting says that others in the channel then see who reported the problem. AC-6 says this now. |

## Assumptions And Open Questions

| Question | Default that applies without an answer |
|---|---|
| Does a personal choice silence the shared channel? | Not for requests. Today it does. For playback it still does, because that message says what a person watches. |
| Who handles problem reports? | People with a new permission. The owner role has it. |
| What marks a title as anime? | The anime keyword of TMDB. The numbering type is a setting of the profile. |
| Do the slices wait for the module system? | No. They change other parts, so both can go on. The one that merges second adapts. |

## Slices

Each one is a pull request of its own, or a few.

1. G-1, anime. The result is wrong today, and it is the smallest.
2. G-2, messages to the person.
3. G-3, problem reports. They use slice 2 to tell people.
4. G-4, G-5, and G-6.
5. G-7 and G-8.
