# API

Everything the web page does goes through a JSON API at `/api/v1`. The full contract is
[api/openapi.yaml](../api/openapi.yaml), with every route, field, and permission.

## Sign in

A script uses an API key. A key acts as the account that made it, with every permission of
that account.

1. Give an account only the permissions that the script needs, and `api_keys.manage.own`.
   After an upgrade, only the `owner` role has that permission.
2. Sign in to Bloom as this account, open **My account** in the avatar menu, and select
   **Create API key**. Copy the key at once: Bloom shows it only this time.
3. Send the key with each call. Keep it in a file that only the script can read:

```bash
curl -sS -H @bloom.key https://bloom.example.com/api/v1/playback/now   # the file has: X-Api-Key: bloom_...
```

- **Headers.** `X-Api-Key: <key>` or `Authorization: Bearer <key>`. Bloom does not read a key
  from the address. With a key, the session cookie does not count.
- **End.** A `lifetime` is `30d`, `90d`, `1y` (the default), or `never`. Only this date, a
  revocation, or the deletion of the account ends a key for good.
- **Disabled accounts.** While its account is disabled, or cannot sign in for another reason, a key
  gets `401`. It works again when the account does. To keep a script out, revoke its key.
- **Revoke.** Select **Revoke** beside the key under **My account**. A person with `users.manage`
  does the same on the page of an account under **Users → Accounts**, but not for somebody with
  more permissions.
- **What a key cannot do.** It cannot end a session, and cannot change how or whether anybody signs
  in. So it cannot make or revoke a key, change a password or a link to a media user, accept an
  invite, or create, disable, enable, or delete an account or a media user. End dates and the sign-in
  of a media server need a person in a browser too. The answer is `403` with `session_required`. A key
  can still create invites, give and take roles, and change the library access of a media user.
- **Limits.** 600 calls in a minute for each key. Then the answer is `429`, and `Retry-After`
  says how long to wait. An address that sends wrong keys is slowed like one with wrong passwords.

**WARNING: a new password does not end the keys of an account.** After a theft, revoke them too.

## Read long lists

Lists come in pages. Send `limit`, then pass the returned `next_cursor` as `cursor` to get
the next page. A cursor works only with the same filters and order.

## Turn a module on or off

New areas of Bloom start off. `GET /api/v1/modules` lists them. An account with `releases.search` or
`downloads.manage` but without `admin.settings` sees only their names and whether they are on. This turns one on or off for an
account with `admin.settings`:

```bash
curl -sS -b bloom.cookies -X PUT -H 'Content-Type: application/json' \
  -d '{"enabled":true}' https://bloom.example.com/api/v1/modules/indexers
```

- The answer takes about 4 seconds. By then every process of Bloom knows the change.
- After an off, no call to an outside service starts. One that was under way ends within 30
  seconds, and until then the `status` can be `stopping`.
- When somebody else switched the module in the meantime, the answer is `409` with
  `module_switched_again`. Read the list again.
- After an on, the `status` is `starting` until the process that answers works for the module.
- While a module is off, its routes answer `404` with `module_disabled`.
- Some modules need another one. `409` with `module_missing` names in `modules` what to turn on
  first. `409` with `module_in_use` names what to turn off first.
- After a step back to an older version, a module can be enabled while one that it needs is off. Then it
  counts as off, and `missing` names what to turn on.

`indexers` and `downloaders` are the first ones. `downloaders` needs `indexers`.

## Add a site to search

Turn the module `indexers` on first. Then an account with `admin.settings` can add a site:

```bash
curl -sS -b bloom.cookies -X POST -H 'Content-Type: application/json' \
  -d '{"protocol":"newznab","name":"My site","address":"https://indexer.example.com/api","api_key":"KEY","searches_per_day":100}' \
  https://bloom.example.com/api/v1/indexers/sites
```

- `protocol` is `newznab` for Usenet and `torznab` for torrents.
- Bloom asks the site what it offers and searches it once, which takes up to 30 seconds. A site
  that does not pass is not saved.
- The `reason` of `indexer_check_failed` says what to change: `unauthorized` is a wrong key,
  `malformed` an address that answers with something else, such as a web page, and
  `wrong_protocol` the other protocol. `use_https_address` asks for the `https` address.
- `host_not_allowed` names another `host` that the site sends Bloom to. Add it to
  `allowed_hosts` when you trust it. It never gets the key.
