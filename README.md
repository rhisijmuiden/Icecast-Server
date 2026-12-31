<img src="branding/logo/favicon.svg" width="64" alt="">

# Icecast Server

Icecast 2.5 with a modern admin panel, statistics that remember, a new page for your listeners and one Debian package that installs everything.

[Nederlands](README.nl.md)

![Overview of the admin panel with live mounts and 24 hours of listeners](docs/screenshots/overview.png)

## Install

On Debian 12, Debian 13 or Ubuntu 24.04 (Intel/AMD and ARM):

```sh
curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/Icecast-Server/master/packaging/install.sh | sudo sh
```

Or download the `.deb` for your system from [Releases](https://github.com/rhisijmuiden/Icecast-Server/releases) and run `sudo apt install ./icecast-server_*.deb`.

The installer shows the address of the panel and your password when it is done:

| What | Address |
| --- | --- |
| Admin panel | `https://your-server:8008` |
| Page for listeners | `http://your-server:8000` |

The panel makes its own certificate, so your browser warns you once. If you had Debian's `icecast2` installed, its settings and passwords are copied and the old package is removed.

## What you get

**Statistics.** Listeners per mount over a day, week, month or year, busiest hours, traffic and players, and which titles drew listeners. Only totals are kept, never the IP addresses of listeners.

![Statistics](docs/screenshots/statistics.png)

![Titles that drew listeners](docs/screenshots/titles.png)

**Passwords.** Change the administrator, source and relay password. Icecast uses the new one right away, nobody is disconnected.

![Passwords](docs/screenshots/passwords.png)

**Relays.** Carry a stream from another Icecast server, over http or https. Test the connection before you add it.

![Relays](docs/screenshots/relays.png)

**A page for listeners.** With a player, live titles, recently played titles, light and dark, English and Dutch.

![Listener page](docs/screenshots/listeners.png)

**A player for your own website.** Choose the shape and colours in the panel, copy the code and paste it on your site. The player shows live titles and connects again when the stream drops out.

![Website player](docs/screenshots/website.png)

A website on https can only play streams that also have an https address, browsers block the rest. Put Icecast behind a reverse proxy with a certificate and enter that address in the panel.

Also in the panel: mounts, mail alerts through your own SMTP server (TLS, modern sign-in methods, DKIM), backups of every change, logs, and updates with a choice between the production and the test version.

![Info and updates](docs/screenshots/info.png)

![Dark theme](docs/screenshots/overview-dark.png)

The screenshots show demo stations and demo listeners.

## Connect a source

Use these settings in BUTT, Liquidsoap, Mixxx or another encoder:

| Setting | Value |
| --- | --- |
| Server type | Icecast 2 |
| Address and port | your server, `8000` |
| User | `source` |
| Password | the source password from the panel |
| Mount | for example `/live.mp3` |

## Forgot your password?

```sh
sudo icecast-panel reset-password
```

## Behind a reverse proxy

Set these in `/etc/default/icecast-panel` and run `sudo systemctl restart icecast-panel`:

```sh
ICECAST_PANEL_LISTEN=127.0.0.1:8008
ICECAST_PANEL_TLS=off
ICECAST_PANEL_TRUST_PROXY=1
```

## Changes to Icecast itself

- Fixed CVE-2026-132177, a use of freed memory in MP3 metadata.
- Fixed a lock that was never released after listing listeners. The next configuration reload then froze the server.
- Fixed crashes that any visitor could cause by reading the public statistics while a title changed or a source left.
- The title history has start times, skips repeats and reads titles in other encodings. `<max-history>` of a mount sets its length, 10 by default.
- New listeners of MP3 and AAC streams start on a whole audio frame, so browsers play within a second instead of first collecting 128 KiB.
- The players on the listener page, on your website and in the panel hand MP3 and AAC to the browser themselves. Edge otherwise waits about a minute of sound before a live MP3 plays.

The fixes have tests in `tests/regression`.

## Versions and branches

`master` is production: a new number in `VERSION` makes a release. Every push to `test` makes a test version. In the panel, under Info and updates, you choose which of the two you follow.

## Build it yourself

```sh
git clone --recursive https://github.com/rhisijmuiden/Icecast-Server
cd Icecast-Server
sudo apt build-dep ./
packaging/build-deb.sh
```

You also need the Go version named in `panel/go.mod`. The panel lives in `panel/`, its API is described in [panel/API_CONTRACT.md](panel/API_CONTRACT.md) and the house style in [branding/](branding/README.md).

## Licence and credits

Icecast is made by the [Icecast team at Xiph.Org](https://icecast.org) and available under the GNU GPL version 2, and so is this edition. This is an independent fork, not an official Icecast release. The original readme is in [docs/icecast-upstream.md](docs/icecast-upstream.md).

Powered by [RHIS](https://rhis.nl).
