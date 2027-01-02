# Upgrade

Read the [changelog](../CHANGELOG.md) first. It lists new settings, migrations, and changed
behavior.

## Upgrade procedure

1. [Back up](install.md#back-up) the database and `BLOOM_SECRET_KEY`.
2. Get the new image.
3. Apply the migrations. With `BLOOM_DB_MIGRATE_ON_STARTUP=true`, this happens at startup.
   Otherwise, run the new image once with `-migrate`.
4. Stop the old version, or expect that on PostgreSQL deleting a media server or changing its
   exclusions can fail once while both versions run, and has to be repeated.
5. Start the new version, and check that `/readyz` answers `ready`.

For the quick start setup, steps 2 to 5 are:

```bash
docker compose pull && docker compose up -d
```

## Roll back

To go back one version, start the older image. Schema changes add before they remove, so
an older version can normally use the newer database. Read the exceptions below first.

WARNING: Do not migrate the schema down unless you have a backup. Most down migrations
delete the data that the migration added.

To go back further, [restore the backup](install.md#restore-a-backup) that you made with that
version. Use that version or a newer one for it.

## Versions that need care

The number is the migration that a version brings.

| Migration | What to do |
|---|---|
| 00004 usernames | It stops without changes when two usernames become equal after normalization. Rename one in the old version and try again. |
| 00006 roles | Existing accounts get no role. Give yours one with `bloom grant-role --username <name> --role owner`. |
| 00025 history imports | A down migration deletes imported statistics backups and their watches. |
| 00028 notifications | Upgrade every replica before the next release. That release drops support for older versions. |
| 00034 requests | It turns on **Keep a separate copy** for profiles whose name or quality mentions 4K, UHD, 2160, or Ultra HD, when another profile accepts the same kind. Check your profiles. |
| 00036 end of access | An older version does not apply end dates. |
| 00037 invite limits | An older version ignores an invite's limits and length of access. See below. |
| 00038 accounts | An account that came from an invite no longer matches users on other servers by name. Link it again where needed. |
| 00041 automatic approval | Only the `owner` role gets `requests.auto_approve`. See below. |
| 00043 followed titles | An older version follows a movie and a series with the same TMDB number as one. See below. |
| 00044 library growth | An older version does not record titles that leave a library. See below. |
| 00046 personal contacts | An older version ignores the addresses and Discord IDs that people entered, and the own emails that wait. All of them are there again after the next upgrade, and the emails go out then. Messages that the older version queued go out as it queued them: one for each person who wanted the event. A down migration deletes the contacts and the waiting emails. |
| 00047 problem reports | Only the `owner` role gets `reports.manage`. An older version ignores reports, and the rules of [automatic approval](#automatic-approval) apply to this permission too. A down migration deletes the reports. |
| 00048 release calendar | Nothing. An older version ignores the stored dates and reads none. They are there again after the next upgrade. A down migration deletes them, and Bloom reads them again. |
| 00049 API keys | Only the `owner` role gets `api_keys.manage.own`, and the rules of [automatic approval](#automatic-approval) apply to it too. An older version accepts no key, and keeps them for the next upgrade. A down migration deletes the keys. |
| 00050 modules | Every new module starts off. An older version ignores the switches and keeps them. See below. A down migration deletes them, and every module is off after the next upgrade. |
| 00051 restores | It adds an empty table for the time of each restore. An older version ignores it. A down migration deletes it. |
| 00052 indexer sites | Nothing, until you add one. An older version calls no site, and keeps them with their keys for the next upgrade. A down migration deletes the sites and their keys. |
| 00053 alerts | Alerts are off for every channel. An older version ignores them: it sends none, and a message that waits goes out after the next upgrade. A down migration deletes the open alerts and the choice of each channel, but not the messages. |
| 00054 backup permission | Only the `owner` role gets `admin.backup`. An older version ignores it, and the rules of [automatic approval](#automatic-approval) apply to this permission too. |
| 00056 waits of indexer sites | Every site stays on. An older version ignores the waits, and makes no call of its own to a site that is off, which is off again after the next upgrade. A down migration turns every site on and forgets the failures. |
| 00057 download clients | Nothing, until you add one. An older version calls no client, and keeps them with their credentials for the next upgrade. A down migration deletes them. The clients and their jobs go on. |
| 00058 site definitions | Nothing. An older version ignores the stored definitions and keeps them, so the newer one does not download them again. A down migration deletes them, and Bloom downloads them again while Indexers is on. |
| 00059 backup schedule | Nothing. An older version makes no daily backup, and leaves the files alone. The schedule goes on after the next upgrade. A down migration deletes the list of the files, so Bloom never deletes the ones from before. |
| 00061 calls of indexer sites | Nothing. It counts the searches and files of the last 24 hours for the daily limits. An older version neither counts nor limits. A down migration forgets the count. |
| 00062 searches for releases | Only the `owner` role gets `releases.search`, and the rules of [automatic approval](#automatic-approval) apply to it too. An older version does not search. It keeps the searches, and the next upgrade removes those that are too old. A down migration deletes them. |
| 00063 downloads | It adds an empty table for what Bloom sends to the download clients. An older version sends nothing, and keeps the table. What waited is sent after the next upgrade, and what was accepted is found there. A down migration deletes the table. The jobs at the clients go on. |
| 00064 sites with a definition | An older version shows every site with a definition as off and makes no call to it. Do not turn one on there, and do not change its key: it does not work, and you have to enter the key again after the next upgrade. Otherwise each one is on or off as before then. A down migration deletes these sites. |
| 00065 downloads permission | Only the `owner` role gets `downloads.manage`, and the rules of [automatic approval](#automatic-approval) apply to it too. |
| 00066 daily look for definitions | Nothing. Bloom now looks once a day for a newer set at its source. An older version does not. A down migration forgets which set you went back from. |
| 00067 updates of sites with a definition | Nothing. Each of these sites now tries the newest definition once, which costs it 2 or 3 calls. An older version goes on with the copy that the site has, and takes no newer one. A down migration forgets how the sites stand to the newest set. |
| 00068 helper for bot checks | It adds an empty table for the address of a helper. An older version calls no helper, and keeps the address for the next upgrade. A down migration deletes it. |
| 00069 sessions of sites | It adds two empty tables for the sites with a definition. An older version ignores them and keeps them. A down migration deletes them. Then a site begins again with the cookie or the password that you entered, so some sites need a new cookie. Bloom also forgets that a site has refused a password, and sends it once more. A backup that an older version makes has the sessions in it, encrypted, and a restore leaves them out. |
| 00070 stalled downloads | Nothing. The time without a part begins to count at the first look after the upgrade, and each client has 60 minutes. An older version ignores it, and a job can show as missing afterwards until the next look. A down migration deletes it. |
| 00071 handled downloads | Downloads that finished more than 14 days ago come to **Needs you**. Their time counts from the end that the client named, or else from the last look. An older version ignores what is handled, and keeps it. A down migration deletes it, and not the downloads. |
| 00072 removed downloads | Nothing. An older version shows a job that you removed with Bloom as missing when it was not finished, and keeps what Bloom knows about it. A down migration deletes that, and not the downloads. |
| 00073 blocked releases | It adds an empty table. An older version ignores it, and sends a blocked release again when somebody asks for it. A down migration deletes it, and nothing is blocked any more. |
| 00074 seeding wishes | Nothing. Bloom keeps what a site asks for from the next search on. An older version ignores it. A down migration deletes it. |
| 00075 passes for bot checks | No site uses a helper until you allow it. An older version calls none, keeps your choice, and says that such a site refuses its key or does not work. A down migration forgets the choice. |

### Modules that are turned on

A module keeps its switch when you go back one version and upgrade again. In between, the older
version does not know the module, so it makes no calls for it.

### Automatic approval

WARNING: After you roll back, do not give a custom role that had this permission to anybody
who must not have it, and do not choose it as the role for new accounts or for a group of
single sign-on. Everybody who gets the role has the permission after the next upgrade.

- Nobody can manage an account that has more permissions than they have. So a person with
  a custom role cannot manage an owner, or give this permission, until an owner adds
  `requests.auto_approve` to that role.
- An older version does not show the permission, and these requests wait for approval
  there. Roles keep the permission for the next upgrade.

### Invites with limits or a length of access

1. Upgrade every replica before you create such an invite.
2. Before you roll back, revoke every such invite.
3. Before you roll back, disable or delete people whose access ends soon.

### Followed titles after a roll back

Nothing is lost when you go back one version and upgrade again. In between, the older version
works as it did before:

- It sends messages for the movie and for the series of a followed number.
- Stopping removes both.
- A title that someone starts to follow has no kind. After the upgrade, **Followed titles** asks
  which one is meant.

### Growth of a library after a rollback

An older version keeps the record as it is and adds nothing to it. After the next upgrade, the
first catalog sync that completes compares the record with the catalog. It counts the titles
that came, left, or moved in the meantime on its own day, not on the day when it happened. The
days that Bloom showed before stay. A title that left and came back, or came and left, while
the older version ran stays invisible.
