# Indexers

Indexers are sites that list releases. Bloom keeps the ones that you have an account with, and
checks that they work. With them, you can [find releases](#find-releases).

You need `admin.settings` to turn Indexers on and to change sites, and `releases.search` to search.

## Turn it on

1. Open **Settings → Modules**.
2. Choose **Turn on** for **Indexers**. The answer takes about 4 seconds.
3. Choose **Set up indexers**.

**Settings → Indexers** is in the menu only while the module is on. When you turn it off, no new
call starts, and one that was under way ends within 30 seconds. Bloom says **Still stopping** until
then. It keeps your sites and their keys.

**Downloaders** needs Indexers, so turn Indexers on first, and off last. See [Download clients](download-clients.md).

## Add a site

A site has an API that speaks Newznab or Torznab, or Bloom knows how to read it from a list.

For a site with an API:

1. Choose **Add site**, then **A site with an API**.
2. Choose the kind: **Usenet (Newznab)** or **Torrents (Torznab)**.
3. Enter a name, the address, and the API key from your account at the site.
4. Choose **Check and save**.

For a site of the list:

1. Choose **Add site**, then **Choose from the list**.
2. Enter a part of its name. You can also choose the kind and the language.
3. Choose the site.
4. Enter what its form asks for, such as an API key. A text with links says where you find it.
   Bloom shows the host beside each link, because these texts come with the definition.
5. Choose **Check and save**.

Bloom cannot use every site of the list yet. **Show sites that Bloom cannot use yet** also shows
those, each with the reason.

Bloom asks the site what it offers, and searches it once, because many sites accept a wrong key
until somebody searches. This can take 30 seconds. A site that does not pass is not saved:

| Bloom says | What to do |
|---|---|
| the site refuses this API key | copy the key again from your account at the site |
| the site answers for the other kind | choose the other kind |
| the address answers, but not like an indexer | enter the address of the API, and not of a web page |
| the site sends Bloom to `https` | enter the `https` address |
| the site sends Bloom to another host | choose **Allow**, when you trust that host |
| the site answered in a way that Bloom does not know | check what you entered, and your account at the site |
| the site says the same after too many calls and for a wrong key | check the key, or wait a while |

- **Limits.** Enter how many searches, and how many downloaded files, the site allows in 24 hours.
  Empty means no limit. At the limit, Bloom makes no more such calls until the oldest one is 24
  hours ago, and a search still shows the results of the other sites. Calls of other programs with
  the same account are not in this count.
- **Large files.** Bloom reads the file of a release into memory, up to 100 MiB. Most have less than
  5 MB, and one of a very large release has about 20 MB, which fits into a container with 128 MiB. A file near
  100 MiB needs about 300 MiB for a moment, and about 700 MiB when Bloom sends it to a download client. With less
  memory, the system can stop Bloom, and it starts again. Give the container 1 GiB when you want files of that size.
- **Other allowed hosts.** Some sites keep their files at another host. It never gets the API key.
  When a site failed for such a host and you allow it, Bloom checks the site at once.
  Bloom does not follow a site to another address in a private network.

## Find releases

**Find releases** is in the menu for everybody with `releases.search`, while Indexers is on.

1. Enter what you look for, and choose **Search**. Bloom asks every site that is on, at the same time.
2. Read what each site says. The results of a fast site show while a slow one still works. After 30
   seconds the search ends.

On the page of a movie or a series, **Find releases** opens the same page with the title filled in.
For a series, you can enter a season and an episode. Bloom asks a site by the ID of the title when
the site can do that, and by its name otherwise.

| Bloom says | What it means |
|---|---|
| Nothing found | the site answered, and has nothing |
| Failed | the site did not answer well. The reason is beside it |
| Not asked | Bloom made no call: the site waits after a failure, its daily limit is reached, it has no fitting search, or other calls took the whole time |
| Stopped | Indexers or the site was turned off or changed, or Bloom stopped |

- A search has its own address. Opening it again shows the same results and asks no site.
- Only you see your searches. Bloom deletes the results after 24 hours.
- You can run three searches at once.
- Bloom only lists what the sites have. It chooses and downloads nothing by itself.

### Save a file

**Save** beside a result gets its `.nzb` or `.torrent` from the site, and your browser stores it. Give it to
your download client, or let Bloom [send the release](download-clients.md#send-a-release) there. Some torrent sites have a magnet link instead, which you can open or copy.

- Each file counts for the daily limit of files of the site. A magnet link does not.
- At the limit, or while the site waits after a failure, Bloom says when the next file can be saved.
- Results can be saved for 24 hours, and only by who searched.
- The security log has who saved a result of which site, and how it ended. It does not have the title.

## Change, test, or remove a site

- **Edit** keeps the stored key when you leave the field empty. A site with another scheme, host, or
  port needs its key again, because a key belongs to one address.
  For a site that comes from a definition, search again after you change its key: an older result can have
  the old key in its link.
  When Bloom says that it has no key for a site any more, enter the key again here. The installation can
  have another `BLOOM_SECRET_KEY` now, or an older version of Bloom can have written over the key.
- **Test** asks the site again, and says whether it works. It does not count for your limit in Bloom,
  but the site may count it.
- **Remove** also deletes the key.

Bloom never shows a stored key. It makes one call at a time to each site, at least 2 seconds
apart, or more when a definition asks for it. A site that had none for 15 minutes gets one light call.
Some sites that come from a definition have no page that shows whether the login works. There this call is a
search. It does not count for your limit in Bloom, but the site may count it: up to 96 in a day.

## Turn one site off

**Turn off** stops every call to one site, and keeps its settings and its key. You can still change
its name and its limits. A new address or key needs a check, so turn the site on first. After
**Turn on**, Bloom checks the site within a minute, unless it still waits after a failure.

## When a site does not work

The list says why, since when, and when Bloom tries again. The other sites go on as before.

| After | Bloom waits |
|---|---|
| the first failure | 1 minute |
| more failures in a row | 5, 10, 20, 40, and then 60 minutes |
| a site that says how long to wait | as long as it says, up to 24 hours |
| a refused or missing API key, an old cookie, a refused name and password, a missing code of an app, or a picture that nobody has read | 6 hours |

Bloom then checks the site with its next regular call, which can be up to 15 minutes later. **Test**
does not wait: it asks the site now, and a good answer ends the wait. A restart of Bloom keeps the
waits.

Some sites check that a person with a browser is there before they answer. Bloom says so, and your key or
cookie is not the cause. See [Sites with a bot check](#sites-with-a-bot-check).

**Needs a newer version of Bloom** is no failure. It stands at a site whose definition only a later version
can use, for example after you went back one version. Bloom does not call the site, and tries it again after
the next upgrade.

## Sites that need the cookie of your browser

Some sites know you only by the cookie of your browser. For such a site:

1. Sign in to the site with your browser.
2. Copy the whole value of the header `Cookie` from a request to the site. The developer tools of the browser show it.
3. Enter it as the cookie of the site. When the site also asks for the User-Agent, copy that one from the same browser.

Bloom stores the cookie encrypted, and sends it only to the address of the site. When the site sends a new
cookie, Bloom goes on with that one, also in every other process, and a backup does not have it. When the site does
not take that any more, Bloom tries the one that you entered once more. Bloom sets no limit for its age: that is
up to you and the site. A session can end, and then the site often shows an empty list and no error.
So Bloom also opens a page that only a signed-in person sees: in each test and regular check, and after a search
without results, or when something else comes than a list or a file, at most once in 15 minutes. This does not count for your limit in Bloom, but the site may count
it. When the site does not know you any more, it says that it needs a new cookie, and Bloom waits.

## Sites that need your name and password

WARNING: Many sites lock an account after a few wrong passwords. Check your name and password at the site with
your browser before you enter them here.

Bloom signs in when you save such a site, and again when the site has forgotten it. Bloom stores the password
encrypted, and sends it only to the address of the site. A session lasts 30 days at most, and a backup does not
have it.

| The site | Bloom |
|---|---|
| takes the password | goes on with the session, in every process |
| refuses it | says so, and never sends it again by itself |
| gives an answer that says neither | says so, and tries it again after the usual wait |
| cannot be reached | tries it again after the usual wait. That does not count as a sending |

- To send a refused login again, choose **Test**, and then **Send this login again**. You can also enter another
  password.
- A login goes out at most three times in 24 hours without a success, and ten times in all. This holds for you too:
  after that, Bloom sends nothing, and says from when it can again. Another name or password goes out at once.
  Bloom itself waits 15 minutes between two.
- Signing in can take longer than a search. The search then says that Bloom had to sign in first. Search once more.
- When Bloom cannot tell what an answer means, sign in with your browser. The site can want something else from
  you, such as a new password or an answer to a question.

Some sites also ask for a code of an app, such as **2FA code**. Such a code works once, so Bloom does not store
it. When the site has forgotten Bloom, it says that it needs a new code: edit the site, and enter the code of
that moment. Leave the field empty when your account does not use an app. When you have
turned the app off at the site, enter your password again and leave the code empty.

When Bloom does not find the login form of a site, the site often wants something else first, such as a check that
you are no robot. Open the site with your browser to see it. Bloom never sends the password to another host, also
when you have allowed that host.

## Sites that show a picture at their login

WARNING: Many of these sites count a wrong answer as a wrong password, and lock out who is wrong too often. Look
closely before you answer.

Some sites with a name and a password also show a picture that a person has to read. Bloom never reads it
itself, and sends it to no service.

1. Add the site as every other one, and choose **Check and save**. Bloom shows the picture of the site.
2. Enter what you see. When the site also asks for a code of an app, enter a new one.
3. Choose **Check and save** again. Bloom sends your login with your answer.

Choose **Show a new picture** when you cannot read one. That costs no answer. You have ten minutes for each picture,
and the site can end it earlier.

Bloom cannot sign in there by itself again. So it stays signed in as long as the site allows. When the site
has forgotten it, or after you restored a backup, the list says that the site shows a picture. Bloom sends
nothing meanwhile. Choose **Test** beside the site, and read the new picture.

- When the login or the answer was wrong, most sites do not say which. Check your name and your password too.
- For a site that is saved, Bloom sends at most three answers in 24 hours without a success. The page says how many
  are left. While you add a site, nobody counts your answers, and the site itself can lock you out. So stop after
  two wrong ones, and look at your login with the browser.
- When you cannot see the picture, there is no other way to sign in at such a site. Somebody else with the permission
  to change these settings can add or test the site for you, and read the picture.

## Sites that Bloom knows without a definition

A few sites have an interface of their own. Bloom knows them without a definition, so they are in the list
also before the first download, and work in the same way as the others:

| Site | It asks for | Searches by |
|---|---|---|
| BroadcastheNet | API key | name, TVDB and IMDb ID, season and episode. It has series only |
| HDBits | user name and passkey | name, IMDb ID for movies, TVDB ID for series, season and episode |
| FileList | user name and passkey | name, IMDb ID, season and episode |
| PassThePopcorn | API user and API key | name, IMDb ID. It has movies only |
| GazelleGames | API key with the rights User and Torrents | name. It has games, and some music and books |
| Orpheus | API key | name. It has music, and some programs and books |
| Redacted | API key | name. It has music, and some programs and books |
| DesiGaane | API key | name. It has music only |
| AlphaRatio | [user name and password](#sites-that-need-your-name-and-password) | name, IMDb ID for movies, season and episode |
| BrokenStones | user name and password | name. It has programs and games for macOS and iOS |
| DICMusic | user name and password, or a [cookie](#sites-that-need-the-cookie-of-your-browser) | name. It has music, and some programs |
| GreatPosterWall | user name and password, or a cookie | name, IMDb ID. It has movies only |
| AnimeZ | user name, password, and PID | name, season and episode. It has anime and manga |
| AvistaZ, PrivateHD | user name, password, and PID | name, IMDb and TMDB ID for movies, IMDb and TVDB ID for series, season and episode |
| CinemaZ | user name, password, and PID | name, IMDb ID, season and episode |
| ExoticaZ | user name, password, and PID | name. It has content for adults |
| IPTorrents | [cookie](#sites-that-need-the-cookie-of-your-browser) and User-Agent of the same browser | name, IMDb ID, season and episode |

Most of these sites do not publish how their interface works. Bloom follows what other public programs do,
and was not tried at the sites themselves. So look at the first results. In summer, the dates of FileList can
be an hour off. When an answer is not what Bloom expects, it says so, and never shows an empty list instead.

Nothing public says what FileList and PassThePopcorn answer to a wrong key. HDBits and PassThePopcorn can say
the same after too many calls and for a wrong key.

The files of BroadcastheNet can be at another host than its API. The first file then says which host, and you
choose whether to allow it. For a file of GazelleGames, Bloom first asks the site for the passkey of your
account. It does not store it. Results of GazelleGames that only lead to another site are skipped.

BroadcastheNet, FileList, and PassThePopcorn allow about 150 calls in an hour. Bloom has no limit for an hour.
It makes a call only for a search, a file, a test, and its check after 15 quiet minutes.

IPTorrents has no API, so Bloom reads its page. Set **Torrents - Category column** to **Icons** in your settings at
the site. With words in its place, results come without a category. When the page does not show your account,
Bloom asks for a new cookie. Nothing public says what the site answers after too many calls.

AnimeZ, AvistaZ, CinemaZ, ExoticaZ, and PrivateHD give Bloom a token for your login. Your PID is in your profile at the
site. Other programs say that only members of a certain rank can use this. Bloom then says that the site refuses your
login. Nothing public says how long a token lasts, so Bloom signs in again when the site does not take it any more. These
sites answer a search without a result as if its page did not exist. Bloom shows that as nothing found. When their list
of new releases does not exist either, the interface has gone: the test and the regular check of the site then fail.

When your account at DICMusic or GreatPosterWall has a second factor, enter the cookie of your browser and leave the
name and the password empty. With a cookie, Bloom never sends a password. AlphaRatio and BrokenStones only take a name
and a password. Nothing public says in which time zone most of these sites give their dates, so Bloom reads them as
UTC.

A site that you added from a definition goes on with definitions, also when a later version of Bloom knows
the same site without one. To change over, remove it and add it again.

## Sites with a bot check

Some sites check that a person with a browser is there before they answer. Bloom recognizes the check of
Cloudflare. The check can end by itself, so Bloom tries again after the usual waits. It ends no session, and
Bloom sends no password because of it.

A helper can pass the check for a site of the list: it opens the site in a real browser. The helper is
[FlareSolverr](https://github.com/FlareSolverr/FlareSolverr), which you install and run yourself. Bloom was
tested with version 3.5.2. The helper does not always succeed, because a site can want something that only a person can do.

WARNING: The helper opens pages of sites that you do not control. Run it where it cannot reach your private
services. Let only Bloom reach the helper, because it has no password.

1. Open **Settings → Indexers**, and choose **Set up a helper** under **Bot-check helper**.
2. Enter its address, such as `http://192.168.1.20:8191`. `localhost` and `127.0.0.1` do not work, also when
   the helper runs on the same machine: enter the address of that machine in your network.
3. Choose **Check and save**. Bloom asks the helper for its version, and saves it only when it answers.
4. Edit the site, and choose **Use the helper for bot checks**. In the list for a new site, **Can need the
   bot-check helper** marks the sites whose definition says so. The
   [sites that Bloom knows without a definition](#sites-that-bloom-knows-without-a-definition) have no such choice.
   They work again when their check ends.
5. Choose **Check and save**.

- **When it is used.** Bloom asks the helper only after the site has shown its check, and only when somebody uses the
  site: when you save or test it, search, or get a file. A regular check of Bloom starts no browser. What the
  helper gets is good for some time, often 30 minutes and at most a day, for all searches and all processes of Bloom.
- **What it gets.** The address of the page. That can have the words of a search in it. When the address depends on
  a key, a password, or a cookie, the helper gets only the address that you entered for the site. It never gets
  your login.
- **With a picture.** A site can also show a [picture at its login](#sites-that-show-a-picture-at-their-login). The helper passes the check first, and then
  Bloom shows you the picture.
- **How long it takes.** The first search after a check can end before the helper does. Bloom then says that the helper
  is still at the site. Search once more.
- **Where it runs.** The helper must reach the site by itself. A firewall can stop a container. Most sites take what the helper got only from the same public address. So the helper and Bloom must
  reach the site the same way, with the same public address, and both with IPv4 or both with IPv6.

| Bloom says | What to do |
|---|---|
| the helper does not answer | start the helper. The site waits only one minute after each failure, and one alert tells about the helper and its sites |
| the helper could not pass the check | read the log of the helper. The helper may not reach the site, may need an update, or the check can want something from a person |
| the site shows the check again | let the helper and Bloom use the same public address |
| another host that the site uses has a check | nothing helps yet. The helper passes only the check of the site itself |

**Bot-check helper** shows whether the helper works, and since when it does not. **Remove the helper** ends its use for all
sites, and keeps the choice of each one. A backup has the address of the helper and these choices, and not
what the helper got.

## Definitions of sites without an API

Many sites have no API. A definition tells Bloom how to read the pages of one of them. Bloom keeps
the definitions, and lists these sites when you choose [**Add site**](#add-a-site). Each site keeps its
own copy of its definition, so it goes on when you take another set.

When the definitions change while you fill in a form, Bloom sends and saves nothing. Choose **Open the
form again**, and enter your settings anew.

Bloom downloads a public set from GitHub after you turn Indexers on. **Definitions**, below your
sites, shows where the set comes from, its version, date, and license, and how many definitions it
has. It also lists the first 100 that Bloom cannot use, each with the reason.

When a download fails, the page says why and when Bloom tries again. Choose **Try again now** to end
the wait. Your sites with an API do not need the definitions, and work all the time.

- Bloom looks once a day for newer definitions at the source. Each site tries its newer one with the login
  that you entered, and uses it only when it works. That costs the site 2 or 3 calls, which do not count
  for your limit. Until then the site goes on with its own copy. A try never sends your password: when the site
  has forgotten Bloom, the try waits until the site is signed in again.
- The list says below a site why it is not on the newest definition yet. That is no failure: the site goes
  on with its copy. **Try again** is there after a newer definition did not work.
- Bloom does not call a new address of a site, and does not give it your login. Choose **Review** beside
  the site to see the new address. Check that it is right, enter your login again, and choose **Check and
  save**. **Review** is also there when a newer definition asks for other settings.
- When a site changes its login form, Bloom cannot sign in with its copy any more, and a try never sends your
  password. Choose **Review**, and then **Check and save**. Bloom signs in once with the newer definition and
  the password that it has. When that fails, the site stays as it was.
- **Use the set before** goes back to the last set, for example when a new one is bad. Bloom skips the
  version that you left, and takes the next one.
- **Change source** names another `.zip` file, or the public source again. When the source sends
  Bloom to another host for the file, enter that host under **Other allowed hosts**. Bloom keeps the
  set in use until the new one is there.
- **Upload a file** uses a `.zip` file of at most 16 MB with definitions as `.yml` files. Bloom keeps
  it until you upload another one or save a source.

Bloom does not use a proxy for outgoing calls, so an installation without direct access uploads a
set.