- The key is never returned. To change a site, send all its settings with the `revision` that you
  read. Without `api_key`, or with an empty one, the stored key stays, and `null` removes it. Another scheme, host, or port needs the key again.
- `POST /api/v1/indexers/sites/{id}/test` checks a saved site again.
- `failure` of a site says why its last calls failed, `since` when, and that Bloom itself makes no
  call before `wait_until`. It is absent when the last call worked. A test ends the wait.
- `PUT /api/v1/indexers/sites/{id}/enabled` with `{"enabled":false}` turns a site off. A test, or
  another address or key, is then `409` with `indexer_site_off`.
- `409` with `indexer_site_busy` means that other calls to the site took the whole time. The site was
  not asked. Try again.
- `409` with `indexer_picture_needed` means that the site shows a picture at its login, and nothing was sent. The
  answer has the `picture` and its `ticket`. Show it to a person, and send the same request again within ten
  minutes with `"picture": {"ticket": "…", "answer": "…"}`. **Test** takes that as its body.
- `409` with `login_was_refused` means that the site has refused this name and password before, so Bloom
  sends nothing. With `?confirm_login=true` for a test, or `"confirm_login":true` for a change, they go out once
  more, at most three times in 24 hours without a success. After that, the reason is `login_paused`, and `until` says
  when they can again. Another name or password goes out at once.
