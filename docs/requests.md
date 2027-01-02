# Requests

## Set up

1. Under **Settings → Request settings**, store the TMDB *API Read Access Token*. The
   shorter v3 API key does not work.
2. Under **Settings → Download managers**, add Radarr for movies and Sonarr for series.
3. Under **Settings → Request settings**, create a request profile for each.

An OMDb key is optional. It adds IMDb, Rotten Tomatoes, and Metacritic scores when Radarr
and Jellyfin do not have them.

`BLOOM_METADATA_REGION` sets the country for streaming services, age ratings, and release
dates. The default is `US`.

## Request profiles

A profile connects a request to one download manager, with its quality profile, root
folder, and tags. A person chooses a profile when they request a title.

Turn on **Keep a separate copy** for a profile that collects a second version, such as 4K:

| Profile | A title in the library | A second request |
|---|---|---|
| Ordinary | needs no request, in any quality | is refused |
| Separate copy | can still be requested | is refused only for the same profile |

### A profile for anime

Sonarr numbers anime in its own way. Bloom tells it so when a series comes from a profile with
**For anime**:

1. Create a second Sonarr profile with the quality, folder, and tags for anime.
2. Turn on **For anime**. The setting appears for Sonarr only.

A request for a series that TMDB marks as anime then starts with this profile. Any other series
starts with your ordinary profile. With several ordinary profiles, the person chooses one.
People can always change the profile before they send the request.

- The setting applies when Bloom adds the series. A series that Sonarr already has keeps its
  type, quality, and folder.
- Sonarr recognizes daily shows itself. An ordinary profile does not change that.

## Partial availability

A **Partial** poster means the library has some of the series but cannot confirm
that it has every aired episode. Open the series to see which seasons have gaps.
The poster names a single incomplete season or counts them if several are partial.
The season list shows episode counts even while a request is pending or processing.

## Life of a request

```mermaid
stateDiagram-v2
    direction LR
    [*] --> pending
    pending --> approved: approve
    pending --> declined: decline
    pending --> cancelled: cancel
    approved --> processing: sent
    approved --> declined: close
    processing --> available: in the library
    processing --> declined: close
    approved --> failed: refused
    processing --> failed: error
    failed --> approved: retry
    available --> [*]
    declined --> [*]
    cancelled --> [*]
```

- Requests from people with `requests.approve` are approved at once.
- So are requests from people with `requests.auto_approve`. They see and decide only their
  own requests. To trust a person this way, give them a role with this permission under
  **Users → Roles**.
- People can cancel their own request while it is pending.
- **Close** ends a request that will not arrive. The person is told and can ask again.
- Closing or deleting a request removes nothing from Radarr, Sonarr, or the library.

### The steps of a request

Choose **Steps** beside a request to see where it is, or where it stopped. Each step has its time.
The page is the same for all requests for one title.

| Step | What to do |
|---|---|
| **Could not be sent to …** | The line below says why. Correct that, and approve the request again. |
| **No download at …** | The download manager has the title, but nothing is downloading and there is no file. Search for it there. |
| **… could not say whether it is there** | The service did not answer as expected. Bloom asks again at each check. |
| **Failed at …** | Bloom gave up. Correct the cause, and approve the request again. |

- While a title waits, Bloom reads the queue of each download manager once for each check. A step
  that goes on has the time when Bloom last saw it. For a title without a download, that is
  about an hour ago, longer with many waiting titles.
- People see the steps of their own requests, without names. With `requests.approve`, they see
  those of everybody, with the connection and the person who asked.
- The steps stay as long as the request. A deleted request takes them along.
- A request from before this record has the times that Bloom still knows. "Time not recorded" stands
  for the others.

