# gotalkd

A drop-in `talkd`/`ntalkd` written in Go, wire-compatible with the BSD `talk(1)`
client that ships at `/usr/bin/talk` on macOS (and with GNU inetutils `gtalk`).

It implements the **ntalk** control protocol (version 1, UDP port 518) exactly as
defined in `<protocols/talkd.h>`, so the stock `talk` client talks to it without
any changes.

## What it does (and doesn't)

`talkd` is only a **rendezvous service**. It keeps a short-lived table of
invitations and rings the callee's terminal. The actual two-way chat is a direct
TCP connection between the two `talk` clients — the daemon is out of the loop once
the parties find each other. So gotalkd handles exactly four UDP requests:

| Request        | Meaning                                                        |
|----------------|----------------------------------------------------------------|
| `LEAVE_INVITE` | "I'm waiting to talk to X" — store my talk-socket address      |
| `LOOK_UP`      | "Is X waiting to talk to me?" — return their talk-socket addr  |
| `ANNOUNCE`     | "Ring X's terminal" — write the invite banner to their tty     |
| `DELETE`       | Drop an invitation                                             |

### The handshake (why you need it on *both* machines)

When **A** runs `talk B@hostB`:

1. `A` → **hostA's** daemon: `LEAVE_INVITE` (registers A's TCP talk socket).
2. `A` → **hostB's** daemon: `ANNOUNCE` (rings B's terminal).

When **B** runs `talk A@hostA`:

3. `B` → **hostA's** daemon: `LOOK_UP` → finds A's invite → gets A's talk socket.
4. `B` connects to A over TCP. Chat begins.

Both laptops contact both daemons, so **run gotalkd on both machines.**

## Build

```sh
make build        # produces ./gotalkd and ./talktest
make test         # unit + UDP integration tests (no root needed)
```

Requires Go 1.24+. The macOS user lookup uses cgo against `<utmpx.h>` (a C
toolchain is already present via the Command Line Tools).

## Run

Port 518 is privileged, so the daemon needs root:

```sh
sudo ./gotalkd                 # listen on 0.0.0.0:518
sudo ./gotalkd -debug          # also hex-dump every datagram
sudo ./gotalkd -port 1518      # unprivileged port, for testing
```

Run it on **both** laptops. macOS ships Apple's own `ntalkd` but it's disabled
(`/System/Library/LaunchDaemons/ntalk.plist` has `Disabled=true`), so port 518 is
free. Leave it disabled — if you ever `launchctl load` it, it will fight gotalkd
for the port.

### Use it

On laptop A (user `alice`):

```sh
talk bob@laptopB        # or  talk bob@192.168.1.42
```

A banner rings on laptop B. Bob responds with the line the banner prints:

```sh
talk alice@laptopA      # or  talk alice@192.168.1.41
```

…and you're connected.

## Single-machine smoke test (no second laptop, no root)

`talktest` speaks the raw protocol so you can exercise the daemon directly:

```sh
./gotalkd -port 1518 -debug &

./talktest -p 1518 -l alice -r bob leave     # leave an invite
./talktest -p 1518 -l bob   -r alice look    # -> SUCCESS + alice's addr
./talktest -p 1518 -r "$USER" announce       # ring your own terminal!
```

The `announce` call writes a real talk banner to your most-recently-used Terminal
window. Add `-tty ttys003` to target a specific one (`who` lists them).

You can also do a full self-chat with the real client across two Terminal tabs:

```sh
# tab 1
talk "$USER"@localhost
# tab 2 (after the banner rings)
talk "$USER"@localhost
```

## Troubleshooting

- **`talk` says "Checking for invitation…" forever / connection refused after the
  callee answers.** The talk client advertises whatever address your hostname
  resolves to. If your hostname maps to `127.0.0.1`, the other laptop can't reach
  it. Check with:
  ```sh
  python3 -c 'import socket; print(socket.gethostbyname(socket.gethostname()))'
  ```
  It should print your LAN IP, not `127.0.0.1`. Using `talk user@<LAN-ip>` and
  making sure both hostnames resolve to LAN addresses avoids this.

- **No banner appears (`PERMISSION_DENIED`).** The target tty has messages turned
  off. Run `mesg y` in that terminal (gotalkd honors `mesg n`, exactly like the
  real daemon, when no specific tty is requested).

- **Nothing arrives at all.** macOS's application firewall may be blocking
  incoming UDP. Allow incoming connections for `gotalkd` (and `/usr/bin/talk`) in
  System Settings → Network → Firewall, or temporarily disable it on the LAN.

- **`listen ...: address already in use`.** Apple's `ntalkd` got enabled. Disable
  it: `sudo launchctl bootout system/com.apple.ntalkd` (ignore "not found").

## Compatibility notes

- Wire structs match `<protocols/talkd.h>` on 64-bit macOS: `CTL_MSG` = 84 bytes,
  `CTL_RESPONSE` = 24 bytes, `osockaddr.sa_family` is a 2-byte field (the old
  4.3BSD layout, *not* the modern `sin_len`-prefixed sockaddr).
- The `LOOK_UP` response byte-swaps the address family and passes the port/IP
  through untouched, reproducing reference talkd's `htons(stored.sa_family)`
  behavior on little-endian hosts.
- Login names are handled as fixed 12-byte (`NAME_SIZE`) fields with no assumption
  of a trailing NUL, so exactly-12-character usernames work correctly.
- Invitations expire after `MAX_LIFE` (60s); the client refreshes them every
  `RING_WAIT` (30s).

## Files

| File              | Purpose                                              |
|-------------------|------------------------------------------------------|
| `main.go`         | Flags, UDP listen loop, packet logging               |
| `protocol.go`     | Wire encode/decode, request dispatch (`process`)     |
| `table.go`        | Invitation table (find/insert/delete/expire)         |
| `announce.go`     | Terminal ring: do_announce, banner rendering         |
| `user_darwin.go`  | utmpx user/tty lookup via cgo (macOS)                |
| `user_other.go`   | `who`-based fallback (non-macOS)                     |
| `cmd/talktest`    | Minimal protocol client for testing/debugging        |
