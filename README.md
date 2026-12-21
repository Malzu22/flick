# Flick

Send files and folders of any size between your devices, and to other people, directly and fast.

- **Direct and fast.** Devices on the same Wi‑Fi find each other on their own, and files go straight from one to the other over several connections at once. Nothing passes through a cloud.
- **Hard to break.** If Wi‑Fi drops, a phone locks, or either app is closed mid‑transfer, Flick picks up where it stopped instead of starting over. Every 4 MB piece is checksummed, and a file is only saved once all of it has arrived intact.
- **Folders stay folders.** Structure, empty folders, names in any language and modification dates are kept.
- **Anywhere.** Not on the same network? Send with a one‑time code, like `7-guitar-sunset`. It's end‑to‑end encrypted and uses the open magic‑wormhole network, so the other person can also receive with any magic‑wormhole app.
- **Private.** No account and no sign‑up. Each device has its own key, and direct transfers use TLS 1.3 pinned to that key. Strangers need your approval; your own devices can be set to "Always accept".
- **Also:** send messages and links, send to several devices at once, pause and resume, and on Android use "Share → Flick" from any app.

## Downloads

Get the latest build from [Releases](../../releases/latest).

| Platform | File | How to install |
|---|---|---|
| Windows 10/11 | `Flick.exe` (`Flick-ARM64.exe` for ARM PCs) | Portable, no installer: just run it. On first run click **More info → Run anyway**, then **Allow** in the firewall prompt. |
| Mac (macOS 11+) | `Flick-Mac.zip` | Unzip and drag Flick to Applications. The first time, right‑click it and choose **Open** (or System Settings → Privacy & Security → **Open Anyway**). |
| Android 7+ | `Flick.apk` | Open it on the phone and allow "Install unknown apps" for your browser or Files app. |
| iPhone / iPad (iOS 15+) | `Flick.ipa` | Apple only allows signed apps. Install it with [Sideloadly](https://sideloadly.io) or AltStore using your Apple ID; with a free Apple ID it has to be refreshed every 7 days. With a paid developer account it lasts a year. |

## How it works

All four apps share one engine (`engine/`, written in Go) and one interface (`web/ui/`).

- **Discovery:** UDP multicast and broadcast on port 48555, plus a quick scan of the local network for networks (and iPhones) that block those.
- **Transfer:** HTTPS (TLS 1.3, mutual, fingerprint‑pinned) on TCP port 48555. Files are split into 4 MB chunks that are sent in parallel and CRC‑checked. The receiver records which chunks it has, so any interruption resumes instead of restarting.
- **Codes:** the magic‑wormhole protocol (PAKE + NaCl secretbox), via a bundled copy of [wormhole‑william](https://github.com/psanford/wormhole-william).
- **Shells:** Windows uses an Edge app window; Mac is a small AppKit app around the engine; Android (Kotlin) and iPhone (Swift) embed the engine with gomobile.

## Building

Every push to `main` builds all four apps with GitHub Actions (`.github/workflows/build.yml`) and puts the files on the `dist` branch. Pushing a `v*` tag also creates a Release.

```
go build -o flick ./cmd/flick        # desktop app for this computer
go test ./...
```

Third‑party code in `third_party/` keeps its own licence: wormhole‑william (MIT), coder/websocket (ISC), golang.org/x/crypto (BSD). The Barlow typeface is under the SIL Open Font License.
