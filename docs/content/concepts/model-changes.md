# Model change notices

Models come and go on the gateway, and a profile's list of models changes.
Keyosk tells the people on a profile when that happens to their models: a new
model, one that is going away soon, one that is gone.

## What users see

- **A popup** on the first page a signed-in user opens after a change to their
  profile's models. It lists the changes the user has not seen yet: what is
  going away, gone or new. Closing it in any way (OK, Escape, a click beside
  it) counts as seen.
- **A note** in the lower corner for 3 days after that. Its Details button
  reopens the popup, and × hides the note.
- **A mail**, if the user has a working key, see [The mail](#the-mail).
- **A "retiring" badge** on the dashboard next to a model an admin has marked,
  once its users have been told (see [The retiring mark](#the-retiring-mark)).

Changes older than 30 days, or older than the user's account, are not shown.

Neither the mail nor the popup gives a date or a schedule. This is on purpose:
a date in a mail is a promise, and the operators of the gateway may not keep
it. The notices say what is changing, not when.

## How changes are found

Every 15 minutes Keyosk compares each profile's model list with the list it
last confirmed. A profile's list is the models it picks that the gateway
lists, or the whole gateway list if it picks none.

- The first run after an upgrade only records the current state. It announces
  nothing.
- If the gateway cannot be reached, or lists no models, the run is skipped. An
  outage never looks like every model being removed.
- A model that is only down stays on LiteLLM's model list, so it is never
  counted as removed.

## Waits

A change is announced only after it has held for some time:

| Change                                                                            | Wait    |
| --------------------------------------------------------------------------------- | ------- |
| A new model                                                                        | 6 hours |
| A model removed from a profile in Keyosk, while the gateway still has it           | 6 hours |
| A model that left the gateway, which an admin had marked as retiring               | 6 hours |
| A model that left the gateway, unmarked                                            | 3 days  |

The longer wait for an unmarked removal covers a gateway that only lost a model
for a while. A change that is undone before its wait ends is never announced.

## The retiring mark

On the **Models** tab of the admin panel, an admin can mark a model the gateway
lists as retiring. One hour later its users are told that it is going away soon,
by popup and by mail, and the dashboard shows a "retiring" badge next to it from
then on.

- Unmark the model within that hour and nothing is sent.
- Unmark it after the announcement and nothing is sent either; the badge goes,
  and so does the model's "going away soon" entry in the popup.
- When the model leaves the gateway, its removal is announced after 6 hours
  instead of 3 days. The mark stays until the removal is announced and is then
  lifted by itself, so a model missing from the gateway for a moment keeps its
  mark.
- A mark can be removed even while the gateway is unreachable.

## The mail

One plain-text mail per user, German first, then English. The subject is
"German / English".

- Only users on the profile whose key has not expired and is not missing get
  it. Users without a working key lose nothing: they still see the popup.
- Changes that happen close together go into one mail. A profile's mail waits
  while another of its pending changes would be announced within the hour.
- A failed delivery is retried for the users it missed only. An address the
  mail relay rejects is not retried.

Mail is sent the way the [expiry notices](expiration.md#expiry-notifications)
are, through the same mail settings.

## The wording

The **Models** tab also holds the text of the notices: a subject and a text,
in German and in English. Keyosk adds the greeting, the lists of models and the
link to the dashboard itself.

- A subject may not contain a line break, since it goes into a mail header.
- A subject is at most 200 characters, a text at most 4000.
- The popup shows the text's line breaks as written. It never renders markup.

## Turning the mail off

`MODEL_CHANGE_MAIL` (default `true`, see [Configuration](../configuration.md))
set to `false` keeps the detection, the popup and the badge, but sends no such
mail. The changes are recorded as handled, so turning the mail on later does
not send old news.

This is meant for an instance where models are tried out, such as a testing
installation.
