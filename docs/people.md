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

Bloom reserves one use of the invite before it calls Jellyfin. People who use the same
invite wait for each other.

| What happens during a signup | Result |
|---|---|
| Jellyfin refuses it, for example because the name is taken | The use is free again at once. |
| You revoke the invite, or it expires | This signup still finishes and counts. The next one is refused. |
| The person closes the browser | The signup still finishes and counts. |
| Jellyfin does not answer in time, or Bloom stops | The use stays reserved for two minutes. The next retry then settles it. |
| Jellyfin fails after it created the user | Bloom retries the cleanup. |

To settle a signup, Bloom removes the user that it created, and the use is free again. When
Bloom does not know whether it created a user, it looks for the name in Jellyfin. If nobody
has that name, the use is free again. If somebody has it, you decide.

Signups that need your attention are listed under **Unfinished signups** for people with
`admin.settings`. Their invites accept no one until then. `BLOOM_INVITE_RECONCILE_INTERVAL`
sets the time between retries.

### Help after signup

Write what a new user needs to know, such as which app to install.

1. Open **Settings → Media servers**. This needs `admin.settings`.
2. Choose **Sign-in** in the row of the server. **Signup help** is the second part.
3. Write the text, and choose **Save help**. An empty text removes it.

| To get | Write |
|---|---|
| a new paragraph | an empty line |
| a list | lines that start with `- ` or `1. ` |
| *emphasis* or **strong** text | `*emphasis*` or `**strong**` |
| a link | `[label](https://example.com)` |

- A text holds up to 10,000 characters. Empty lines at its start and end do not count.
  Everything else, such as HTML, shows as you
  typed it.
- A link needs a full `http://` or `https://` address. Write `%28` and `%29` for
  parentheses in an address.
- Guests see the text when their signup succeeds, below the sign-in details.
- Later, they find it under **Sign-in help** in the account menu. Their Bloom account
  needs a link to that server and at least one permission.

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
