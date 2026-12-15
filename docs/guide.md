# Sharing is Caring · Windows guide

[Back to the README](../README.md) · [Router setup](#router-setup) · [Controls](#controls) · [Settings and activity](#settings-and-activity) · [Build and test](#build-and-test)

Download **[Sharing is Caring v1.3.4 for Windows x64](https://github.com/tin0-lin0/SharingIsCaring/releases/download/v1.3.4/SharingIsCaring-v1.3.4-windows-x64.zip)** and extract the ZIP. You only need `SharingIsCaring.exe` to run the app. You can also [build it with Go](#build-and-test).

To check the download, run `Get-FileHash .\SharingIsCaring-v1.3.4-windows-x64.zip -Algorithm SHA256` in PowerShell from the download folder. Compare the hash with the ZIP entry in [SHA256SUMS](https://github.com/tin0-lin0/SharingIsCaring/releases/download/v1.3.4/SHA256SUMS).

## Start sharing

1. Put `SharingIsCaring.exe` in a permanent location you trust. Run it as your normal Windows user.
2. Check the suggested folder. A fresh install suggests your Windows **Downloads** folder. Type **B** and press **Enter** to browse, paste a path, or press **Enter** alone to use the suggestion. Canceling the picker returns to the prompt. Anyone with your link can browse the folder and its subfolders, so pick a smaller folder if you only want to share a few files.
3. Check the selected network. Choose **A** for automatic setup on a router you are authorized to manage, **M** for manual setup or **L** for local preview. You can save the choice for this Windows network.
4. Check the executable path, addresses and profile shown for Windows Firewall. Choose **Y** to create or replace the app's inbound rule with a UAC prompt. Choose **M** here only if you manage Windows Firewall yourself.
5. If your router only supports permanent rules, press **Y** to allow one for this session, **M** for manual setup or **Enter** to cancel. Use **Q** to quit and wait for removal confirmation.
6. Wait for the link. Press **C** to copy it, then send the **complete link** privately. Keep the app and PC awake during transfers. If a friend cannot use IPv6, press **4** on an automatic IPv6 share to request a second link where available.

### Checking the connection

Each link gets a self-signed certificate generated in memory. Expect a browser warning. Before accepting it, verify the certificate's SHA-256 fingerprint against the one shown for that link in the host's terminal over a trusted channel. Bypassing the warning without verification leaves the connection open to impersonation. Some browsers or managed devices may refuse self-signed certificates.

### Local preview

For a local preview, run the commands below from PowerShell in the app folder. Choose an empty directory or one with test files. The link works only on this computer and skips firewall and router setup.

```powershell
New-Item -ItemType Directory -Force .\Demo
.\SharingIsCaring.exe -local -dir .\Demo
```

## Router setup

Automatic setup tries only the selected network's gateways, in the order below. It stops at the first usable temporary mapping. The app asks separately before requesting a permanent rule. It never enables router services or sends a link to a third-party connectivity checker.

| Address family | Automatic attempts | Manual option |
| --- | --- | --- |
| IPv6 | PCP, then UPnP IGD IPv6 firewall control | Allow inbound TCP 38471 to the chosen global IPv6 address. |
| IPv4 | PCP, then NAT-PMP, then UPnP IGD port mapping | Forward external TCP 38471 to the displayed LAN IPv4 address on TCP 38471. Enter the public WAN address when prompted. |

PCP is the successor to NAT-PMP. [RFC 6887 Appendix A](https://www.rfc-editor.org/rfc/rfc6887.html#appendix-A) recommends negotiating PCP first. UPnP discovery queries the gateway directly, then retries by multicast on that interface. Only responses and control URLs matching the chosen gateway address are accepted. Some routers use a different interface address for UPnP and will need manual setup.

The local port stays at TCP 38471. PCP and NAT-PMP can assign a different external port, which the app puts in the link. A temporary lease request asks for ten minutes. The router controls the granted time. The app accepts PCP and NAT-PMP leases up to two hours and UPnP leases up to ten minutes. It renews roughly halfway through the granted time, retries transient failures and requests deletion on normal exit. If the app crashes or the network changes, the router should expire the lease. Check the router if cleanup is uncertain. Pre-existing manual rules are independent of the app.

### When the router only accepts permanent rules

UPnP error 725 means the router responded but requires a rule with no expiry. Only an explicit **Y** requests one. Saved Automatic preferences still require this extra choice each session. When adding IPv4 from the dashboard, **N** skips the extra link.

The app records a random label and the intended addresses under `%LOCALAPPDATA%\SharingIsCaring\networks` before requesting the rule. It checks ownership and the public address every minute. On normal shutdown it checks the label, target PC and TCP port before deleting, then verifies removal. A crash or network change can leave the rule active indefinitely. Run Automatic again on the same Windows network to retry cleanup. If the address has changed or cleanup cannot be confirmed, check TCP 38471 in the router's UPnP rules. Only remove a rule you recognize. Manual setup and local preview skip recovery.

The dashboard shows the time remaining and whether a client has authenticated. A successful mapping alone cannot verify that a friend can connect from the internet. The app periodically checks for a network change and stops an affected share. Loss of the primary route ends the session. If the optional IPv4 route fails, the IPv6 share can continue.

Use `-manual` to bypass router automation once or `-forget` to reset the selected network's saved mode. The app uses a hash of the Windows network and adapter identifiers to separate saved modes, recovery records and locks under `%LOCALAPPDATA%\SharingIsCaring\networks`. Resetting a mode leaves recovery records intact. If Windows cannot identify the network, use manual or local mode.

## Router help

If the automatic methods fail, the app checks the selected network's Windows default gateways for a possible router page. You can also run `SharingIsCaring.exe -manual` and press **H** at address selection to run just this check, without requesting a mapping. Local preview never contacts the router.

The check sends a HEAD request to `/` over HTTPS and HTTP on the standard ports, with a shared two-second timeout. It uses the selected adapter, sends no credentials or share secrets, and follows no redirects. It prefers browser-friendly addresses and HTTPS. If neither protocol responds, the app shows the gateway IPs where available. Some routers use a provider app, a custom port or a separate management address.

| Key after automatic setup fails | Action |
| --- | --- |
| C | Copy the suggested router URL, if a web service responded |
| D | See the individual connection errors |
| R | Retry the automatic methods after saving changes on the router |
| M | Show the exact manual IPv6 or IPv4 rule for your PC |
| Q | Quit without starting the share |

A response does not identify the device, validate its certificate or prove that UPnP is disabled. Confirm the address with your router's label, manufacturer or ISP before signing in. Use the router's admin credentials and a verified HTTPS page or the official app. You never need to enter a router password into Sharing is Caring.

Look up your model in the manufacturer's support guide. Enabling UPnP lets other devices on the LAN request port openings too. If you prefer to keep it disabled, choose **M**. A private or shared WAN IPv4 address can indicate upstream NAT. A rule on the home router alone may be insufficient. Try IPv6 or ask the ISP about a public IPv4 address.

If a public IPv4 link fails inside your home network, try the full link from another connection, such as a phone on mobile data. Some routers cannot route a connection from the LAN back through their own public address. A successful port check alone cannot verify a browser download.

## Controls

| Key | Action |
| --- | --- |
| C | Copy the current private link |
| 4 | On an automatic IPv6 share, request an additional IPv4 link in the background. Press again to copy it. Both links use the same secret. |
| M | Show or hide the phone QR for a network share. Scan it with your phone camera. With two links active, press **4** in this view to switch between IPv4 and IPv6. |
| L | Show or hide recent activity and the settings and log locations |
| P | Pause or resume new downloads. Transfers already running continue. |
| R twice | Replace the secret, revoke sessions and interrupt active transfers |
| Q | Quit. Press twice if downloads are running. |
| Ctrl+C | Stop immediately |

The shortcuts above apply to the live dashboard. During setup, follow the labels beside the keys. The QR contains the complete link, so keep it as private as the link itself. The app generates the code locally. If the terminal is too small, zoom out.

Windows Terminal shows colored checks and keyboard shortcuts from startup. Set `NO_COLOR=1` for monochrome output. Redirected output uses plain text.

The dashboard shows remote addresses, recent browser tabs, download progress and aggregate upload rate. A tab reports its current directory and visibility every 12 seconds. The display may lag if a browser suspends background tabs. Pausing or quitting can affect retries made by download managers.

## Settings and activity

On the first normal launch, the app creates `SharingIsCaring.ini` next to the executable. Close the app before editing it. If the app directory is read-only, check `%LOCALAPPDATA%\SharingIsCaring`. Press **L** on the dashboard to see the actual paths.

```ini
[sharing]
default_folder=

[activity]
activity_log=true
log_ip=false
```

- Leave `default_folder` blank to follow your Windows Downloads location. Upgrades keep existing settings. When you choose a different folder, type **Y** and press **Enter** to suggest it next time, or press **Enter** for this session only. You still choose a folder each time. `-dir` overrides the suggestion for one launch. Redirected input accepts paths and skips browsing and saving.
- `activity_log` saves download events in `SharingIsCaring.activity.log`, one JSON record per line. At 5 MiB the app keeps one previous file with the suffix `.1`. Set this to `false` for in-memory history only. Existing logs remain on disk.
- `log_ip` adds the remote IP address to new records. The default log contains timestamps, relative file paths, a client number, byte counts, range offsets when applicable and status. Client numbers start over when the app restarts. Anyone who can read these files can see the recorded filenames. Keep them private.

**Sent** means the server finished writing and flushing the file, possibly across several ranges for the same client and file version. **Range** records part of a file. **Interrupted** means a response started and did not finish cleanly. Only your friend can confirm the file was saved. The log omits link secrets, cookies and certificate fingerprints. Settings and activity filenames are excluded from the share.

## What is shared

- Browsing is read-only. Each download transfers one file. There is no folder archive generation, file upload or deletion.
- Use an ordinary local NTFS directory. The app excludes dot-prefixed, hidden, system and reparse-point entries and files with multiple hard links. Files it cannot open may be omitted. New files in the selected tree can become visible on refresh.
- HTTPS uses HTTP/1.1 or HTTP/2. The random 256-bit link secret is exchanged for a secure browser session cookie. Keep the full link out of public posts, screenshots and shared terminals. Anyone with it can access the share until rotation or exit. Individual file URLs require the same browser session.
- The server supports single HTTP byte ranges and parallel requests. A compatible browser can resume a transfer while the session is valid. Browser support varies. A new launch or pressing R twice revokes old sessions. There is no automatic cross-session recovery.
- A version tag covers Windows file identity, size and timestamps. A changed tag makes the old URL return HTTP 412. Reload the directory and start a new download. This check is metadata-based and does not hash the file contents.
- During a transfer Windows read sharing allows concurrent readers and normally prevents writing, renaming or deleting that file. This may interfere with game updates. A conflicting writer can cause HTTP 409. The `-no-lock` option allows changes during a transfer and risks inconsistent downloads.
- Closing the program releases its listener and file handles. The firewall rule persists across restarts. The executable path matters, so keep other users from replacing the binary.

## Firewall management

```powershell
.\SharingIsCaring.exe firewall status
.\SharingIsCaring.exe firewall install
.\SharingIsCaring.exe firewall repair
.\SharingIsCaring.exe firewall remove
```

The persistent Windows rule is scoped to the executable path, current profile, selected addresses and TCP port. Automatic setup includes both candidate addresses where available so fallback can work with one UAC approval. Only successful routes retain a listening socket. Setup checks the rule again on startup. A conflicting block rule or managed policy can still prevent access. Test the link from another network with the appropriate address family.

## Build and test

Maintainers can open **Actions → Windows build → Run workflow**. The job verifies dependencies, runs vet and tests, and builds the Windows x64 executable. The workflow artifact stays available for three days. It includes the executable, a matching source ZIP, SHA-256 checksums for both, the [project license](../LICENSE) and third-party notices. Pushes do not trigger the workflow.

Use the Go 1.27 SDK on Windows x64. From the repository root, run the following commands. If Go is missing from the current terminal's PATH, use the first line.

```powershell
$env:Path = "C:\Program Files\Go\bin;" + $env:Path
go test ./...
go vet ./...
go build -trimpath -ldflags="-s -w" -o SharingIsCaring.exe .
```

Tests use temporary directories, an NTFS junction, a sparse file, local HTTPS listeners and simulated gateways on loopback. The Windows network inventory test reads local adapter metadata. No test creates a live router mapping or firewall rule. The included Windows resource embeds the app icon. To regenerate it after editing `web/icon.svg`, use Node and Go.

```powershell
npm install --prefix .local @resvg/resvg-js@2.6.2
node tools/icon.cjs
go run github.com/akavel/rsrc@v0.10.2 -ico app.ico -arch amd64 -o icon_windows_amd64.syso
```

## Reporting a problem

[Open an issue](https://github.com/tin0-lin0/SharingIsCaring/issues) with the app version (`SharingIsCaring.exe -version`), Windows version, setup mode, failed step and error code. Redact addresses, local paths, network names and file names. Never post a share link, QR code, cookie or raw activity log.

## Rebuilding the README animations

Run these commands from the repository root on Windows with Node, FFmpeg, Segoe UI and Consolas installed. The script draws all three animations from fictional data without opening a share.

```powershell
npm install --prefix .local @resvg/resvg-js@2.6.2
node tools/readme-art.cjs
```
