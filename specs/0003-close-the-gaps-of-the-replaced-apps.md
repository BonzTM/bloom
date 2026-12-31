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
| G-1 | A series is always sent without a numbering type, so Sonarr treats anime as an ordinary series. The person must also know which profile is for anime | Yes. The requests app sends anime to its own profile, with anime numbering |
| G-2 | A message goes to the fixed recipients of a channel. The person who asked is not addressed | Yes. People are named in Discord messages, and some get email |
| G-3 | Nobody can report a problem with a title, such as wrong audio or missing subtitles | Yes, each year since 2022, with comments |
| G-4 | Approval without waiting needs `requests.approve`, which also shows and decides the requests of everyone | Yes |
| G-5 | A person can follow a title, but no page lists the titles that they follow | Yes, as a watchlist |
| G-6 | After signup, a page only says that the account is ready. `docs/requirements.md` asks for help to get started | Yes, a few pages |
| G-7 | No report shows how a library grows. `docs/requirements.md` asks for it | Not in the older apps |
| G-8 | Peak streams miss a watch that was paused for more than two days ([#197](https://github.com/BonzTM/bloom/issues/197)) | Not in the older apps |

## Gaps To Drop

"Later" means that spec 0002 has a place for it. "Dropped" means that nobody plans it.

| Gap | Proposal | Reason |
|---|---|---|
| IP address and place of each stream | dropped | The statistics app stores it for almost every play. It is personal data, and no report in Bloom needs it. **The history of it is lost when that app goes** |
| Requests stored in the older app | dropped | Bloom takes availability from the library. The operator decides the waiting requests before the switch. A person can ask again for a title that never arrived |
| Scheduled backup | later, slice 3 | The operator's database already has a backup outside Bloom |
| API keys | later, slice 3 | No key exists in the invites app |
| Size and path of files, removing files from a request | later, slices 4 and 5 | They belong to the modules that own files and cleanup |
| Requests for single episodes, or on behalf of someone | later, Requests module | The older app has no episodes. Its data does not show who asks for others |
| Messages in the browser, more notification services | later, Platform | A few old browser subscriptions exist. No other service is on |
| Changing the profile of a waiting request | later, Requests module | The operator can decline it with a reason, and the person asks again |
| List of blocked titles, rules that change a request | dropped | Both are empty |
| Invites by email, one invite for several servers | dropped | Invites are rare, and there is one server |
| Sign-in with LDAP or a passkey | dropped here | Not in use. Single sign-on can offer passkeys |
| Genres for one person, a daily chart split by library, sorting history by column | dropped | Filters by person and library answer the same questions |
| Translations, installing Bloom on a phone | dropped | Non-goals of spec 0002 |

## Acceptance Criteria

| ID | Gap | Given | When | Then | Proof |
|---|---|---|---|---|---|
| AC-1 | G-1 | a profile for ordinary series and one for anime | a person asks for a title that TMDB marks as anime | the anime profile is chosen before they send it, and they can change it. Sonarr gets the series once, with the type `anime`. An ordinary series gets `standard` | running program with a test Sonarr, both kinds |
| AC-2 | G-1 | a series that Sonarr already has | someone asks for another season | its type in Sonarr does not change | test Sonarr, record before and after |
| AC-3 | G-2 | two people with a Discord ID, and one email address that its owner confirmed | the title that one of them asked for becomes available | the Discord message names only that person. An email goes only to the address of the person who asked | test Discord and mail server, with the second person as control |
| AC-4 | G-2 | an address that nobody confirmed, a message type that the person turned off, and a person without a contact | an event happens | nothing goes to them. The message to the channel still arrives once | the same test servers |
| AC-5 | G-2 | a Discord ID or an email address | another account without `users.manage` reads any page or API answer, or someone reads the log | it is not there. The owner of the account sees it and can remove it | API test and log search, with the owner as control |
| AC-6 | G-3 | a title in the library | a person reports a problem with video, audio, subtitles, or something else, for a season or an episode where it applies | the operator sees it in one list and gets one message. Both can comment. When it is resolved, the person gets one message | browser check with two accounts |
| AC-7 | G-3 | a report of one person | another person without the permission to handle reports opens or changes it | the answer is `404`, and nothing changes | API test, with a handler as control |
| AC-8 | G-4 | an account with the new permission and without `requests.approve` | it asks for a title within its quota, and then beyond it | the first is approved at once. The second is refused as for everyone. It cannot see or decide the request of another person | API test, with an ordinary member as control |
| AC-9 | G-5 | a person who follows titles | they open their list | it shows each one with its state, and they can ask for it or stop following. Nobody else can read the list | browser check, API test with a second account |
| AC-10 | G-6 | a text that the operator wrote for a server | a guest finishes signup, or opens the page again later while signed in | they see the text with its links. A script in the text does not run. Without a text, the page is as today | browser check, one text with a script |
| AC-11 | G-7 | a library where titles were added on known days, and removed on known days after the upgrade | the operator opens its growth for a range of days | the count of each day matches those days, on both databases | database suite on both engines |
| AC-12 | G-8 | a watch that was paused for 3 days and then went on during another stream | the operator opens peak streams for that day | it shows 2, not 1 | test that fails at `b0d19a3` |
| AC-13 | all | an account without the permission for a new page or setting | it opens or changes it | the answer is `403`, and nothing changes. AC-7 has its own answer | API test for each new route |
| AC-14 | all | an installation at the version before | it upgrades, and later goes back one version | every record of before is there and usable | record comparison on both databases |

## Before An App Is Turned Off

The three apps stay on until the operator has checked these on the real installation. Tests
with stand-ins do not replace this.

1. Guests and members can reach Bloom from outside, with the same protection as the app that
   it replaces.
2. An invite creates a real user with the chosen libraries. The user is then disabled and
   deleted.
3. The history of the statistics app is imported. The number of plays and the total watch time
   are compared, and each difference is explained.
4. A movie, a season, and an anime series are requested by a member, and each one arrives with
   a message.
5. No other tool still reads the app.
6. The app is stopped for 14 days before its data is deleted. Starting it again is the way
   back.

## Non-Goals

- New sources, engines, or switches. Spec 0002 has them.
- Copying the look or the names of the older apps.

## Must Not Change

- Existing API routes, error codes, and permission names. New ones can be added.
- `requests.approve` still approves its own requests at once.
- Bloom never stores the password of a guest.
- Watch history and contact data stay visible only to their owner and to people with the
  permission for them.

## Assumptions And Open Questions

| Question | Default that applies without an answer |
|---|---|
| Is the history of IP addresses worth keeping? | No. |
| Do the requests of the older app move to Bloom? | No. Nothing that is in the library depends on them. |
| Who handles problem reports? | People with a new permission. The owner role has it. |
| May everyone see the reports of others, as in the older app? | No. A person who reports a problem that is already open is told so, without the name of the other person. |
| What marks a title as anime? | The anime keyword of TMDB, as in the older app. The person can correct it. |
| Do the slices wait for the module system? | No. They change other parts, so both can go on. The one that merges second adapts. |

## Slices

Each one is a pull request of its own, or a few.

1. G-1, anime. The result is wrong today, and it is the smallest.
2. G-2, messages to the person.
3. G-3, problem reports. They use slice 2 to tell people.
4. G-4, G-5, and G-6.
5. G-7 and G-8.
