# 0017. API keys act as their account

- **Status:** Accepted
- **Date:** 2027-01-01
- **Owner:** BonzTM

## Context

Scripts sign in with a password today. [ADR 0006](0006-auth-and-authorization-model.md) decides that
a key belongs to one account, has its authority and no more, and is stored as a hash.
[Spec 0006](../specs/0006-trail-alerts-keys-and-backup.md), OP-7 to OP-10, says what people observe.
This decision says how Bloom recognizes a key, and which attacks it does and does not stop.

## Decision

1. **Form.** `bloom_` and 256 random bits. Bloom stores only the SHA-256 of the whole key. A slow
   password hash adds nothing to a value that nobody can guess, and it would cost each call.
2. **One place decides who calls.** It looks at the headers first. With a key, it reads no session,
   and the cookie does not count. It gives the handlers an account, and they cannot ask how that
   account signed in. Permissions come from the database for each call, as for a session.
3. **Some changes need a person in a browser.** There is one rule, for anyone's account. A key gets
   `403` with `session_required` for each call that ends a session, creates or removes a link to a
   media user, creates a way to sign in or a password, or changes whether or how somebody can sign
   in. So it cannot disable, enable, or delete an account or a media user, set an end date, accept an
   invite, revoke a key, or use the public routes that sign somebody in. Where the same route also
   changes other settings of a media user, the content of the call decides. To allow more later
   breaks nobody, and to allow less does.

   Two checks hold the rule. A route that changes something carries a mark or is in a list of what a
   key may use, and a new one fails until somebody decides. And the access matrix looks at what each
   call with a key really changed. A change to a session, a link, an account, a person at the media
   server, or a table that nobody has decided about fails, whatever the route says.
4. **A key follows its account at each call.** It gets `401` while the account is disabled. Without a
   password and without single sign-on, one of its media users must be allowed to sign in, with the
   same check and the same five minutes as for a session. When the account, the media user, or a role
   comes back, the key works as before, like a password. Disabling is easy to undo, and a deleted key
   is not. Only a revocation, its end date, or the deletion of the account ends a key for good.
5. **Two limits in each process.** 600 calls in a minute for a key, and the rate of wrong passwords
   for wrong keys from one address. They are separate, so neither one stops the keys of others.

## Threat Cases

| Case | Result |
|---|---|
| The database or a backup is stolen | it has hashes. Nobody gets a key from a hash of 256 random bits |
| A key is in a log, a trace, an error, or an address | Bloom writes its ID. A key in the address is not read |
| A key that ended comes with a valid cookie | `401`. The key decides alone |
| Two different keys come in one call | `401`. Otherwise a proxy and Bloom could each believe another one |
| A sign-in proxy sends its own `Authorization: Bearer` with each request | it has no `bloom_` prefix, so it is no key, and the session counts as today |
| A page of another website makes the browser call Bloom | the browser does not know the key, and the protection of ADR 0006 still applies |
| Somebody steals a key and wants to stay | the key makes no other key, password, link, account, or person at the media server, and it ends no session |
| Somebody steals the key of an owner and wants to shut others out | the key disables and deletes nobody, sets no end date, and revokes no key |
| Somebody takes a session, and the owner ends it while a key is made | the key is made in one transaction with a check of that session |
| An account loses a role | the next call has the new permissions |
| An account is disabled, and enabled later | its keys get `401` from the next call on, and work again later. No answer about the account is remembered. Somebody who must not come back needs a revocation |
| Somebody with `users.manage` looks at the keys of an account with more permissions | `403`. Otherwise they could stop the automation of an owner |
| Somebody tries keys | the address gets `429`. A valid key from the same address still works |
| A valid key calls without a pause | it gets `429`, and nobody else does |

## What This Does Not Stop

- A key of an owner can give the owner role to an account that exists. The person of that account
  can then sign in. The owner of Bloom decided that a key may do everything except what OP-9 covers.
  It can also take a role from somebody, and create an invite for a person who signs up in a browser.
- A new password does not end the keys of an account. Who had the session could have made one, so
  the list of keys belongs to the steps after a theft.
- Each process counts by itself. Two processes together allow twice as many calls.
- A key that is removed after a backup works again after its restore. The owner decided that a
  restore is exact.

## Alternatives

- **Keys with fewer permissions than their account.** A non-goal of the spec. A separate account
  with a small role does the same.
- **Signed tokens.** They cannot be revoked without a list, and then they need the database too.
- **A key instead of the session in the same code.** Each handler would have to know the difference.
