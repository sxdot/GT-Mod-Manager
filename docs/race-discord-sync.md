# Calendar CMS and Discord synchronization

The **Calendar** tab in `/admin/catalog` lets administrators search upcoming or past races,
create races, edit titles/descriptions/game/organizer/time zone/start time/driver limits, and
delete events after confirmation. Existing owner IDs and signups survive edits. A driver limit
cannot be lowered below the current signup count. Stale edits and deletions are rejected when
the event or its signup count has changed. Event before/after history is available in the CMS.

A new or rescheduled event must start within the next year. Existing past events can keep their
original start while their other details are corrected. Local wall-clock times are parsed in
the explicit IANA zone; nonexistent daylight-saving times are rejected.

## Discord behavior

When the existing bot and announcement channel are configured:

- Creating a race, through either the public calendar or CMS, queues its announcement.
- Editing details updates the original bot announcement without re-pinging the configured role.
- Changing the absolute start time clears the old reminder claims in the same transaction as
  the edit. Reminders become due relative to the new start, including reminder leads that had
  already been delivered for the old schedule. Stale claimed reminders are checked before delivery.
- Rescheduling also posts an explicit time-change message containing the old and new Discord
  timestamps and the configured announcement-role mention.
- Deletion, including deletion through the existing public calendar controls, marks the original
  announcement cancelled and posts a cancellation notice without role/user pings. The event's
  signups and reminders are removed, while the audit and notification history remain.

The worker stores each announcement's channel/message ID. For pre-existing announcements that
predate this storage, it searches up to 1,000 recent channel messages for this bot's own original
announcement ending with the event's generated calendar link. It never selects a link inside
another event's description or another author's post. If the original cannot be found or has
been deleted, it creates and stores a replacement. Reading old announcements requires channel
history access; failures are surfaced as failed/retrying delivery instead of losing the edit.

## Delivery queue

`race_discord_jobs` is an additive transactional outbox, so a calendar save and its notification
job commit together. `race_announcement_messages` stores original message references. The existing
bot worker checks the outbox every two seconds, independently of its minute-based reminder poll.
Jobs are delivered in order for each event. No historical jobs are created during migration.

Failures use exponential backoff, respect Discord retry-after delays, and stop automatic retries
after eight attempts. CMS event details show queued/sent/retrying/failed status and an admin-only
retry button. A failed earlier job blocks later jobs for that event until retried, preserving
announcement order. Other events continue normally. Successful message IDs and stable enforced
nonces reduce duplicate posts after retries. Discord's nonce deduplication window is limited;
external delivery cannot be made strictly exactly-once across every network/crash boundary.

Existing bot token/channel/role settings are reused; no new secret is required. Bot tokens are
never returned by CMS APIs. Tests use an isolated SQLite database and a mock Discord REST server,
not the production channel. Calendar migration and UI verification do not edit existing races.

Reference: [Discord message API](https://docs.discord.com/developers/resources/message).

## Admin navigation

The public home-page header has one **CMS** link for admins instead of separate Moderation and
Analytics buttons. Both tools are linked in the CMS. `/admin/moderation` is admin-only and opens
the existing protected moderation dialog; moderation decisions still use the original APIs.
