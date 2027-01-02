# Indexers

Indexers are sites that list releases. Bloom keeps the ones that you have an account with, and
checks that they work. It does not search them for releases yet.

You need `admin.settings` for everything on this page.

## Turn it on

1. Open **Settings → Modules**.
2. Choose **Turn on** for **Indexers**. The answer takes about 4 seconds.
3. Choose **Set up indexers**.

**Settings → Indexers** is in the menu only while the module is on. When you turn it off, no new
call starts, and one that was under way ends within 30 seconds. Bloom says **Still stopping** until
then. It keeps your sites and their keys.

**Downloaders** needs Indexers, so turn Indexers on first, and off last. It has no function yet.

## Add a site

1. Choose **Add site**.
2. Choose the kind: **Usenet (Newznab)** or **Torrents (Torznab)**.
3. Enter a name, the address, and the API key from your account at the site.
4. Choose **Check and save**.

Bloom asks the site what it offers, and searches it once, because many sites accept a wrong key
until somebody searches. This can take 30 seconds. A site that does not pass is not saved:

| Bloom says | What to do |
|---|---|
| the site refuses this API key | copy the key again from your account at the site |
| the site answers for the other kind | choose the other kind |
| the address answers, but not like an indexer | enter the address of the API, and not of a web page |
| the site sends Bloom to `https` | enter the `https` address |
| the site sends Bloom to another host | choose **Allow**, when you trust that host |

- **Limits.** Enter how many searches, and how many downloaded files, the site allows in 24 hours.
  Empty means no limit. Bloom stores them now, and will keep to them once it searches.
- **Other allowed hosts.** Some sites keep their files at another host. It never gets the API key.
  Bloom does not follow a site to another address in a private network.

## Change, test, or remove a site

- **Edit** keeps the stored key when you leave the field empty. A site with another scheme, host, or
  port needs its key again, because a key belongs to one address.
- **Test** asks the site again, and says whether it works.
- **Remove** also deletes the key.

Bloom never shows a stored key. It makes one call at a time to each site, at least 2 seconds
apart. A site that had none for 15 minutes gets one light call.
