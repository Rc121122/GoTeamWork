# Security design

GoTeamWork runs on networks you don't control: a café, a school, a shared
office. The goal is that someone else on the same Wi-Fi can neither read what
you share nor pretend to be the host, without asking users to deal with
certificates or accounts.

## Threat model

| Attacker | Can they… | Defence |
| --- | --- | --- |
| Passive listener on the LAN | read chats, clipboards, files? | TLS 1.3 on every connection |
| Fake host advertising the same name over mDNS | trick a guest into joining? | the join code pins the real host's certificate |
| Active man-in-the-middle | swap certificates? | same pin; the handshake fails before any data is sent |
| Stranger who finds the host | join without being invited? | needs the 30-bit secret in the join code; after 10 wrong tries in a minute the gate locks |
| Guest in another room | read your room or download its files? | every request is checked against room membership on the host |
| Malicious archive | write outside the downloads folder? | the tar reader rejects absolute paths and `..`, skips symlinks and strips setuid/exec bits |

Out of scope: a compromised host computer (the host sees everything by
design). Attackers outside the LAN can only reach the host when internet
sharing is on; see below.

## The pieces

### 1. Host identity

On first run the host creates an ECDSA P-256 key and a self-signed
certificate in its config folder (`host-key.pem` is `0600`). The certificate
is renewed before it expires, but the key stays the same, so the host's
**fingerprint** (SHA-256 of the public key, the SPKI) never changes. That is
what guests remember.

Code: `internal/secure/identity.go`.

### 2. The join code

```
7K3M-Q9XA-2B8F-R4TD
└──── 50 bits ────┘└ 30 bits ┘
 fingerprint prefix   secret
```

16 Crockford base32 characters (no I, L, O or U, so it reads well aloud;
typing `O` or `l` still works). The first 50 bits are a prefix of the host's
fingerprint, the last 30 bits are a random secret. The secret survives restarts, so a code you
handed out keeps working, until the host presses "New code" on the host panel.

When a guest connects, the TLS handshake checks that the host's public key
hash starts with those 50 bits (`secure.PrefixPin`). A fake host would need a
key whose hash matches a 50-bit prefix: about 2^50 key generations, far beyond
what a laptop on the same network can do during a meeting. Only then is the
secret sent, inside the encrypted channel, to `POST /api/session`.

After the first join, the guest stores the full fingerprint in
`known-hosts.json` and pins all 256 bits from then on (`secure.ExactPin`).

Code: `internal/secure/joincode.go`, `internal/secure/pin.go`,
`internal/app/session.go`.

### 3. Guessing the secret

30 bits is about a billion codes. The gate allows 10 wrong codes per minute
for the whole host, then refuses everything for the rest of that minute.
Brute force would take, on average, about a hundred years
(half of 2^30 guesses at 10 per minute).

Known trade-off: because the limit is per host, not per address, someone on
the LAN could keep the gate locked and stop new people joining (people who
are already in stay connected). The host can see this as repeated
"too many wrong codes" messages. A per-address limit was not used because
addresses on a LAN are easy to change.

### 4. Sessions and permissions

