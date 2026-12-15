![Sharing is Caring — two PCs passing a 40 GB file across a pixel-art lake](docs/direct.gif)

[![Windows x64](docs/badges/windows.svg)](docs/guide.md) [![Go 1.27](docs/badges/go.svg)](docs/guide.md#build-and-test) [![Single EXE](docs/badges/exe.svg)](docs/guide.md#start-sharing) [![HTTPS](docs/badges/https.svg)](#why-the-browser-warning) [![Resumable](docs/badges/resume.svg)](docs/guide.md#what-is-shared)

# I just wanted to send my friends a 40 GB file.

Let’s call it `DefinitelyPhotos.iso`.

The server I’d linked them to was crawling. I already had the file, so I let them download it straight from my PC. **It flew.**

Why pay to park 40 GB on somebody else’s computer? I’d rather keep it between friends and skip the ads disguised as **Download** buttons.

That’s why I built **Sharing is Caring**. It’s peer-to-peer file sharing over HTTPS, straight from your Windows PC to your friend’s browser. No cloud account, storage quota or relay.

**[Download for Windows x64 · v1.3.4 (ZIP)](https://github.com/tin0-lin0/SharingIsCaring/releases/download/v1.3.4/SharingIsCaring-v1.3.4-windows-x64.zip)** · [Windows guide](docs/guide.md) · [Build from source](docs/guide.md#build-and-test)

## Send the file

1. Extract the ZIP and run `SharingIsCaring.exe`. Type **B** and press **Enter** to browse, or paste a folder path. **Friends can see the whole folder and its subfolders.** Sharing one file? Give it its own folder.
2. Press **A** for automatic setup. Review the firewall prompts and keep the app open.
3. Press **C** to copy the full link and send it in a private chat. Your friend opens it in a browser and clicks **Download**. Expect [a certificate warning](#why-the-browser-warning) first.

![Example of router checks succeeding via UPnP, sharing a link, seeing the browser warning and downloading the file](docs/walkthrough.gif)

**M** shows a phone QR code. **L** opens [download history](docs/guide.md#settings-and-activity). The link works only while the app is running. Restarted it? Send a fresh link.

## The annoying bit is your router

Home firewalls usually block connections from outside. With IPv4, NAT often puts every device in your house behind one public address. Which one gets the download request?

**Automatic** asks your router to let your friend reach your PC. It tries IPv6 first, then IPv4, using PCP, NAT-PMP or UPnP.

Temporary access comes first. If your router requires a permanent rule, the app asks you. **Q** requests removal and checks that it worked. After a crash, run Automatic again on the same network to retry cleanup.

<details>
<summary>How does IPv4 port forwarding work? Watch the router in action.</summary>

![A home router blocks a request, maps TCP port 38471 to your PC, forwards the download request and removes the rule when you quit.](docs/mapping.gif)

In this example, the router sends incoming connections on TCP port 38471 to your PC. Other devices on your Wi-Fi keep using the same public IP.

</details>

[Manual setup and help with carrier-grade NAT →](docs/guide.md#router-help)

## Can I fork it?

Go for it. Personal and business use are both fine. **Just don’t sell it.** That goes for forks too. No paid transfers, ads in the app or ad-filled download pages.

If you share a build, share the matching source under the [same license](LICENSE). Public forks need public source. Private changes can stay private.

© 2026 [tin0-lin0](https://github.com/tin0-lin0) · [Source-available license](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.txt)

## Q&A

### Is this a torrent client?

No. BitTorrent peers can share pieces in a swarm, even [without a tracker](https://www.bittorrent.org/beps/bep_0005.html). Here your friend downloads straight from your PC. All they need is a browser.

### How fast is it?

We both had fast internet. So why was that 40 GB download so damn slow? Maybe the file host was overloaded, maybe it capped downloads, maybe the route to it was lousy. Going direct took the host out of the equation.

Your upload, their download, both PCs and the route between you set the pace. The app sets no speed or file-size limit.

### Why the browser warning?

The app signs its own [certificate](docs/guide.md#checking-the-connection). HTTPS encrypts the transfer, but your friend’s browser can’t verify it’s you.

Just asked a friend for a file on Discord? Check that the link came from them in the same chat. If it came out of the blue, ask first.

<details>
<summary>What does the warning look like?</summary>

![Microsoft Edge showing “Your connection isn't private” with Advanced and Go back buttons](docs/certificate-warning.png)

This is Microsoft Edge in a local test. Your friend will see a different address, and the wording varies by browser. [How to check the connection](docs/guide.md#checking-the-connection)

</details>

### Who can see what I’m sharing?

Even with the warning, HTTPS encrypts the transfer between your PC and your friend’s browser. Someone just listening in can’t read the filenames or contents.

**Anyone with the full link or QR code can access the share.** Send it in a private chat. Keep it out of public posts and screenshots.

### Could someone guess my link?

Every time you start the app, it generates a fresh 256-bit secret. That’s the bit after `#` in the link. Even at a billion guesses a second, the odds of guessing it in a few hours are practically zero.

Posted it in the wrong chat? Press **R twice** to kick everyone out, stop active transfers and get a new link. Friends keep what they’ve already downloaded.

The link has no timer. I built this for a few hours of sharing at a time. When your friend says “got it”, press **Q** and call it a day.
