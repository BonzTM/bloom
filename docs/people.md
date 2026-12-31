# People and invites

## Invite someone

Open **Users → Invites** and choose **New invite**.

```mermaid
sequenceDiagram
    autonumber
    actor You
    participant Bloom
    actor Guest
    participant Jellyfin
    You->>Bloom: Create an invite
    Bloom-->>You: Link, shown once
    You->>Guest: Send the link
    Guest->>Bloom: Choose a username and password
    Bloom->>Jellyfin: Create the user
    Bloom->>Jellyfin: Set libraries and limits
    Bloom-->>Guest: Ready to watch
```

| Setting | Choices |
|---|---|
| Server | one media server |
| Libraries | all, or the ones you select |
| Expiry | a date, or never |
| Uses | 1 to 1000 |
| Limits | downloads, live TV, streams at the same time, and remote bitrate |
| Length of access | 1 to 3650 days; the user is then disabled |

- Copy the link when you create it. Bloom stores only a fingerprint of the code and
  cannot show it again.
- Use **Duplicate** to start a new invite from an old one.
- Revoke an invite to stop it. Its history stays.
- The guest's password needs at least 15 characters. Bloom passes it to Jellyfin and
  does not store it.

When Jellyfin fails in the middle of a signup, Bloom retries the cleanup. Signups that
need your attention are listed under **Unfinished signups** for people with
`admin.settings`.

## Manage people

**Users → People** lists every user of every media server. Open a person to:

- enable or disable them;
- choose their libraries and limits;
- set the last day of access, and what happens then: disable or delete;
- create a password reset link;
- delete them from the server. Their statistics stay.

Bloom never changes a Jellyfin administrator.

### Password reset links

A link works once, within 24 hours. A new link cancels the earlier one. Jellyfin then
signs the person's devices out.

WARNING: Whoever opens the link can set the password. Send it only to that person.

### End of access

Bloom checks the dates every minute. When Jellyfin is down, Bloom keeps trying. A new
date does not enable a user whose access has ended. Enable them first.

## When something is refused

| You see | Reason |
|---|---|
| The user is an administrator | Change administrators in Jellyfin. |
| The libraries cannot change | An old Jellyfin version stored a list of blocked libraries, and no Jellyfin API call can clear it. Other settings still work. |
| Try again | Another change to the same person is running. |
