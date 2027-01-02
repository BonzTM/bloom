# Notifications

An administrator adds channels. Each person then chooses which events they want.

```mermaid
flowchart LR
    request["Request event"] --> shared["Each channel:<br/>one message"]
    request --> wants{"Person<br/>wants it?"}
    wants -- "yes" --> own["Mention on Discord,<br/>own email"]
    wants -- "no" --> skip["Not mentioned,<br/>no email"]
    playback["Playback started"] --> allows{"The person who<br/>plays allows it?"}
    allows -- "yes" --> channel["Each channel:<br/>one message"]
    allows -- "no" --> nothing["No message<br/>to any channel"]

    classDef step fill:#1e3a5f,stroke:#60a5fa,color:#ffffff
    classDef pick fill:#7c3aed,stroke:#c4b5fd,color:#ffffff
    class request,playback,shared,own,skip,channel,nothing step
    class wants,allows pick
```

## Add a channel

Open **Settings → Notifications**. Bloom sends a test before it saves the channel.

| Channel | You need |
|---|---|
| Discord | a webhook address |
| Email | an SMTP server with TLS, a login, and recipients |
| Webhook | an address and a shared secret |

Choose the events for the channel: request created, approved, declined, sent, available,
or failed, and playback started. Playback events say who watches what, so they also need
`stats.read.all`.

A channel must opt in to reach a private network address. Bloom refuses loopback and
link-local addresses, and does not follow redirects.

### Problem reports

Turn on **Problem reports** for a channel to get one message for each new report. It has the
title and a link, and never the text or the name of the person. Only people with
`reports.manage`, and the reporter, can open the link.

Each time a report is resolved, the reporter gets one message at each contact that they
allow. A report that was opened again and resolved once more sends a new one.

- **Email** is on at first for everyone with a confirmed address. It goes through the first
  email channel. A person can turn it off and keep the emails about requests.
- **A mention on Discord** is off at first, because everybody in the channel then sees who
  reported the problem. It also needs their Discord ID, and a Discord channel with **Problem reports** turned on. The message has the
  title, and never the text of the report.

People choose both under **My notifications**. Without such a contact, the reporter sees the state on the page. Bloom checks all of this
when it sends the message, and sends nothing about a report that is open again, or to a
channel where **Problem reports** was turned off meanwhile.

A channel for problem reports also needs at least one event from the list.

### Alerts

An alert says that something stays broken:

