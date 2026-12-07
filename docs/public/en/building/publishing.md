---
title: Publishing and updates
description: Publish on GitHub and itch.io, and let apps update themselves through channels and phased rollouts.
group: Build and release
order: 86
---

## Publish on GitHub

A desktop build writes `install.sh` and `install.ps1` into `dist/releases`, which install from the GitHub repository in `release.github`, or the Git remote `origin`. Upload the release's files:

```sh
gh release create v1.2.0 dist/releases/*.*
```

Users then install or update with one line, which the build prints:

```sh
curl -fsSL https://github.com/me/hello/releases/latest/download/install.sh | sh    # macOS and Linux
```

```powershell
irm https://github.com/me/hello/releases/latest/download/install.ps1 | iex         # Windows
```

The scripts check checksums, then use the disk image, the Linux package manager or the silent Windows installer. `HELLO_VERSION=1.1.0` (your app's name in capitals) picks a release.

## Publish on itch.io

```yaml
itch:
  project: example/my-game
  channels:
    macos_arm64: osx-arm64-beta
```

With `BUTLER_API_KEY` set, build and upload:

```sh
nsgo build -channel none -installers=false -target web,macos_arm64
nsgo publish itch -target web,macos_arm64
```

After the first web upload, set the game type to HTML on itch.io ([Butler](https://itch.io/docs/butler/pushing.html)).

## Updates

`updates` makes the app update itself, in each platform's way:

```yaml
updates:
  key: zE0hx2FZwwHy6X7LbEP3GjTTE3KWfCAp5gsaBysC+vg=  # the public key nsgo keygen prints
  # channel: store                    # direct, store, steam or none; direct by default with a key, none without
  # feed: https://example.com/hello/  # where the appcasts and installers are; by default the latest GitHub release
  # mirrors: [https://proxy.example.com/] # HTTPS URL prefixes tried before the origin, Android, macOS and Linux
  # automatic: false                  # check only when asked; true by default
  # automatic_downloads: true          # Sparkle downloads automatically; false by default, macOS only
  # interval: 6h                      # how long automatic checks leave between them, an hour at least; a day by default
```

1. Run `nsgo keygen`. Commit the public key as `updates.key`; keep the secret one in `NSGO_UPDATES_KEY` where releases build, such as a CI secret.
2. Each direct build signs its installers and writes `appcast-<target>.xml`, a [Sparkle](https://sparkle-project.org) feed. Upload them with the installers.
3. `-release-notes notes.md` adds release notes to the update prompt.

`updates.mirrors` lists HTTPS reverse proxies in priority order for direct Android, macOS and Linux builds. Each entry is a prefix, with its trailing slash, put before the full original URL. Appcasts and same-origin packages try them in order and the original URL last; the updater still verifies the package signature. On macOS Sparkle reads through a loopback relay, so a transfer resumes on the next source only when it supports byte ranges.

| Platform | How it updates |
| --- | --- |
| macOS | Sparkle downloads, verifies and installs the new disk image; the app menu gets Check for Updates… |
| Windows | WinSparkle runs the new installer silently |
| Linux, Android | The app downloads and verifies the package, then installs it with the user's consent |
| iOS | The App Store updates it |
| Web | `updater.Check` offers to reload a new version |

### Release channels and phased rollouts

- `-release-channel beta` offers a release only to users who opted in with `updater.SetChannel(cx, "beta")`. Maintain a `feed` that merges the channels' items.
- `-phased-rollout 24h` reaches a seventh more of users each day; a manual check gets it at once. Windows has no phased rollouts.

### Channels

The channel decides who updates the app. `-channel` overrides `updates.channel`:

| Channel | For | Updates |
| --- | --- | --- |
| `direct` | GitHub, your website, Homebrew and winget | The app updates itself |
| `store` | App stores and Flathub | The store does ([store packages](stores.md)) |
| `steam` | Steam | Steam does ([depots](stores.md#steam-depots)) |
| `none` | Linux distributions and repackagers | Nothing |

Never upload a direct build to a store. Direct releases also write a Homebrew cask and a winget manifest into `dist/releases`. An app installed by a store, Flatpak or TestFlight leaves updates to it.

### Checking from the app

- `updater.Check(cx)` checks now, as the menu item does; `updater.CheckInBackground(cx)` speaks only when there is something new; `updater.CheckDaily(cx)` at most once a day.
- `updater.Status(cx)` follows the state, including download progress on Linux and Android.
- `updater.SetAutomaticChecks` and `updater.SetChannel` keep the user's choices.
- `updater.CapabilityOf(cx)` says how this copy updates, without a network request.

Development builds never update.
