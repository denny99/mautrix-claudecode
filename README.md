# mautrix-claudecode

A Matrix bridge that turns your local [Claude Code](https://claude.com/claude-code) sessions into chats. Every
session shows up as its own room. You can follow Claude from your phone, and a reply in the room becomes your next
prompt in the session.

Written in Go on [mautrix-go](https://github.com/mautrix/go) bridgev2 (v0.24.2). It has two halves:

- **this bridge**, an appservice next to your Synapse, and
- **the Claude Code mod** [`claudecode-bridge`](https://github.com/denny99/claude-plugins/tree/main/plugins/claudecode-bridge),
  which runs inside Claude Code on your computer and talks to the bridge over a small HTTP API.

```
Claude Code ── mod ──▶ POST /api/v1/rows ──▶ bridge ──▶ one Matrix room per session
Claude Code ◀─ mod ─── GET  /api/v1/inbox ◀── bridge ◀── your reply in that room
```

It was built for the [Messenger](https://github.com/denny99/messenger) app (a FluffyChat fork), which shows these
rooms with a Claude Code badge and keeps each session a separate chat. Any Matrix client works.

## What you see in Matrix

| In Claude Code | In the room |
|---|---|
| your prompt | a message from you (double puppeting) |
| Claude's text | a message from the session's ghost, Markdown rendered |
| a tool call | one notice line such as `🔧 Bash: flutter test`, never the tool's output |
| a permission prompt | a notice that Claude is waiting for approval |
| Claude working / done | the ghost types / stops typing |

- **Bot:** `@claudecodebot` ("Claude Code bridge bot").
- **One ghost per session:** `@claudecode_<session-id>`, named `Claude · <project folder>`, with the Claude logo
  (`pkg/connector/icons/claude.png`). On start the bridge uploads the logo and gives it to the bot if the bot has no
  avatar.
- **One room per session:** a DM with that ghost. The room name is the first line of the session's first prompt.
- **One login:** for `network.matrix_user`. There is nothing to enter. The API creates the login when the first row
  arrives, and `login` in the bot chat works too.
- **Replies:** text only. Images, edits, redactions and reactions are refused with a notice. The mod submits a
  reply as your own prompt once the session is idle, and the ghost sends a read receipt when it is picked up.
- **Permission prompts can't be answered from Matrix.** Approve them in Claude Code. A reply sent meanwhile waits
  until the session is idle again.
- Replies wait in memory for 24 h (500 at most). A restart of the bridge drops the ones not yet picked up.

## Mod API

Port 29343, every call with `Authorization: Bearer <token>`. The token lives only in the file
`network.api.token_file` (default `/data/api-token`, mode 600), never in the config. Without that file the bridge
runs without the API and logs an error.

| Call | Body / query | Answer |
|---|---|---|
| `POST /api/v1/rows` | `{"rows":[{"session_id","project","title","role","text","ts","id"}]}`, 1–200 rows, `role` one of `user`, `assistant`, `tool`, `notice`, `idle`, `ts` in ms | `{"accepted":n}`; 400 invalid, 503 no login |
| `GET /api/v1/inbox` | `session=<id>` (repeat or comma-separate), `after=<seq>`, `boot=<b>`, `wait=<s>` (≤ 50) | `{"boot","cursor","messages":[{"seq","session_id","text","ts","event_id"}]}` |
| `GET /api/v1/health` | – | `{"ok":true,"logged_in":bool}` |

The mod keeps `boot` and `cursor` and sends them with the next poll. When `boot` differs (the bridge restarted), the
bridge starts again from 0. A row with an `id` is sent once, even if it is posted again.

**Keep the API off the internet.** Publish port 29343 on the server's LAN address only (see the compose snippet). A
Docker network such as `172.x.0.0/16` is usually not routed from other machines, so the mod can't reach the
container's own address. To use it away from home, put it behind a VPN or a reverse proxy with TLS.

## Setup

You need Synapse and Postgres in Docker, and ideally an appservice for double puppeting that your other bridges
already use. The commands assume a compose project with `./data/synapse` and `./data/claudecode`.

1. Put this repository next to your compose file, e.g. `bridges/claudecode/`, and add the service:

   ```yaml
   claudecode-bridge:
     build: ./bridges/claudecode
     image: local/claudecode-bridge:0.1.0
     container_name: claudecode-bridge
     restart: unless-stopped
     volumes:
       - ./data/claudecode:/data
     ports:
       - "<server-LAN-IP>:29343:29343"   # mod API, LAN only
     mem_limit: 128m
     networks: [matrix]                  # the network Synapse and Postgres are in
   ```

2. Build: `docker compose build claudecode-bridge`.
3. Create config, registration, API token and database. Pass `DOUBLE_PUPPET_FROM` to reuse another bridgev2 bridge's
   double-puppet secret and encryption settings:

   ```bash
   MATRIX_USER=@alice:example.com DATA_ROOT=./data \
     DOUBLE_PUPPET_FROM=./data/whatsapp/config.yaml ./bridges/claudecode/setup.sh
   ```

   The script prints no secrets. Its header lists the other settings: Postgres container, Synapse UID, URLs.
   It adds `/data/appservices/claudecode.yaml` to `app_service_config_files` in `homeserver.yaml`. Without
   `DOUBLE_PUPPET_FROM`, set `double_puppet.secrets` in `data/claudecode/config.yaml` yourself, e.g.
   `example.com: as_token:<token of your double-puppet appservice>`. Otherwise your prompts come from a ghost
   instead of from you.
4. Restart Synapse so it loads the registration, then start the bridge:
   `docker restart synapse && docker compose up -d claudecode-bridge`.
5. Check it. The token is read without echo (zsh):

   ```bash
   read -s "T?Claude Code API token: " && curl -s -H "Authorization: Bearer $T" http://<server-LAN-IP>:29343/api/v1/health; unset T
   ```

## The Claude Code mod

Install it from the marketplace:

```
/plugin install claudecode-bridge --marketplace denny99/claude-plugins
```

Set its options:

- **Bridge URL:** `http://<server-LAN-IP>:29343`.
- **API token:** copy it to the clipboard without printing it, then paste it into the option:

  ```bash
  ssh <server> 'docker run --rm -v <data>/claudecode:/d:ro alpine:latest cat /d/api-token' | pbcopy
  ```

The token is kept in Claude Code's secure storage. Each session started after that gets a room. See the
[mod's README](https://github.com/denny99/claude-plugins/tree/main/plugins/claudecode-bridge) for what it mirrors
and what it leaves out.

## Development

```bash
go build -tags goolm ./... && go vet -tags goolm ./... && go test -tags goolm -count=1 ./...
```

`-tags goolm` uses the pure-Go Olm implementation, so you don't need libolm. The Dockerfile builds the same way.
Code comments and the bridge's chat texts are in German, like the Messenger app.