**Download** on the same page is what Bloom itself [sent for this title](download-clients.md#send-a-release).
It says when somebody chose the release, when the client got it, and what became of it: finished, failed,
missing, removed, paused, handled, sent once more, or blocked. A failed step names the client or the site that
failed. When somebody sends a release once more, both attempts are one download, in the order of time.

| Who | What they see |
|---|---|
| a person with an own request | steps and times, without any name. For a series, only the seasons of their requests and downloads for the whole series |
| `requests.approve` | every download for the title, with the client or the site |
| `requests.approve` and `downloads.manage` | also the release and its folder, as long as its files can be there |

- Bloom knows the title when somebody searched from the page of a movie or a series. A download from a
  [free search](indexers.md#find-releases) has no title, so it is only under **Downloads**.
- While Bloom loads a title itself, the steps do not say that the download manager has no download. A job
  whose client you removed does not count for that, because Bloom learns nothing about it any more. When
  Bloom no longer loads the title, it can take an hour until the steps say so again.
- The steps stay when you remove the client, and while the download module is off.
- A page has the newest 50 downloads, and says when there are older ones.

The same steps are in the API: `GET /api/v1/titles/{kind}/tmdb/{number}/trail`.

## When a title is available

By default, a title is available when the media server has it. A season is available when
every episode that has aired is there. To trust Radarr and Sonarr instead, set
`BLOOM_REQUEST_AVAILABILITY_SOURCE=download_manager`.

Bloom checks every 5 minutes while requests are open. A title that leaves the library can
be requested again.

## Release calendar

**Calendar** in the menu shows when titles come out, a month at a time. On a phone it is a list
of the days with a release. It needs `requests.create` or `requests.read.own`. The same dates
are in the API: `GET /api/v1/calendar` with the days `from` and `to`, at most 62 days apart.

Once a day, Bloom reads the release dates from TMDB, for the country of
`BLOOM_METADATA_REGION`. A new request or followed title has its dates within minutes.

| Title | Who sees it |
|---|---|
| a series in the library that has not ended | everyone who can browse titles |
| a followed title | the people who follow it |
| a requested title, until it is declined, cancelled, closed, or deleted | the people who requested it, and people with `requests.approve` |

- A movie has the first date of each kind: premiere, cinema, digital, disc, and TV. A series
  has each episode with a known date, from the season on air on, and its specials.
- A date is a day without a time, so it is the same in every time zone.
- Bloom reads at most 1,000 titles: requested ones first, then followed ones, then series in the
  library, and the newest first in each. The page says how many are left out.
- When TMDB cannot answer for a title, Bloom skips it until the next day, counts it, and keeps
  its last dates. While TMDB is away, all last dates stay. The page says so, and shows their age.
- A series in the library needs a TMDB number from the media server. An excluded library is not
  in the calendar.
- A followed title whose kind is not known counts for the movie and for the series with its
  number, until the person chooses the kind under **Followed titles**.

## Quotas

Set limits for movies and seasons for each role under **Users → Roles**, or for one
person on their account page. Each limit covers a number of days that moves with the
calendar.

- With several roles, a request passes when one role allows it.
- A limit on the account replaces the limits of its roles.
- Declined, cancelled, and deleted requests do not count.
- People with `requests.approve` have no limit. People with only `requests.auto_approve`
  keep theirs.

## When it does not work

| You see | Do this |
|---|---|
| TMDB is unreachable | Allow the Bloom server to reach `api.themoviedb.org`. |
| "Requests do not work yet" | Add the TMDB token. |
| "No request profile exists yet." | Create a request profile. |
| The calendar says that there is no TMDB token, or that TMDB refuses it | Store a token under **Settings → Request settings**. |
| A request failed, or does not arrive | Choose **Steps** beside it. Correct the cause in Radarr, Sonarr, or the profile. Then approve it again. |
| A request failed after you renamed a quality profile or a tag in Radarr or Sonarr | Edit the request profile and choose it again. Then approve the request again. |
| A download manager cannot be deleted | Delete the request profiles that use it first. A profile that a request used stays until those requests are deleted. |

## Problem reports

A person who can request titles (`requests.create`) can also report a problem with a title
that the library has: video, audio, subtitles, or something else. For a series, they can name
a season or an episode.
The form is on the page of the title. It offers the seasons that the library has, with the
specials. **Requests → Problem reports** has the list.

- Only the reporter and people with `reports.manage` can read a report. They can also
  comment. The `owner` role has this permission.
- A person with `reports.manage` resolves a report, and can open it again.
- When the same problem is already open for the same title, season and episode, the person
  is told so. They do not see who reported it, or the text. This does not apply to
  "something else", because two such reports can be about different problems.
- An account can send 20 reports and 100 comments in 24 hours. A text can have 2000
  characters.
- When a report has 200 comments, only people with `reports.manage` can still comment. The
  page shows the newest 200.
- A deleted account takes its reports along. Its comments on other reports stay, without a
  name.