- `409` with `indexer_signed_in_again` means that signing in took the whole time. Try again in a minute.
- `PUT /api/v1/indexers/helper` with `{"address":"http://192.168.1.20:8191"}` names the [helper for bot
  checks](indexers.md#sites-with-a-bot-check). Bloom asks it first: `422` with `indexer_helper_check_failed` has a
  `reason`. `DELETE` turns it off. A site of the list uses it only with `"use_helper":true`. `409` with
  `indexer_bot_check_running` means that the helper is still at the site. Try again in a minute.

Bloom keeps to the daily limits, and calls each site once after 15 minutes without another call.

## Search for releases

This needs the permission `releases.search`. Start a search at every site that is on:

```bash
curl -sS -b bloom.cookies -X POST -H 'Content-Type: application/json' \
  -d '{"kind":"movie","text":"Example Movie","year":2001,"imdb_id":"tt0000001"}' \
  https://bloom.example.com/api/v1/indexers/searches
```

- The answer repeats what you looked for in `query`.
- `kind` is `text`, `movie`, or `series`. Send the title in `text` together with the IDs that you
  have. Bloom asks each site by an ID when it can, and by name otherwise.
- The answer is `202` at once. Read `GET /api/v1/indexers/searches/{id}` until `finished` is `true`.
  That takes at most 40 seconds. Each site has its own line, and one that fails does not hold back
  the others.
- `from` says who the `state` of a site comes from. `done` and `failed` are from the `site`. All others are from
  `bloom`: it still waits for the answer, made no call, or stopped, such as when the module went off.
- `GET /api/v1/indexers/searches/{id}/results` lists what was found, the newest first. A result has
  no link, because links of sites often hold a key.
- `POST /api/v1/indexers/releases/{id}/file` gets the file of a result, with the `id` from the results. The
  answer is the file, or `{"magnet": "..."}`. It is not a GET, because it counts for the daily limit
  of files. `429` with `indexer_site_waits` says in `until` when the next one can start. `409` with
  `release_moved` means that the address of the site has changed: search again.
- You see only your own searches. The one of somebody else is `404`.
- Three searches of one account can run at once. One more is `429` with `too_many_searches`.
- After 24 hours the results are deleted, and the answer is `410` with `search_expired`. After 7 days it is `404`.

## Keep the definitions of sites without an API

Many sites have no API. A definition says how Bloom reads the answers of one of them.

- While the module `indexers` is on, Bloom downloads the public set from GitHub, about 1 MB, once. It
  calls `github.com` and `codeload.github.com` over HTTPS and says only that it is Bloom.
- `GET /api/v1/indexers/definitions` shows the set in use with its version, date, license, and
  count, and which definitions Bloom cannot read. After a failure it says why, and when Bloom tries
  again: after 1, 5, 10, 20, and 40 minutes, and then each hour.
- `GET /api/v1/indexers/definitions/sites` lists the sites that Bloom knows, each with its kinds of
  media. One with a `problem` cannot be added yet, and the text says why.
- `GET /api/v1/indexers/definitions/sites/{id}` shows the addresses of one site and what you enter for
  it. `secret` marks a key or a password.
- `GET /api/v1/indexers/sites/{id}/form` shows the same for a site that you added, from its own
  copy. A change of its `settings` needs the `definition_checksum` of this form.
- `POST /api/v1/indexers/sites` adds such a site with its `definition_id` and its `settings` in place of
  `protocol` and `api_key`. Bloom checks it first, and keeps its own copy of the definition. Send the
  `definition_checksum` of the form too. `409` with `indexer_definition_changed` means that the
  definition is another one since then: read the form again, because other settings can be secret.
- A site takes a newer definition by itself after that one has worked for it. Otherwise `update` in its
  `definition` says why not, and the site goes on with its copy.
- `GET /api/v1/indexers/sites/{id}/form?version=newer` shows the form of the newer definition. Save the site
  with its `definition_checksum` to take it. At a new address, enter every secret again.
- `POST /api/v1/indexers/sites/{id}/definition/retry` tries the newer definition again.
- `PUT /api/v1/indexers/definitions/source` names another `.zip` archive, and the hosts that it may
  redirect to. `null` is the public one. The set in use stays until the new one is there.
- `POST /api/v1/indexers/definitions/retry` ends the wait after a failure. It takes no body and changes
  nothing in the source.
- `POST /api/v1/indexers/definitions/before` goes back to the set before, with its `id` from `before`. Bloom
  skips the version that you left, and takes the next one.
- `PUT /api/v1/indexers/definitions/set` uploads a `.zip` archive of at most 16 MB with `.yml` files.
  Bloom never replaces an uploaded set by itself.

```bash
curl -sS -b bloom.cookies -X PUT -H 'Content-Type: application/zip' \
  --data-binary @definitions.zip https://bloom.example.com/api/v1/indexers/definitions/set
```

Bloom does not use a proxy for these calls. An installation without direct access to the internet
uploads a set.

## Add a download client

Turn on `indexers`, and then `downloaders`. Then an account with `admin.settings` can add a client:

```bash
curl -sS -b bloom.cookies -X POST -H 'Content-Type: application/json' \
  -d '{"kind":"nzbget","name":"My client","address":"http://192.168.1.10:6789","username":"bloom","credential":"PASSWORD","category":"bloom"}' \
  https://bloom.example.com/api/v1/downloaders/clients
```

- `kind` is `sabnzbd`, `nzbget`, or `qbittorrent`. The oldest versions are 4.2.0, 16, and 5.0.0.
- `credential` is the API key of SABnzbd, not its NZB key, and the password of `username` at NZBGet. The
  restricted user of NZBGet is enough. At qBittorrent, it is the password of `username`, or an API key
  without a `username`, from 5.2.0 on.
- `category` must be one that the client has. `POST /api/v1/downloaders/clients/check` takes the same
  settings and returns the categories. It saves no settings. With the `id` of a saved client, an empty `credential`
  means the saved one, as in a change. Only `login_refused` of that client can change then, in both directions.
- The address can be private. Bloom follows no redirect there.
- The `reason` of `download_client_check_failed` says what to change. `host_refused` means that the client does
  not accept the host name or the port of the address: allow it in the settings of the client.
- The credential is never returned. To change a client, send all its settings with the `revision` that you read.
  Without `credential`, or with an empty one, the stored one stays, and `null` removes it. Another kind, user,
  scheme, host, or port needs it again.
- `login_refused` means that qBittorrent refused the password. Bloom does not try it again, because
  qBittorrent bans an address after a few wrong ones. Repair it, and then change the client, or call
  `POST /api/v1/downloaders/clients/{id}/test`.
- `409` with `download_client_in_use` means that downloads still need the client: for a deletion, those that wait,
  are being sent, or are uncertain, and for another `kind` also those that it has not finished.

## Send a release to a download client

This needs `downloads.manage`, and for sending also `releases.search`. Both are new, and only the `owner` role has
them. Take the `id` of a result of your own search, and the `id` of a client:

```bash
curl -sS -b bloom.cookies https://bloom.example.com/api/v1/downloaders/targets
curl -sS -b bloom.cookies -X POST -H 'Content-Type: application/json' \
  -d '{"release_id":"RESULT","client_id":"CLIENT"}' https://bloom.example.com/api/v1/downloaders/downloads
```

- The answer is `201` at once, and Bloom sends the release then. While the same release is open at this client, the
  answer is `200` with that download, so a second click makes no second job.
- `phase` of `GET /api/v1/downloaders/downloads/{id}` says what Bloom knows:

  | `phase` | Meaning |
  |---|---|
  | `waiting` | there is no job yet. `reason` and `next_try_at` say why, and when Bloom tries again |
  | `sending` | the call to the client runs |
  | `uncertain` | the client can have the job, because its answer was lost. Bloom looks for it and never sends it again |
  | `following` | the client has the job. `job` has its state, also while the client is away |
  | `failed` | the client or the site refused for good |
  | `given_up` | a person ended it |

- `GET /api/v1/downloaders/downloads?view=attention` lists the ones that need a person. The other views are
  `running` and `ended`, and each download is in one of the three.
- `POST …/{id}/send-again` is for an `uncertain` one. WARNING: when the client has the first job all the same, this
  makes a second one.
- `POST …/{id}/give-up` ends one that waits, is uncertain, or failed. It changes nothing at the client.
- `POST …/{id}/retry` sends the release of a failed or missing one once more, for the same title, and ends the old one.
  `retry` of a download says before that whether it can work: `possible`, or `client_removed`, `release_gone`, or
  `still_at_client` for a failed torrent that qBittorrent still has. In these cases the answer is `409` with
  `download_cannot_be_retried`. It is `blocked` when somebody blocked the release, and the answer is `409` with
  `release_blocked`. It needs `releases.search` too.
- `POST …/{id}/block` blocks the release of a download, and `POST /api/v1/downloaders/blocked` with a `release_id` blocks
  a result of your own search. The first one also handles a download that waits, failed, is missing or was removed. The
  second one also needs `releases.search`. From then on, sending this release gets `409` with `release_blocked`, until somebody removes it
  with `DELETE /api/v1/downloaders/blocked/{id}`. `GET /api/v1/downloaders/blocked` lists the blocked ones, and a result
  of a search has `blocked`.
- Bloom knows a blocked release by its name at its site, and a torrent also by its hash. So the same torrent from another
  site is accepted first, and fails with the reason `release_blocked` before the client gets it, when Bloom had its file
  before. Bloom does not recognize the same Usenet release at another site, a release that somebody uploaded again, or the
  same content in another torrent. It compares titles only at a site that gives its releases no ID, because the title is
  the name there. A site that you remove and add again is a new one.
- `409` with `download_in_other_phase` means that the phase does not allow the action now. `409` with
  `download_open` means that another download of the release runs at this client.
- `POST …/{id}/handled` says that somebody dealt with what a job left. It is for a job that ended, for a missing one, and
  for one whose client was removed. It changes nothing at the client.
- `GET …/{id}/removal` asks the client what a removal would mean, and changes nothing. The answer has `way`, which is
  `keep_files` or `pause`, or a `refusal`: `deletes_folder` or `busy`. For
  a torrent, `seeding` says what the site asked for and what the torrent has.
- `deletion` in this answer has the files of a torrent, and a `fingerprint`, or a `refusal`. WARNING: `POST …/{id}/removal`
  with the `way` `delete_files` and this `fingerprint` deletes them. `409` with `download_files_changed` means that
  something is not as in the question, or that it is older than 10 minutes. Then nothing was deleted.
- `POST …/{id}/removal` with this `way` does it. Bloom deletes no file without `delete_files`. `409` with `download_removal_changed` means that
  another way is right now: ask again. When the answer of the client is lost, the download has a `removal` with the
  `state`, and later `removed_at` or the state `failed`.
- After the restore of a backup, each download that waited there is `uncertain`, because it can have been sent
  after the backup.

## Handle errors

Every error has the same shape:

```json
{"code": "forbidden", "message": "...", "request_id": "..."}
```

- Decide by `code`. Codes are never renamed or reused.
- `401` means that there is no session, or that the key does not work. `403` means that the account lacks the permission.
- `503` with `unavailable` means that Bloom was busy or ran out of time. Try again later.
- Search the log for `request_id` to find the details of a `5xx` answer.
- When another service failed, `reason` says how: `unreachable`, `unauthorized`,
  `not_found`, `malformed`, or `unavailable`.

## Compatibility

Bloom adds fields, codes, and permissions over time. Ignore the ones that you do not know.
Permission names never change.