A successful join returns a session token (HS256, signed with a random secret
created when the host starts, valid 24 hours, algorithm pinned so `none` or
RS/HS confusion can't be used). Restarting the host invalidates every token.
Guests rejoin without typing the code again: the host keeps its key and its
join secret (`join-secret`, `0600`, next to the key) until someone presses
"New code", and the guest finds a host that moved to another port by asking
for its key and matching it against the ones it already trusts.

Every API route reads the user from the token, never from the request body.
Room membership is checked on each read, post, upload and download. Only the
user who posted a `Files` entry can upload its content. Shared file entries
carry names and sizes, never the sender's local paths.

Code: `internal/auth`, `internal/httpapi`, `internal/server`.

## Sharing what you copy

With "Share automatically" on, copying in another app shares the item with
your current room. Three things keep that from leaking what you did not mean
to share:

1. **Private items are skipped.** Password managers and similar tools mark
   what they put on the clipboard. On macOS they add pasteboard types such as
   `org.nspasteboard.ConcealedType` and `TransientType`
   ([nspasteboard.org](http://nspasteboard.org)); on Windows they add
   `ExcludeClipboardContentFromMonitorProcessing` or set
   `CanIncludeInClipboardHistory` to 0, which Windows' own clipboard history
   honours; on X11, KeePassXC and others offer `x-kde-passwordManagerHint`.
   GoTeamWork checks these before reading the content and never shares a
   marked item. Where it cannot check (Wayland, or no display), it asks
   before every share instead.
2. **You always see it.** The gopher appears for every share and offers Undo.
   Undo, or **Remove** on the item in the room, deletes the content from the
   host and shows the item as removed to everyone. Someone who already pasted
   or downloaded it keeps their copy.
3. **Only copies elsewhere count.** Copies made inside GoTeamWork, and items
   GoTeamWork itself put on the clipboard (from the team clipboard), are not
   shared again.

## Sharing over the internet

When the host answers "Yes" to "Enable tailcat?", it also accepts guests
through tailcat (`internal/remote`), a WireGuard tunnel from Tailscale's open
source code that needs no Tailscale account.

```
guest ──WireGuard──▶ (DERP relay, or direct UDP after NAT traversal) ──▶ host
        └── TLS 1.3, pinned by the join code ──────────────────────────┘
```

- **The invite** is `tc…#JOIN-CODE`: the tailcat address, then the join code.
  The address holds the host's WireGuard public key and a pre-shared key, so
  it works like a password for the tunnel. The join code then does what it
  does on the LAN: pins the host's TLS key and lets the guest in. Someone with
  only the address reaches the TLS port and is refused without the code.
- **Two layers.** WireGuard encrypts the tunnel; TLS 1.3 runs inside it. If
  the tunnel or the relay were compromised, the TLS pin would still stop an
  impostor.
- **The relay.** The first contact goes through a DERP relay. By default
  that is one of Tailscale's free, rate-limited relays for tailcat, picked
  from the list at tailcat.dev; the relay sees which IP addresses talk and
  how much, never the content. When
  both routers allow it, traffic then moves to a direct UDP path.
- **Keys are kept** in `tailcat-key.json` (`0600`) next to the TLS key, so
  the invite survives restarts. "Make a new invite" deletes them; guests who
  joined over the internet then need the new invite.
- **Off by default.** Nothing is sent to a relay until the host turns the
  option on. LAN-only builds (`-tags nointernet`) do not contain the code.

Further reading:

- Tailcat: https://github.com/tailscale/tailcat
- How NAT traversal works (Tailscale blog):
  https://tailscale.com/blog/how-nat-traversal-works
- DERP relays: https://tailscale.com/kb/1232/derp-servers
- WireGuard whitepaper: https://www.wireguard.com/papers/wireguard.pdf

## Pairing options

**Option A is the chosen design.** B and C were considered; they would reuse
the same TLS identity and pinning code, so only the pairing step would change.

**A. TLS + join code with a fingerprint prefix (chosen, built).**
The guest types 16 characters once. Strong against fake hosts, no extra
library. Downside: 16 characters is long to read across a room.

**B. Short numeric code with a PAKE (SPAKE2 or CPace).**
Like Magic Wormhole or AirDrop-style pairing: a 6-digit code, and a
password-authenticated key exchange proves both sides know it without ever
sending it. Each wrong guess costs the attacker one online attempt, so 6
digits is enough. Downside: about 300 lines of crypto glue on top of TLS, and
the PAKE libraries in Go are less battle-tested than `crypto/tls`.

**C. Trust on first use (TOFU).**
No code at all for the first connection; the guest remembers the fingerprint
and warns if it ever changes, like SSH. Easiest to use, but the very first
connection can be intercepted, which is exactly when the attacker is most
likely to try on a public network.

### Further reading

- TLS 1.3, RFC 8446: https://www.rfc-editor.org/rfc/rfc8446
- Public key pinning, OWASP: https://owasp.org/www-community/controls/Certificate_and_Public_Key_Pinning
- Syncthing device IDs (the same "fingerprint as identity" idea):
  https://docs.syncthing.net/dev/device-ids.html
- SPAKE2, RFC 9382: https://www.rfc-editor.org/rfc/rfc9382
- CPace (CFRG draft): https://datatracker.ietf.org/doc/draft-irtf-cfrg-cpace/
- Magic Wormhole, a PAKE-based file transfer tool:
  https://magic-wormhole.readthedocs.io/
- Crockford base32: https://www.crockford.com/base32.html
- Go `crypto/tls` `VerifyConnection` (how the pin is checked):
  https://pkg.go.dev/crypto/tls#Config
