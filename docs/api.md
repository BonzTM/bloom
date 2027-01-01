# API

Everything the web page does goes through a JSON API at `/api/v1`. The full contract is
[api/openapi.yaml](../api/openapi.yaml), with every route, field, and permission.

## Sign in

A script uses an API key. A key acts as the account that made it, with every permission of
that account.

1. Give an account only the permissions that the script needs, and `api_keys.manage.own`.
   After an upgrade, only the `owner` role has that permission.
2. Sign in as this account and make a key. The answer shows it once:

```bash
read -rsp 'Password: ' PASSWORD; echo
curl -sS -c bloom.cookies -H 'Content-Type: application/json' --data-binary @- \
  https://bloom.example.com/api/v1/auth/login <<EOF
{"username":"reporter","password":"${PASSWORD}"}
EOF
unset PASSWORD

curl -sS -b bloom.cookies -H 'Content-Type: application/json' \
  -d '{"name":"Nightly report","lifetime":"90d"}' https://bloom.example.com/api/v1/me/api-keys
rm bloom.cookies
```

3. Send the key with each call. Keep it in a file that only the script can read:

```bash
curl -sS -H @bloom.key https://bloom.example.com/api/v1/playback/now   # the file has: X-Api-Key: bloom_...
```

The first command works for passwords without `"` and `\`.

- **Headers.** `X-Api-Key: <key>` or `Authorization: Bearer <key>`. Bloom does not read a key
  from the address. With a key, the session cookie does not count.
- **End.** A `lifetime` is `30d`, `90d`, `1y` (the default), or `never`. Only this date, a
  revocation, or the deletion of the account ends a key for good.
- **Disabled accounts.** While its account is disabled, or cannot sign in for another reason, a key
  gets `401`. It works again when the account does. To keep a script out, revoke its key.
- **Revoke.** `GET /api/v1/me/api-keys` lists the keys, and `DELETE /api/v1/me/api-keys/<id>`
  ends one. A person with `users.manage` does the same under `/api/v1/accounts/<id>/api-keys`,
  but not for somebody with more permissions. To revoke needs a session, not a key.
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

New areas of Bloom start off. `GET /api/v1/modules` lists them, and this turns one on or off for an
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

`indexers` is the first one. It has no function yet, so turning it on changes nothing that you can see.

## Handle errors

Every error has the same shape:

```json
{"code": "forbidden", "message": "...", "request_id": "..."}
```

- Decide by `code`. Codes are never renamed or reused.
- `401` means that there is no session, or that the key does not work. `403` means that the account lacks the permission.
- Search the log for `request_id` to find the details of a `5xx` answer.
- When another service failed, `reason` says how: `unreachable`, `unauthorized`,
  `not_found`, `malformed`, or `unavailable`.

## Compatibility

Bloom adds fields, codes, and permissions over time. Ignore the ones that you do not know.
Permission names never change.
