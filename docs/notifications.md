# Notifications

An administrator adds channels. Each person then chooses which events they want.

```mermaid
flowchart LR
    event["Request or<br/>playback event"] --> choice{"Channel and<br/>person want it?"}
    choice -- "yes" --> queue[("Stored<br/>queue")]
    choice -- "no" --> skip["Not sent"]
    queue --> discord["Discord"]
    queue --> email["Email"]
    queue --> hook["Webhook"]

    classDef step fill:#1e3a5f,stroke:#60a5fa,color:#ffffff
    classDef pick fill:#7c3aed,stroke:#c4b5fd,color:#ffffff
    classDef store fill:#14532d,stroke:#4ade80,color:#ffffff
    class event,discord,email,hook,skip step
    class choice pick
    class queue store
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

## Change the text

Subject and body templates can use `Title`, `Kind`, `Status`, `Requester`, `Actor`,
`Reason`, `RequestID`, `OccurredAt`, `MediaUser`, `Item`, `Client`, and `Device`. Write a
field as `{{.Title}}`.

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
keeps them for 30 days.

A message can arrive twice when Bloom stops at the wrong moment.

### Receive webhooks

- Check `X-Bloom-Signature`. It is `sha256=` and the HMAC-SHA256 of the body in
  hexadecimal, made with the shared secret.
- Use `X-Bloom-Delivery-ID` to ignore duplicates. `Idempotency-Key` and the signed
  `delivery_id` field have the same value.
