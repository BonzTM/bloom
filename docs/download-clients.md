# Download clients

Download clients are the programs that download files: SABnzbd, NZBGet, and qBittorrent. Bloom keeps
the ones that you have, watches whether they work, and sends them releases from a search. Sending has no page yet,
so use [the API](api.md#send-a-release-to-a-download-client).

You need `admin.settings` for everything on this page.

## Turn it on

1. Open **Settings → Modules**.
2. Choose **Turn on** for **Indexers**, and then for **Downloaders**, which needs it.
3. Choose **Set up download clients**.

**Settings → Download clients** is in the menu only while the module works. When you turn it off, no new
call starts, and Bloom keeps your clients and their passwords.

**Does not work** on the Modules page means that **Downloaders** is on and Indexers is off. An older version of
Bloom can leave it so. Turn on Indexers again.

## Add a client

WARNING: qBittorrent blocks an address for an hour after five wrong passwords. Check the password
before you try again.

1. In your client, make a category that is only for Bloom.
2. Choose **Add download client**, and then the kind.
3. Enter a name, and the address as Bloom reaches it. It can be in your own network.
4. Enter what the client asks for:

   | Client | Oldest version | What to enter |
   |---|---|---|
   | SABnzbd | 4.2.0 | the API key. The NZB key is not enough |
   | NZBGet | 16 | a user and its password. The restricted user is enough |
   | qBittorrent | 5.0.0 | a user and its password, or from 5.2.0 on an API key without a user |

5. Choose **Show categories**, and then the category.
6. Choose **Check and save**.

Bloom signs in, and checks the version and the category. A client that does not pass is not saved:

| Bloom says | What to do |
|---|---|
| the client refuses this key, or this user or password | copy it again from the settings of the client |
| this key or user can only add jobs | enter the API key of SABnzbd, or another user of NZBGet |
| this version is too old | update the client |
| the client does not have this category | choose **Show categories**, or add it in the client |
| the client does not accept the host name or the port | allow the host name in the client, or enter its IP address. qBittorrent also wants the port that it uses itself, so give its container the same port outside |

NZBGet cannot pass on an emoji in the name of a category. Give the category another name there.

## Watch, change, or remove a client

- **State** says whether the client works. Bloom asks every 30 seconds. Two failed checks in a row count as a
  failure, and the home page lists it too.
- **Login refused** is only for qBittorrent. Bloom does not try the password again by itself, so that
  qBittorrent does not block it. Enter the new password with **Edit**, or repair it in qBittorrent and choose
  **Test**.
- **Edit** keeps the stored password or key when you leave the field empty. Another kind, user, scheme, host, or
  port needs it again.
- **Test** signs in again, and says which version answers. When qBittorrent merges trackers, it says that
  Bloom will give it no torrents. Turn off that setting.
- **Remove** also deletes the password or key in Bloom. The client and its jobs go on.

Bloom never shows a stored password or key.
