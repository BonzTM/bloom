# 0003. Close the gaps of the apps for invites, statistics, and requests

- Status: draft
- Owner: BonzTM
- Criteria approved by, on:

This is slice 1 of spec 0002. It lists each gap that is left, and proposes to close it or to
drop it. The slice is done when each gap is closed or dropped by the owner.

## Problem

The operator still runs three older apps beside Bloom: one for invites, one for statistics,
and one for requests. A comparison on 2026-12-30 found what Bloom lacked. Eight changes have
closed most of it since then. The gaps below are left at commit `b0d19a3`.

The operator's three installations were read on 2026-12-31 to see which features are in use.

## Outcome

The operator turns the three apps off, and nobody loses something that they use.

## Gaps To Close

| ID | Gap in Bloom today | In use now |
|---|---|---|
| G-1 | Bloom does not choose the numbering type of a series, and Sonarr's lookup does not mark anime. So anime is added as an ordinary series. The person must also know which profile is for anime | Yes. The requests app sends anime to its own profile, with anime numbering |
| G-2 | Bloom knows who asked for a title and who follows it, but has no address for a person. Each message goes to the fixed recipients of a channel, once for each person | Yes. People are named in Discord messages, and some get email |
| G-3 | Nobody can report a problem with a title, such as wrong audio or missing subtitles | Yes, each year since 2022, with comments |
| G-4 | Approval without waiting needs `requests.approve`, which also shows and decides the requests of everyone, and removes the quota | Yes |
| G-5 | A person can follow a title, but no page lists what they follow. A movie and a series with the same TMDB number count as one | Yes, as a watchlist |
| G-6 | After signup, the page tells a guest how to sign in and links the server. The operator cannot add help of their own | Yes, a few short pages |
| G-7 | No report shows how a library grows. `docs/requirements.md` asks for it | Not in the older apps |
| G-8 | Peak streams miss a watch that was paused for more than two days ([#197](https://github.com/BonzTM/bloom/issues/197)) | Not in the older apps |

## Gaps To Drop

"Later" means that spec 0002 has a place for it. "Dropped" means that nobody plans it.

| Gap | Proposal | In use, and reason |
|---|---|---|
| IP address and place of each stream | dropped, decided by the owner on 2026-12-31 | Stored for almost every play. It is personal data, and no report in Bloom needs it. The history of it is lost when that app goes |
| Requests, watchlists, and problem reports that the older app holds | not moved | The operator decides the waiting requests and closes the open reports before the switch. People follow their titles again. The database of the older app is kept as an archive |
| Scheduled backup | later, slice 3 | The operator's database has a daily backup outside Bloom |
| API keys | later, slice 3 | The invites app has none |
| Size and path of files, removing files from a request | later, slices 4 and 5 | They belong to the modules that own files and cleanup |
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
| AC-3 | G-2 | a person who asked for a title, one who follows it, and one with no part in it. Each has a Discord ID and a confirmed email address | the title becomes available | the shared channel gets one message. On Discord it names the first two and nobody else. Those two get one email each, at their own address. The third gets nothing. Only a stop of Bloom in the middle can repeat a message (ADR 0009) | test Discord and mail server |
| AC-4 | G-2 | a person who turned the message off, one with an address that is not confirmed, and one who removes their contact while a message waits | the event happens | none of them is named or gets an email. The channel still gets its message. Choices and followed titles from before the upgrade still count | the same test servers, with a person who gets the message as control |
| AC-5 | G-2 | a Discord ID or an email address of one person | another account without `users.manage` tries to read, change, or confirm it, or someone reads the log | the answer is `403` or `404`, nothing changes, and the contact is in no answer and no log line. The person sees their own and can remove it | API test and log search, with the person as control |
| AC-6 | G-3 | a title in the library | a member reports a problem with video, audio, subtitles, or something else, for a season or an episode where it applies | people who handle reports see it in one list. The shared channel gets one message with the title and a link, without the text or the name of the member. The member and the handlers can comment. When it is resolved, the member gets one message | browser check with two accounts, test channel |
| AC-7 | G-3 | a report of one person | another person who does not handle reports opens or changes it | the answer is `404`, and nothing changes | API test, with a handler as control |
| AC-8 | G-4 | an account with the new permission and without `requests.approve` | it asks for a title within its quota, and then beyond it | the first is approved at once. The second is refused as for everyone. It cannot see or decide the request of another person. An approver still has no limit | API test, with an ordinary member and an approver as controls |
| AC-9 | G-5 | a person who follows a movie and a series with the same TMDB number | they open their list and remove the movie | both were listed, each with its state. The series stays and still sends its message. An entry from before the upgrade still works for both kinds, and the list asks which one is meant. Following gives no right to request. Nobody else can read the list | browser check, API test with a second account, upgrade test |
| AC-10 | G-6 | a help text for each of two servers | a guest finishes signup on one of them, and later opens the help again while signed in with an account that is linked to that server | they see the text of that server below the sign-in help of today. An account without a link to that server, and an anonymous visitor, do not get it. Scripts, event handlers, and `javascript:` links in the text do not run | browser check, API test for each reader |
| AC-11 | G-7 | a library with 10 titles after the upgrade. Then 2 are added on day 1, 1 leaves on day 2, and the same one returns on day 3 | the operator opens the growth of these days | the totals at the end of each day are 12, 11, and 12. A title is a movie or a series, not an episode. Days follow the time zone of the statistics page. Days before the upgrade show additions only, and the page says so | database suite on both engines |
| AC-12 | G-8 | two watches that play at the same time after one of them was paused, once for 3 days and once for 30 days | the operator opens peak streams for that day, and for a day within the pause | the first shows 2. The second counts only the stream that played. A stream that starts in the second when another ends does not count as a second one. People who are left out of statistics do not count | test on both engines that fails at `b0d19a3` |
| AC-13 | all | an account without the permission for a new page or setting | it opens or changes it | the answer is `403`, and nothing changes. AC-7 has its own answer | API test for each new route |
| AC-14 | all | an installation on each database. After the upgrade, the owner and a member get each new permission | the operator goes back one version, and then upgrades again | on the older version both can sign in, open their roles, and do what they could before. Nobody can do more. Every record of before is usable. After the second upgrade, the new permissions are there again | the older and the newer binary, on both databases |

## Before An App Is Turned Off

The three apps stay on until the operator has checked these on the real installation. Tests
with stand-ins do not replace this.

1. Guests and members can reach Bloom from outside, with the same protection as the app that
   it replaces.
2. Each end date and its action in the invites app is set in Bloom too. Each open invite is
   revoked there, and made again in Bloom where it is still needed.
3. An invite creates a real user with the chosen libraries. The user is then disabled and
   deleted.
4. The history of the statistics app is imported. The number of plays and the total watch time
   are compared, and each difference is explained.
5. No request waits and no problem report is open in the requests app.
6. A movie, a season, and an anime series are requested by a member, and each one arrives with
   a message.
7. No other tool still reads the app.
8. The app has a backup, and a test shows that it can be restored.

Then the app is stopped, and starting it again is the way back. Users, end dates, requests, and
plays that came to Bloom in between are not in the older app. The operator adds what matters by
hand. Its data is deleted only after a separate decision of the owner.

## Non-Goals

- New sources, engines, or switches. Spec 0002 has them.
- Copying the look or the names of the older apps.

## Must Not Change

- Existing API routes, error codes, and permission names. New ones can be added.
- `requests.approve` still approves its own requests at once, without a quota.
- What people chose under **My notifications**, and the titles that they follow.
- Bloom never stores the password of a guest.
- Watch history and contact data stay visible only to their owner and to people with the
  permission for them.

## Assumptions And Open Questions

| Question | Default that applies without an answer |
|---|---|
| Who sets a Discord ID? | A person with `users.manage`. Bloom cannot check who owns an ID, and a wrong one disturbs a stranger. |
| Does a personal choice silence the shared channel? | No. Today it does. The channel belongs to the operator, who chooses its events. |
| Who handles problem reports? | People with a new permission. The owner role has it. |
| May everyone see the reports of others, as in the older app? | No. A person who reports a problem that is already open is told so, without the name of the other person. |
| What marks a title as anime? | The anime keyword of TMDB, as in the older app. The numbering type is a setting of the profile. |
| Do the slices wait for the module system? | No. They change other parts, so both can go on. The one that merges second adapts. |

## Slices

Each one is a pull request of its own, or a few.

1. G-1, anime. The result is wrong today, and it is the smallest.
2. G-2, messages to the person.
3. G-3, problem reports. They use slice 2 to tell people.
4. G-4, G-5, and G-6.
5. G-7 and G-8.
