# Accounts and sign-in

A **Bloom account** signs in to Bloom. A **media user** is a user on your Jellyfin
server. Bloom can link the two, so that a person sees their own statistics and can sign
in with their Jellyfin password.

```mermaid
flowchart LR
    pw["Bloom password"] --> account
    sso["Single sign-on"] --> account
    jf["Jellyfin password"] --> link["Linked media user"] --> account
    account["<b>Bloom account</b>"] --> roles["Roles"] --> perms["Permissions"]

    classDef way fill:#1e3a5f,stroke:#60a5fa,color:#ffffff
    classDef core fill:#7c3aed,stroke:#c4b5fd,color:#ffffff
    classDef out fill:#14532d,stroke:#4ade80,color:#ffffff
    class pw,sso,jf,link way
    class account core
    class roles,perms out
```

## Roles and permissions

An account can have several roles. It gets the permissions of all of them. A change
applies to the person's next request.

| Permission | Lets a person |
|---|---|
| `users.read` | see who has an account |
| `users.invite` | create and revoke invites |
| `users.manage` | manage accounts, their Discord IDs, and the users of every media server |
| `requests.read.own` | see their own requests |
| `requests.create` | browse titles and request them |
| `requests.approve` | see all requests, and approve or decline them |
| `requests.auto_approve` | get their own requests approved at once, within their quota; needs `requests.create` |
| `reports.manage` | see everyone's problem reports, comment on them, and resolve them |
| `stats.read.own` | see their own statistics |
| `stats.read.all` | see everyone's playback, history, and statistics |
| `admin.settings` | change servers, download managers, notifications, and other settings |
| `admin.roles` | create roles and decide who has them |
| `admin.backup` | download a backup of everything |
| `releases.search` | search the indexers for releases |
| `downloads.manage` | see and give up downloads, block releases, and with `releases.search` send releases to a download client |
| `notifications.manage.own` | choose their notifications and follow titles; comes with `requests.read.own` |
| `account.manage.own` | change their own password, sessions, and linked media users |
| `api_keys.manage.own` | create and revoke [API keys](api.md#sign-in), which act as their own account |

Two roles are built in and cannot change. `owner` has every permission. `member` can
request titles, see its own requests and statistics, and manage its own account and
notifications. Create your own roles under **Users → Roles**.

These rules prevent mistakes:

- Nobody can give, change, or remove a permission that they do not have.
- At least one account that can sign in must always be able to manage roles.
- A role that single sign-on or Jellyfin sign-in uses cannot be deleted.

## Manage accounts

Open **Users → Accounts** to create, disable, or delete accounts. Disabling an account
ends its sessions at once. An account that has requests, invites, or imports cannot be
deleted. Disable it instead.

People manage themselves under **My account** in the avatar menu. They can change their
password, sign out other browsers, link a media user, and make
[API keys](api.md#sign-in) for scripts.

The page of an account lists its API keys, and you can revoke them there. Disabling an
account stops its keys, and enabling it lets them work again. A new password does not end
them.

A session lasts 30 days, or 7 days without use. Sessions survive restarts and upgrades.

## Single sign-on

Bloom supports one OpenID Connect provider. Register Bloom there as a confidential
client with this redirect address:

```text
https://bloom.example.com/api/v1/auth/oidc/callback
```

Then set:

```bash
BLOOM_PUBLIC_URL=https://bloom.example.com
BLOOM_OIDC_ENABLED=true
BLOOM_OIDC_DISPLAY_NAME='My provider'
BLOOM_OIDC_ISSUER_URL=https://id.example.com
BLOOM_OIDC_CLIENT_ID=bloom
BLOOM_OIDC_CLIENT_SECRET=...
BLOOM_OIDC_REDIRECT_URL=https://bloom.example.com/api/v1/auth/oidc/callback
BLOOM_OIDC_DEFAULT_ROLE=member
```

- Without `BLOOM_OIDC_DEFAULT_ROLE`, Bloom creates no accounts for new people.
- To take roles from the provider, set `BLOOM_OIDC_ROLE_CLAIM=groups` and
  `BLOOM_OIDC_ROLE_MAP=bloom-admins=owner,bloom-users=member`.
- Bloom updates these roles at each sign-in. It does not touch roles that you gave by
  hand.
- Bloom does not start when it cannot reach the provider.

See [every OIDC setting](configuration.md#single-sign-on).

## Sign in with Jellyfin

This is off by default. Open **Settings → Media servers**, choose **Sign-in** on the
server, and pick a role for new accounts. Without a role, only people with a linked
account can sign in.

WARNING: Anyone who can reset a media user's password on Jellyfin can then sign in as the
linked Bloom account. Link administrator accounts only to media users that you control.

WARNING: Failed attempts through Bloom count toward Jellyfin's own lockout, when you have
turned that on. Someone who knows a username can then lock that user. Set
`BLOOM_LOGIN_RATE_BURST` below the Jellyfin limit to slow this down.

- When the username belongs to an existing Bloom account, Bloom refuses the sign-in. The
  person can sign in to that account and link the media user under **My account**.
- A Jellyfin administrator gets no extra permissions in Bloom.
- After you disable or delete a user on Jellyfin, their Bloom session ends within about
  5 minutes of use. A Jellyfin outage signs nobody out.
- Bloom does not store the Jellyfin password.

### Link accounts by username

The same page has **Link accounts to users with the same username**. Use it only when
equal names always mean the same person, because the account then sees that media user's
statistics. It never lets anyone sign in. It skips accounts from invites and from
Jellyfin sign-in, because those people chose their own names.

### Protect linked users

A media user that can sign in to Bloom is as sensitive as the linked account. To reset
its password, disable it, delete it, or set an end date, you need every permission of
that account. Bloom also refuses a change that would lock out the last person who can
manage roles.
