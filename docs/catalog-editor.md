# Admin catalog editor

Sign in to the website as an administrator and choose **Catalog editor**, or open `/admin/catalog`.
Contributors cannot access the editor or its write APIs. The editor applies changes immediately
when saved; existing moderation and archive-upload workflows continue separately.

## Mods and versions

Search by title, slug or description, select a mod, and edit its title, description, category,
version labels, changelogs, or license/attribution. The editor lists all versions and their
moderation state. Game, slug, ownership, archive filename, checksum and size are read-only to
preserve stable URLs, installer keys and archive integrity. The newest approved upload remains
the catalog release; changing a version label does not change release ordering.

Tick **Private** to remove a mod from public catalog results, detail pages, pictures and downloads.
Its owner and administrators can still download it while signed in, from **My submissions** or the
editor; everyone else gets "not found". Untick it to make the mod public again. Being private preserves uploaded files and moderation decisions and is
independent of approval. To add an archive or a new mod, use the existing home-page upload flow
and moderation process.

**Delete mod** permanently removes a mod, all its versions, and their archives and pictures, after
you type its title. It cannot be undone, and the slug becomes free for a new upload. The mod's
details stay in the change history (`catalog_audit`). The app keeps copies people already installed.

Saves are transactional and reject stale revisions rather than overwriting another editor's
changes. Reload the saved details after a conflict. Unsaved mod changes prompt before navigating
away. The history section shows the administrator, UTC timestamp, and before/after information
for the latest 50 editor changes to that mod.

## Categories

Add categories with a stable lowercase key, a display label and sort order. Rename display labels,
change ordering, or retire a category by disabling **Accept new uploads**. Category keys do not
change. Retiring preserves existing mod assignments and filtering for categories with existing
mods. Active categories populate the website upload form; database validation accepts the same
active keys. Display labels appear on the website and public API as `category_label`; existing
`category` keys remain compatible with clients. Desktop clients retain their own built-in filter UI.

Category history records the same administrator and before/after information as mod history.
Saved category edits take effect on newly loaded public pages.

## Calendar and admin tools

The Calendar tab supports creating, editing, rescheduling and deleting calendar events, with
signup preservation, driver-limit checks, stale-edit protection, history and Discord delivery
status/retries. See [Calendar and Discord synchronization](race-discord-sync.md) for reminder and
announcement behavior. Moderation and Analytics are linked from the CMS header. The public home
page shows a single CMS button for administrators.

## Deployment

The additive `database.CMSSchema` creates `mod_categories`, `mod_editor_state`, and `catalog_audit`
on server startup and seeds the existing category keys without overwriting edited labels or
reactivating retired categories. Back up SQLite with its backup API before deploying; do not copy
an active WAL database as a standalone file. Test the schema on the backup and run integrity and
foreign-key checks. No archive files or existing mod/version records are changed by migration.

Run the repository's sequential server tests, vet and build, then install the embedded server
binary and restart `gt-mod-repo.service`. No new Caddy route or game-page changes are required.
API writes require an administrator session, exact configured Origin, JSON content type and the
`X-GTMods-CMS: 1` header. Unknown JSON fields and invalid values are rejected. Public rendering
escapes descriptions and labels; archive paths and checksums cannot be rewritten through the CMS.