| Alert | Opens when |
|---|---|
| a service fails | a media server, a download manager, a download client, or the [helper for bot checks](indexers.md#sites-with-a-bot-check) has failed for 10 minutes |
| no indexer answers | no [indexer](indexers.md) that is on has given a good answer for 30 minutes |
| one indexer fails | that lasts 24 hours for one of them, while another one works |
| downloads are stuck | a download client works, but it refused the last 3 releases, or for 10 minutes Bloom has not known whether it took one, or it has taken nothing because of a setting there |
| the backup fails | the [daily backup](install.md#back-up-every-day) fails, or the last good one is too old |

Turn on **Alerts** for a channel to get two messages for each alert:

- one when it opens, with the name, the time, and the reason
- one when it ends, after 15 minutes without the failure

A service that fails and works in turns makes one alert, and not one for each failure. No
message goes to a person's own contact. A message never has the address or the key of a
service. When the name of a service looks like an address, the message leaves the name out.

- Alerts are off for every channel at first.
- A channel that is added or turned on while an alert is open gets no message about that alert.
- A service or an indexer that is deleted, and an indexer that is turned off, end their alerts
  without a message. Turning the module **Indexers** off does the same.
- Each download client has one alert for its stuck downloads, and not one for each download. It ends
  15 minutes after the client took a release, or after you sent the uncertain one again or gave it up.
  When it takes nothing because of a setting, such as the merging of trackers in qBittorrent, change the setting
  that the download names. A queue that you paused in the client is no alert, because the client takes releases all the same.
  While the client itself fails, only the alert about the service opens. A download that waits for a
  site opens none. Deleting the client ends the alert without a message, and so does turning
  **Downloaders** off.
- The daily backup has one alert. It opens when a backup fails, and when the last good one has been
  older than two days for an hour. When Bloom was ended during a backup, it opens only if the next one
  does not work either. It ends 15 minutes after a good backup. Without `BLOOM_BACKUP_DIR` there is none.
- The time in which Bloom was stopped, or could not check the service, does not count.
- The message about the end waits until the first one has arrived. When Bloom gives up the first
  one, it sends no second one.
- A message [can arrive twice](#delivery), mostly when the channel gave no clear answer. Both have
  the same delivery ID.

**Settings → Alerts** lists what is open, for accounts with `admin.settings`. Scripts can read
`GET /api/v1/alerts`. A channel for alerts also needs at least one event from the list.

## Change the text

Subject and body templates can use `Title`, `Kind`, `Status`, `Requester`, `Actor`,
`Reason`, `RequestID`, `OccurredAt`, `MediaUser`, `Item`, `Client`, and `Device`. Write a
field as `{{.Title}}`. Messages about problem reports and alerts have a fixed text.

## Personal choices

People open **My notifications** to turn events on or off. Everything is on at first. On a
title page, they can follow a title to hear when it becomes available, also without a
request. A person can follow 500 titles.

**Requests > Followed titles** lists them, with the state of each one. People can stop
following there. People with `requests.create` can also open the title to ask for it.
Following gives no right to request.

A movie and a series can have the same TMDB number. Bloom follows them separately. An entry
from before migration 00043 does not say which one it means. It counts for both, and the list
asks. Stopping one of them on its title page keeps the other.

| Event | The channel | A person who wants it | A person who turned it off |
|---|---|---|---|
| about a request | gets one message in any case | is mentioned on Discord, and gets their own email | is not mentioned, gets no email, and the message does not say who asked |
| playback started | gets a message only for people who want it | is in that message | is in no message to any channel |

- A mention notifies only the people that it names. One Discord message names 80 people at
  most, the requester first.
- Own emails go through the first email channel that has the event. Each person gets one,
  also when several email channels have the event. The fixed recipients get theirs as before.
  A person whose address is a fixed recipient gets only that message. Bloom decides this
  when it creates the messages. When the fixed recipients change while a message waits, a
  person can get one email too many or none.
- A Discord ID works without a confirmed email address, and the reverse. A person with
  `users.manage` set the ID, so it needs no confirmation.
- Bloom decides who wants a message when it sends it. A contact that someone removes while
  a message waits is not used.
- A disabled account gets nothing.

### Your address

On the same page, a person can enter an email address. Bloom sends a link to it. The
address counts after the person opens the link and confirms, while they are signed in to
the same account. A link works once, for 24 hours. This needs an enabled email channel.
After a single sign-on, open the link again: Bloom does not keep its code.

A Discord ID can only be set by a person with `users.manage`, under **Users → Accounts**,
because Bloom cannot check who owns an ID. Use the number that **Copy User ID** in Discord
gives, not the name.

People see both under **My notifications** and can remove both. Nobody else can read an
address. A person with `users.manage` can read the Discord ID.

## Delivery

Bloom stores each message before it sends it, so a restart loses nothing. It tries up to
8 times with growing delays. After 3 messages in a row fail, the channel shows
**Degraded** until one succeeds. The channel's delivery log shows attempts and errors, and
keeps them for 30 days. An own email that fails does not count for **Degraded**, because the
fault can be one person's mailbox.

A message can arrive twice when Bloom cannot note that the channel took it:

- The channel gave no clear answer.
- The database took no writes for 20 seconds after the answer.
- Bloom crashed or was killed.

When you stop or restart Bloom, a message that is under way has 5 more seconds for the answer of the
channel, and 3 seconds to note it. A channel that needs longer can get the message again. Both copies
have the same delivery ID.

### Receive webhooks

- Check `X-Bloom-Signature`. It is `sha256=` and the HMAC-SHA256 of the body in
  hexadecimal, made with the shared secret.
- Use `X-Bloom-Delivery-ID` to ignore duplicates. `Idempotency-Key` and the signed
  `delivery_id` field have the same value.
