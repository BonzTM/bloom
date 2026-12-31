# API

Everything the web page does goes through a JSON API at `/api/v1`. The full contract is
[api/openapi.yaml](../api/openapi.yaml), with every route, field, and permission.

## Sign in

Bloom uses a session cookie. It has no API keys yet, so a script signs in as an account.
Give that account only the permissions that it needs.

```bash
read -rsp 'Password: ' PASSWORD; echo
curl -sS -c bloom.cookies -H 'Content-Type: application/json' --data-binary @- \
  https://bloom.example.com/api/v1/auth/login <<EOF
{"username":"reporter","password":"${PASSWORD}"}
EOF
unset PASSWORD

curl -sS -b bloom.cookies https://bloom.example.com/api/v1/playback/now
```

This example works for passwords without `"` and `\`. The cookie file gives access to the
account. Delete it when you are done.

## Read long lists

Lists come in pages. Send `limit`, then pass the returned `next_cursor` as `cursor` to get
the next page. A cursor works only with the same filters and order.

## Handle errors

Every error has the same shape:

```json
{"code": "forbidden", "message": "...", "request_id": "..."}
```

- Decide by `code`. Codes are never renamed or reused.
- `401` means that there is no session. `403` means that the account lacks the permission.
- Search the log for `request_id` to find the details of a `5xx` answer.
- When another service failed, `reason` says how: `unreachable`, `unauthorized`,
  `not_found`, `malformed`, or `unavailable`.

## Compatibility

Bloom adds fields, codes, and permissions over time. Ignore the ones that you do not know.
Permission names never change.
