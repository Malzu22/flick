# Flick

Send files and folders of any size between your devices, and to other people, directly and fast.

- **Direct and fast.** Devices on the same Wi‑Fi find each other on their own, and files go straight from one to the other over several connections at once. Nothing passes through a cloud.
- **Hard to break.** If Wi‑Fi drops, a phone locks, or either app is closed mid‑transfer, Flick picks up where it stopped instead of starting over. Every 4 MB piece is checksummed, and a file is only saved once all of it has arrived intact.
- **Folders stay folders.** Structure, empty folders, names in any language and modification dates are kept.
- **Anywhere.** Not on the same network? Send with a one‑time code, like `7-guitar-sunset`. It's end‑to‑end encrypted and uses the open magic‑wormhole network, so the other person can also receive with any magic‑wormhole app.
- **Private.** No account and no sign‑up. Each device has its own key, and direct transfers use TLS 1.3 pinned to that key. Strangers need your approval; your own devices can be set to "Always accept".
- **Also:** send messages and links, send to several devices at once, pause and resume, and on Android use "Share → Flick" from any app.

## Downloads

Click a file to download the latest version.

| Platform | File | How to install |
|---|---|---|
| Windows 10/11 | [`Flick.exe`](https://github.com/Malzu22/flick/raw/dist/Flick.exe) ([`Flick-ARM64.exe`](https://github.com/Malzu22/flick/raw/dist/Flick-ARM64.exe) for ARM PCs) | Portable, no installer: put it in any folder or on a USB drive and run it. On first run click **More info → Run anyway**, then **Allow** in the firewall prompt. |
| Mac (macOS 11+) | [`Flick-Mac.zip`](https://github.com/Malzu22/flick/raw/dist/Flick-Mac.zip) | Unzip and drag Flick to Applications. The first time, right‑click it and choose **Open** (or System Settings → Privacy & Security → **Open Anyway**). |
| Android 7+ | [`Flick.apk`](https://github.com/Malzu22/flick/raw/dist/Flick.apk) | Open it on the phone and allow "Install unknown apps" for your browser or Files app. |
| iPhone / iPad (iOS 15+) | [`Flick.ipa`](https://github.com/Malzu22/flick/raw/dist/Flick.ipa) | Apple only allows signed apps. Install it with [Sideloadly](https://sideloadly.io) or AltStore using your Apple ID; with a free Apple ID it has to be refreshed every 7 days. With a paid developer account it lasts a year. |

### Portable on Windows

Flick keeps everything it needs in a `Flick Data` folder next to `Flick.exe`. Move or copy the folder and your settings and trusted devices come along; Flick writes nothing to AppData or the registry.

- Each PC gets its own name and identity inside `Flick Data`, so the same folder can run on several PCs at once and they can send to each other. Other devices approve each PC once.
- Received files go to `Downloads\Flick` on the PC you're using. In Settings you can pick a folder on the drive instead; it keeps working when the drive letter changes.
- If the folder is read-only, Flick uses AppData and says so in Settings.
- `Flick Data` holds the device's private key. If you lose the drive, remove it from the trusted devices on your other devices.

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
