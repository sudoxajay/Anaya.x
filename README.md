# ANAYA.x — Telegram Music Bot (Go)

A high-concurrency, modular **Telegram Group Voice Chat & Music Downloader Bot** written purely in **Go (Golang)**, using **MongoDB**, **Bot API 9.4/10.x colored inline keyboards & Rich Messages**, **Pure-Go WebRTC Voice Chat (`gotgcall` + `gogram`)**, and the self-hosted **ANAYA Music API** pipeline (`internal/music/service.go`).

## Highlights

- **Pure Go Stack (`CGO_ENABLED=0`)**:
  - Bot Frontend: `github.com/PaulSonOfLars/gotgbot/v2` (colored inline buttons `primary` / `success` / `danger` + Rich Messages via `SendRichMessage`, `SendRichMessageDraft`, `<table bordered striped>`, `<details>`, and embedded `<img src="tg://photo?id=..."/>`)
  - Voice Chat Engine: `github.com/annihilatorrrr/gotgcall` (Pion WebRTC v4 + `ffmpeg`, shared UDP mux)
  - MTProto Assistant: `github.com/amarnathcjd/gogram` with **native pure-Go Pyrogram String Session (v1 & v2)**, Telethon, and Gogram session support (`internal/voice/session.go`)
  - Database: Official MongoDB Go Driver (`go.mongodb.org/mongo-driver/v2`)
- **Dynamic Identity & Icons**:
  - Automatically fetches the bot's Telegram `FirstName` and `@Username` via `GetMe()` on startup (leave `BOT_NAME=` empty in `.env`).
  - Uses monochrome icons by default, with optional Telegram Premium custom emoji support via `PREMIUM_EMOJI_ENABLED=true` and `EMOJI_CONFIG_PATH=assets/emojis.json`.
  - Displays the **`Developer`** and **`Source Code`** buttons with clean music-only Start & Now Playing controls (no Mini App / Room buttons).
- **ANAYA Music API Pipeline (`internal/music/service.go`)**:
  - Uses your self-hosted **ANAYA Music API** (`ANAYA_API_BASE` + optional `ANAYA_API_BACKUP` failover with `ANAYA_API_KEY`).
  - Supports YouTube search/info/playlists, external platform extraction, synced/plain lyrics, TTL metadata & disk caching, in-flight download deduplication, rate-limit (`429`) cooldown tracking, and bounded download concurrency.
- **Full Voice Chat & Bot Features**:
  - `/play`, `/playforce`, `/vplay`, `/vplayforce`, `/cplay`, `/cplayforce`, `/pause`, `/resume`, `/stop`, `/skip`, `/askip`, `/queue <song/url>` (adds to queue), `/clearqueue`, `/shuffle`, `/seek`, `/seekback`, `/loop`, `/autoplay`, `/speed` (`0.5x–2.0x`), `/song`, `/lyrics`, `/search`, `/yt`, `/thumb`, `/tagall`, `/cancel`
  - **Guest Mode**, **Smart Autoplay** (Radio Mix + peer-artist discovery + optional OpenAI-compatible AI curator), **Logger Group** add/remove & PM `/start` cards, **YouTube Video Search** (`sp=EgIQAQ==`) for `/vplay`, **IPv4 HTTP/1.1 polling**, and **`/broadcast` / `/gcast` with inline buttons** (`-btn`, `-user`, `-pin`, reply button auto-copy).

## Prerequisites (Linux VPS)

1. **Go 1.26+**
2. **FFmpeg** installed on `PATH`
3. **MongoDB** running locally or Atlas URI

## Configuration

Copy `.env.example` to `.env` and fill in your values:

```bash
cp .env.example .env
```

Key environment variables:
- `BOT_TOKEN`: Telegram bot token from `@BotFather`
- `API_ID`, `API_HASH`, `ASSISTANT_SESSION`: Telegram MTProto credentials and assistant userbot session for joining Group Voice Chats
- `OWNER_ID`: Numeric Telegram ID of the bot owner
- `OWNER_URL`: Optional URL for the `DEV` button (leave empty to show Developer ID popup on click)
- `SUPPORT_URL`, `UPDATES_URL`, `JOIN_URL`: Links for Start and Help buttons
- `MONGO_URI`, `MONGO_DB`: MongoDB connection string and database name
- `ANAYA_API_BASE`, `ANAYA_API_KEY`, `ANAYA_API_BACKUP`: Base URL, API key, and optional backup failover URL for your self-hosted ANAYA Music API
- `PREMIUM_EMOJI_ENABLED`, `EMOJI_CONFIG_PATH`: Optional Telegram Premium custom emoji icons (`assets/emojis.json`)

## Build & Run

```bash
chmod +x build.sh start.sh
./build.sh
./start.sh
```

> **Note for Android/Termux (`Go 1.23+`):** `./build.sh` automatically adds `-ldflags="-checklinkname=0"` (required by `pion/webrtc` -> `wlynxg/anet` on Android). On Linux VPS, standard `go build ./cmd/bot` works directly without extra flags.

## VPS Deployment

### systemd
1. Copy the project to `/opt/ANAYAMUSIC` and run `./build.sh`.
2. Install the service unit:
   ```bash
   sudo cp anayamusic.service /etc/systemd/system/anayamusic.service
   sudo systemctl daemon-reload
   sudo systemctl enable --now anayamusic
   sudo journalctl -u anayamusic -f
   ```

### PM2
1. Install PM2 once on your VPS (requires Node.js):
   ```bash
   npm install -g pm2
   ```
2. Build and start the bot with PM2:
   ```bash
   chmod +x build.sh start.sh
   ./build.sh
   pm2 start ecosystem.config.cjs
   pm2 save
   ```
3. Enable auto-start on server reboot (run the command `pm2 startup` prints if prompted):
   ```bash
   pm2 startup
   pm2 save
   ```
4. Useful PM2 commands:
   ```bash
   pm2 status
   pm2 logs anaya-music
   # Update & rebuild after git pull:
   git pull origin main && ./build.sh && pm2 restart anaya-music
   ```

## Heroku Deployment

`ANAYA.x` includes `Procfile` (`worker: bot`), `app.json` (`heroku-24` + static FFmpeg & Go buildpacks), `Aptfile` fallback (`ffmpeg`), plus `Dockerfile` and `heroku.yml` for container deployments.

### One-Click Deploy
[![Deploy to Heroku](https://www.herokucdn.com/deploy/button.svg)](https://heroku.com/deploy?template=https://github.com/sudoxajay/Anaya.x)

### Heroku CLI (Buildpacks — Recommended)
```bash
heroku create your-anayax-bot --stack heroku-24
heroku buildpacks:add --index 1 https://github.com/jonathanong/heroku-buildpack-ffmpeg-latest.git
heroku buildpacks:add --index 2 heroku/go
heroku config:set BOT_TOKEN="..." MONGO_URI="mongodb+srv://..." OWNER_ID="..." ANAYA_API_BASE="https://..." ANAYA_API_KEY="..."
git push heroku main
heroku ps:scale worker=1
heroku logs --tail
```

### Heroku CLI (Docker Container Stack)
```bash
heroku create your-anayax-bot --stack container
heroku config:set BOT_TOKEN="..." MONGO_URI="mongodb+srv://..." OWNER_ID="..." ANAYA_API_BASE="https://..." ANAYA_API_KEY="..."
git push heroku main
heroku ps:scale worker=1
```
