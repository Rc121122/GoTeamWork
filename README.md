# GoTeamWork

Share clipboards, images, files and chat with people on the same network.
One person hosts, everyone else joins with a short code, and every byte between
them is encrypted with TLS 1.3.

Built with Go and [Wails](https://wails.io): the Go side does all the work
(networking, security, transfers, clipboard), and the React side only draws the
screen.

## Features

- **Encrypted by default.** The host has a long-lived TLS identity. The join
  code a guest types carries part of the host's certificate fingerprint, so a
  look-alike host on the same Wi-Fi fails the check. See
  [docs/security.md](docs/security.md).
- **Join over the internet.** Answer "Yes" to "Enable tailcat?" on the host
  panel and send the invite. Guests anywhere can join without port forwarding
  or accounts, through a WireGuard tunnel built with
  [tailcat](https://github.com/tailscale/tailcat). The join-code checks still
  apply inside the tunnel.
- **Find hosts automatically.** mDNS (`_goteamwork._tcp`) first, then a quick
  scan of the local subnet for networks that block multicast.
- **Rooms.** Create a room, invite people (they have 30 seconds to accept), or
  ask to join and let the owner approve.
- **Share anything.** Text keeps its formatting, images go as PNG, and files or
  whole folders stream as one tar archive, compressed with zstd on every core.
  Already compressed files (zip, mp4, jpg…) skip the compressor, and receivers
  can start downloading while the sharer is still sending.
- **Clipboard gopher.** Copy something in any app and a gopher pops up by the
  pointer, grabs it and shares it with your room. It shows every time, so
  nothing leaves without you seeing it, and **Undo** takes it back. Items a
  password manager marks as private are never shared; the gopher covers its
  eyes instead. Press `Ctrl+Shift+V` (`⌃⇧V` on a Mac) in any app and the
  gopher brings your room's five newest items: pick one and paste. Settings
  can switch copying to "ask me first" or off.
- **Runs in the background.** Closing the window keeps GoTeamWork running so
  the gopher keeps working; open the app again (or click its Dock icon) to
  bring the window back, and quit from Settings.
- **Always shows what it is waiting for.** Each kind of wait has its own
  motion: a radar while it looks for hosts, an orbit while it reaches the
  tailcat relay, dots while it waits on someone else, a spinner on a button
  that is working, and grey placeholders while lists load. They are plain CSS
  and SVG (about 1.6 KB gzipped) and stop moving when the system asks for
  reduced motion.
- **Keyboard first.** Press `?` anywhere for the full list.

| Keys | Action |
| --- | --- |
| `H` / `J` | Host or join (start screen) |
| `Ctrl/⌘ 1` `2` `3` | Lobby, current room, host panel |
| `Ctrl Shift V` (any app) | Team clipboard: pick an item to paste |
| `Ctrl/⌘ Shift C` | Share your clipboard (in a room) |
| `Ctrl/⌘ O` | Share files |
| `Ctrl/⌘ I` | Invite someone to the room |
| `/` | Write a chat message |
| `Enter` / `Esc` | Accept or decline any prompt |
| `Ctrl/⌘ ,` | Settings |

You can also drop files anywhere on the window to share them.

## Build

Requirements: Go 1.27+, Node 20+, and the
[Wails v2 CLI](https://wails.io/docs/gettingstarted/installation)
(`go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.4`).

Platform libraries:

- **macOS:** Xcode Command Line Tools.
- **Windows:** WebView2 (preinstalled on Windows 11). No C compiler needed.
- **Linux:** `sudo apt install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev libx11-dev`
  and add `-tags webkit2_41` to the commands below.

```bash
git clone https://github.com/Rc121122/GoTeamWork.git
cd GoTeamWork
wails build -clean -skipbindings -trimpath -tags "$(cat build/tailcat-tags.txt)" -ldflags "-s -w -X main.version=v2.0.0"
# the app is in build/bin/
```

`build/tailcat-tags.txt` (copied from tailcat's release build) leaves out the
parts of Tailscale that tailcat does not use. The build works without it; it
is just about 4 MB bigger.

For a LAN-only app without internet sharing, add `nointernet` to the tags.
It is about half the size (about 15 MB instead of 28 MB on Linux), and the
host panel hides the internet option.

`wails dev -skipbindings` runs it with hot reload.

The bindings in `frontend/wailsjs/go/app` are written by hand, hence
`-skipbindings`: when you add a method to `internal/app.App`, add it there
too. (Wails 2.10, which the project used before, cannot load Go 1.27's
standard library at all; 2.17 can.)

On macOS the app is not code-signed yet: right-click → Open the first time.
It no longer asks for Accessibility permission: reading the clipboard and the
pointer position don't need it.

### Tests

```bash
mkdir -p frontend/dist && touch frontend/dist/index.html   # the Go embed needs a file
go vet ./...
go test -race ./...
cd frontend && npm ci && npm run build                      # type-checks, then bundles
```

`internal/app/app_test.go` starts a real host and a real guest over TLS and
checks the whole flow: no code, a code from a different host, chat, sharing a
folder and downloading it, and rejoining without a code.

## How it fits together

```
frontend (React)          renders only; calls Go bindings, listens to Wails events
   │  wailsjs bindings
internal/app              the desktop app: host, session, rooms, files, clipboard
   ├── client ──TLS──▶ httpapi + realtime (WebSocket) ──▶ server (rooms, history)
   ├── secure         TLS identity, pinning, join codes
   ├── transfer       tar + zstd streaming, compression choice
   ├── discovery      mDNS + subnet probe
   └── clipboard, cursor   OS integration
```

[docs/architecture.md](docs/architecture.md) walks through each package and
the reasons behind it.

## The clipboard gopher on each system

| | macOS | Windows | Linux (X11) | Linux (Wayland) |
| --- | --- | --- | --- | --- |
| Share on copy | yes | yes | yes | asks first when it cannot check for private items |
| Spot password-manager items | yes ([nspasteboard.org](http://nspasteboard.org) types) | yes (clipboard history opt-out formats) | yes (`x-kde-passwordManagerHint`) | no, so it asks |
| `Ctrl+Shift+V` anywhere | yes (`⌃⇧V`) | yes | yes | no: use **Team clipboard** in the room |
| Paste files | yes | yes | paths are copied and the folder opens | same |
| Gopher without stealing focus | yes | yes | best effort | best effort |

No special permission is needed: the shortcut uses the system's hotkey
service (not a keyboard monitor) and copying is noticed by watching the
clipboard's change counter. If a future macOS version asks whether
GoTeamWork may "paste from other apps", allow it under System Settings >
Privacy & Security > Paste from Other Apps.

## Network

The host listens on TCP **47821** (or a random free port if that one is busy)
and advertises itself over mDNS. If guests can't find the host, allow the app
through the firewall, or type the address shown on the host panel.

The Nunito font is under the SIL Open Font License
(`frontend/src/assets/fonts/OFL.txt`).

The gopher is an original drawing (`frontend/src/components/Gopher.tsx`) in the
tradition of the Go gopher, which was designed by
[Renée French](https://go.dev/blog/gopher) and is licensed under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).

The loading indicators in `frontend/src/components/Loaders.tsx` are written
from scratch, following ideas from these MIT-licensed projects:
[SpinKit](https://github.com/tobiasahlin/SpinKit),
[loaders.css](https://github.com/ConnorAtherton/loaders.css),
[css-loaders](https://github.com/lukehaas/css-loaders),
[svg-spinners](https://github.com/n3r4zzurr0/svg-spinners),
[SVG-Loaders](https://github.com/SamHerbert/SVG-Loaders),
[ldrs](https://github.com/GriffinJohnston/ldrs),
[react-spinners](https://github.com/davidhu2000/react-spinners) and
[react-loading-skeleton](https://github.com/dvtng/react-loading-skeleton).
