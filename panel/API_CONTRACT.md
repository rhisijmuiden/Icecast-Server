# Panel API contract

`icecast-panel` is one Go binary that serves the admin interface and this JSON API. Base path `/api`. All bodies are JSON, UTF-8. Times are unix seconds. Field names are camelCase.

## Rules

- Session: cookie `icp_session` (HttpOnly, SameSite=Strict, Secure on TLS). Login uses the Icecast admin user and password from `icecast.xml`.
- Every non-GET request needs header `X-Panel: 1` (CSRF guard) or gets 403 `csrf`.
- Errors: HTTP 4xx/5xx with `{"error":{"code":"<code>","field":"<optional field name>"}}`. The frontend translates `code`; the backend never sends prose. `error.errorDetail` may add a technical string (for connection tests), `error.retryAfter` the seconds to wait.
- Codes: `unauthorized` 401, `rate_limited` 429 (+`retryAfter`), `csrf` 403, `invalid` 422 (+`field`), `exec_event` 422, `not_found` 404, `exists` 409, `icecast_down` 502, `connect_failed` 502, `smtp_failed` 502, `busy` 409, `password_again` 422 (field `password`: a stored mail or relay password is not kept when the server changes), `not_audio` 415 (`/listen`), `internal` 500.
- Passwords are never returned. Fields named `hasPassword` say whether one is set. On write, an absent or empty password means "keep".
- `restartRequired: true` in a write response: the change is saved but needs a server restart. All other writes are reloaded immediately. The panel remembers this until Icecast has a new start time; `GET /session` and `GET /overview` return the remembered `restartRequired`.

## Session
- `POST /login` `{user,password}` -> 204 | 401 | 429. `POST /logout` -> 204.
- `GET /session` -> `{user, host, version, setupNeeded, restartRequired}` | 401. `setupNeeded` is true when a password is still `hackme`.

## Overview and statistics
- `GET /overview` -> `{online:bool, host, serverStart, listeners, peakToday, bandwidthKbps, sourcesActive, mountsTotal, publicUrl, restartRequired, mounts:[Mount]}`. When Icecast is down: `online:false`, `serverStart:null`, configured mounts only
- `Mount`: `{path, name, description, genre, live:bool, relay:bool, configured:bool, title, contentType, format, bitrate (kbps|null), listeners, peak, since (|null), listenUrl, spark:[int|null x 24]}`. `spark` holds the average per hour, oldest first; null = not measured. An unannounced `bitrate` is estimated after a minute. `format` is a label such as `MP3`, `Opus`, `Vorbis`, `AAC`. `listenUrl` is built from the browser-visible host and the Icecast port.
- `GET /stats?range=24h|7d|30d|365d` -> `{from,to,step, total:[int|null], series:[{path,name,values:[int|null]}] (sorted by listener hours, max 4, then one {path:"*other"} if needed), bandwidth:[kbps|null], summary:{peak, peakAt, average, listenerHours, trafficBytes}, topMounts:[{path,name,peak,average,listenerHours,trafficBytes}], countries:[{code,listeners}], agents:[{name,listeners}], hours:[24 floats: average listeners per hour of day]}`. All value arrays have the same length; null = no measurement. For `365d` the values are calendar days in the time zone of the server, from local midnight; `step` stays 86400, so around a clock change a day starts one hour off `from + i*step` (the middle of a step is always in the right day). `agents` groups user agents into names (VLC, Browser, foobar2000, Sonos, Other...) and counts samples, not people.
- `GET /stats.csv?range=` -> CSV download.
- `GET /titles?range=24h|7d|30d|365d&sort=gain|average&mount=` -> `{titles:[{path,name,title,plays,average,gain|null,peak,lastAt}]}`, the best 25 titles that started in the range. `mount` is optional. `average` is the number of listeners during the title, `gain` how many more there were at the end than just before the start, averaged over its plays. `gain` is null when unknown, for example in the first five minutes after a source connects.
- `GET /listen?mount=` -> the stream itself, for the player in the panel (browsers block http audio on a https page). Only mounts that are on air, else 404; `not_audio` 415; at most 5 at once per session, else `busy` 409. It counts as one listener with agent `icecast-panel` (group `Panel`).
- `GET /mounts/listeners?mount=/x` -> `{listeners:[{id, ip, agent, country, connectedSeconds, tls}]}`
- `POST /mounts/kick-listener` `{mount,id}`; `POST /mounts/kick-source` `{mount}` -> 204.

## Mounts (configuration)
- `GET /mounts` -> `{mounts:[MountConfig]}`; `POST /mounts` MountConfig + `password` -> 201; `PUT /mounts` `{path (existing), ...}`; `DELETE /mounts?mount=/x` -> 204. POST and PUT answer with the saved MountConfig. The values are what Icecast uses: of several `<mount>` blocks for one path the first, with gaps filled from the first matching `<mount type="default">` (never the user name or password). An inherited value can be overridden but not cleared: the answer then shows it again. `clearPassword:true` removes the own password (not together with `password`). An own password follows the rules under Passwords.
- `MountConfig`: `{path, name, description, genre, url, hidden, public, maxListeners (0 = unlimited), fallback, fallbackOverride, username, hasPassword}`. Path starts with `/`, chars `[A-Za-z0-9._~/-]`, not `/admin`, `/api`.

