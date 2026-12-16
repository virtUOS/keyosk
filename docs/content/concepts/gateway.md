# Working with the LiteLLM gateway

## People in LiteLLM

Each person with a key has a LiteLLM internal user, which holds their budget.
Keyosk labels it with the person's username (`user_alias`), so LiteLLM's
user list shows who is who. Each key is bound to that user, and its alias,
`<subject>-<username>-<random>`, names the person as well. When someone logs
in with a new username, the limit sync updates both labels. Keys themselves
carry no email address.

With `LITELLM_USER_EMAIL=true` Keyosk also records the person's email
address on their user. That is what makes them findable: LiteLLM's user
search only matches user IDs and addresses. Turn it on only where every
address is unique across everything connected to the gateway, other Keyosk instances
included. LiteLLM's own SSO login, for its admin UI, looks users up by
address, and with two users sharing one it attaches the login to either of
them. Turning the option on or off changes nothing until each key is pushed
again; run `keyosk -resync-limits` to do that for all of them.
Turning it off does not remove addresses already recorded.

## What a key may call

A key from Keyosk can call the gateway's model routes and nothing else: chat,
embeddings, the model list, pass-through endpoints and whatever else LiteLLM
groups as `llm_api_routes`. Keyosk sets that as the key's `allowed_routes`,
which is what the "AI APIs" key type in LiteLLM's UI does.

LiteLLM's own default is no restriction. A key may then call every route its
owner may, and an internal user may create keys for themselves. Such a key
has none of the profile's limits apart from the person's budget, and Keyosk
does not know it, so it is never revoked and never expires.

The limit sync sets the routes again with every push. A key issued before
Keyosk restricted routes gets the restriction from the first sync after the
upgrade, which pushes every unexpired key once. Routes added to a key in
LiteLLM directly last until its next push.

Keyosk gives every key it issues an alias, so a key that has a user but no
alias came from somewhere else. To list those, page by page:

```sh
curl -s "$LITELLM_BASE_URL/key/list?return_full_object=true&size=100&page=1" \
  -H "Authorization: Bearer $LITELLM_MASTER_KEY" |
  jq -r '.keys[] | select(.user_id != null and .key_alias == null)
         | [.user_id, .token, .created_at] | @tsv'
```

`total_pages` in the answer says how many pages there are. The list misses a
key that was given an alias. A person has one key from Keyosk at a time, and
`/user/info?user_id=<id>` shows every key of one user. `/key/delete` takes the
tokens, as under [Replacing a key](#replacing-a-key).

## Several Keyosk instances on one gateway

A person's budget, the widest quota window of their profile, is held on a
LiteLLM internal user rather than on their key, so it survives a key rotation.
That user is named after the person's OIDC subject. Two instances that use the
same gateway and the same identity provider therefore share every person's
budget, and each instance's limit sync overwrites what the other one set.

Give every instance on a shared gateway but at most one its own
`LITELLM_USER_ID_PREFIX`. Its users are then named `<prefix>:<subject>`, and
the instances don't touch each other's budgets. A single instance needs no
prefix; without one, users are named after the plain OIDC subject.

Set the prefix before Keyosk issues its first key. Changing it later is
not supported: keys stay bound to the old users, and keep counting against
their budgets, until each key is updated again. If it has to be done, run
`keyosk -resync-limits` afterwards. The sync then moves every
unexpired key to the new users, which start with nothing spent. The old users
are left in the gateway; don't delete them while another instance's keys still
belong to them, as deleting a LiteLLM user also deletes its keys.

## Replacing a key

When someone generates a new key, Keyosk creates it in the gateway first,
stores it, and only then revokes the old one, so that a failure never leaves
them without a key. If the gateway does not answer the revocation, the old key
would stay valid until it expired, with nothing in Keyosk left to revoke it
by. So it is queued instead, and a background job tries again every 5
minutes until the gateway no longer has the key (`key.old_revoked` in the
audit log). A key that expires first is dropped from the queue, since the
gateway refuses it anyway.

Meanwhile the owner's dashboard says that the old key could not be revoked
yet and may still work, and asks them to tell an admin if they replaced it
because someone else knows it. The new key's `key.generated` entry in the
audit log names the old key as not revoked yet. `keyosk_revocations_pending`
counts the queue (see [Metrics](../monitoring.md#metrics)).

An admin who cannot wait for the job can delete the old key in LiteLLM
directly; the job then finds it gone. The key's prefix in the audit log does
not identify it there, but Keyosk's log does: each failed attempt logs
`revoke replaced key` or `retry revocation` with the key's `key_ref`, the
token LiteLLM knows the key by. With Keyosk's settings in the environment:

```sh
curl -X POST "$LITELLM_BASE_URL/key/delete" \
  -H "Authorization: Bearer $LITELLM_MASTER_KEY" \
  -H "Content-Type: application/json" \
  -d '{"keys": ["<key_ref>"]}'
```