## Relays
- `GET /relays` -> `{relays:[Relay]}`, `POST /relays`, `PUT /relays` (key `mount`), `DELETE /relays?mount=/x`. Same answers and `clearPassword` as for mounts.
- `Relay`: `{mount, url (http/https), onDemand, username, hasPassword, metadata:bool, live:bool (read only)}`.
- https relays verify the certificate against the CAs of the system (added to the core in `src/slave.c`). A query string in `url` is `invalid`.
- `errorDetail` of `connect_failed`: `blocked`, `dns`, `refused`, `timeout`, `tls`, `no_http`, `no_data`, `not_audio`, `http_<status>`.
- `POST /relays/test` `{url, username, password, mount?}` -> `{ok:true, contentType, format, bitrate, name}` | 502 `connect_failed`. With `mount` and empty password the stored one is used, only when url host is unchanged.

## Passwords
- `GET /passwords` -> `{adminUser, items:{admin:{changedAt|null,default:bool}, source:{...}, relay:{...}}}`
- `PUT /passwords` `{kind:"admin"|"source"|"relay", password, currentPassword}` -> 204. Min 10 characters, max 128, printable ASCII without spaces at either end. `currentPassword` is the admin password, always required. Wrong -> 422 field `currentPassword`. Changing `admin` ends all other sessions.
- `PUT /admin-user` `{user, currentPassword}` -> 204.

## Server settings
- `GET /settings`, `PUT /settings`: `{hostname, location, adminEmail, maxClients, maxSources, burstSize, port, directory:bool (list in public stream directory)}` -> PUT answers `{restartRequired}`. `maxClients` must be more than twice `maxSources`, `burstSize` at most 524288. Icecast takes over a new port without a restart, but stops completely when that port is taken, so the panel tries it first (`invalid`, field `port`). A new `burstSize` reaches streams without their own mount only after they reconnect, then `restartRequired` is true.

## Mail
- `GET /mail`, `PUT /mail`: `{enabled, host, port, security:"starttls"|"tls"|"none", auth:"auto"|"plain"|"login"|"cram-md5"|"scram-sha-256"|"xoauth2"|"none", username, password, hasPassword, fromName, fromAddress, replyTo, recipients:[string], dkim:{enabled, domain, selector, hasKey, dnsRecord (read only)}, events:{sourceDown, sourceUp, passwordChanged, updateAvailable, serverDown}, downDelaySeconds, lang:"en"|"nl"}`. `lang` is the language of the mails (default `en`). Absent fields keep their value. With `security:"none"` a user name is only accepted for a local mail server (`invalid`, field `security`). For `xoauth2` the password is the access token. `dnsRecord` is the value of the TXT record `<selector>._domainkey.<domain>`. DKIM errors have field `dkim.domain`, `dkim.selector` or `dkim.enabled`.
- `POST /mail/test` `{to}` -> 204 | 502 `smtp_failed` with `errorDetail`. `POST /mail/dkim` `{domain, selector}` -> `{dnsRecord}` generates and saves a new key.

## Backup
- `GET /backups` -> `{items:[{id, at, reason}]}`: automatic copies of `icecast.xml` made before each change (last 30). `reason`: `mount-add`, `mount-edit`, `mount-delete`, `relay-add`, `relay-edit`, `relay-delete`, `password-admin`, `password-source`, `password-relay`, `admin-user`, `settings`, `restore`, `import`. `POST /backups/restore` `{id, currentPassword}` -> `{restartRequired}`.
- Restore and import answer `exec_event` and change nothing when the file starts a program (`<event type="exec">`, `<on-connect>`, `<on-disconnect>`) that the current `icecast.xml` does not start with the same trigger and options. Such an event can only be added on the server itself.
- `POST /backup/export` `{currentPassword}` -> `.json` download (configuration and panel settings, contains passwords). `POST /backup/import` the same JSON plus `currentPassword` -> `{restartRequired}`. The paths of this machine are kept. An `invalid` answer has field `format`, `icecastXml`, `panel.channel` or a mail field.

## Logs
- `GET /logs?name=error|access&lines=200` -> `{lines:[string]}` (max 1000).

## Info and updates
- `GET /info` -> `{version, core, channel:"production"|"test", os, arch, repo, uptime, panelUptime}`: `core` such as `2.5.0`, `repo` as `owner/name`, times in seconds; `core` and `uptime` are null when Icecast is down
- `GET /update` -> last result `{checkedAt|null, current, latest|null, available:bool, notes, url, supported:bool, state:"idle"|"running"|"done"|"failed", errorCode}`. `errorCode`: `check_failed` (state stays `idle`), `no_update`, `unsupported`, `not_installed`, `download_failed`, `verify_failed`, `install_failed`, `helper_missing` (nothing picked up the request within a minute), `helper_died`, `internal`. `POST /update/check` -> same.
- `PUT /update/channel` `{channel}` -> same as GET /update (checks at once). `POST /update/install` -> 202 | 409 `busy` | 422. The panel restarts and forgets all sessions: the frontend polls `GET /info` until it gets a 401, reloads itself, and compares `version` in `GET /session` after the new login. `state` in `GET /update` tells about a failure.
- `POST /restart` -> 202 restarts Icecast through the root helper | 409 `busy`. Follow `serverStart` in `GET /overview`.
