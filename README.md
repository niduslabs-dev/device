<div align="center">

  <img src="docs/icon.png" width="128" alt="Device icon" />

  <h1>Device</h1>

  <p><b>Let your coding agent use an app on the iOS Simulator or the Android emulator.</b></p>

  <p>
    One small command-line tool. It reads the screen as text, taps, types and scrolls,<br/>
    and keeps agents from stepping on each other: one device, one agent at a time.
  </p>

<p>
  <a href="https://niduslabs.dev/device"><img src="https://img.shields.io/badge/website-niduslabs.dev%2Fdevice-4F7A4A" alt="Website" /></a>
  <a href="https://github.com/niduslabs-dev/device/releases/latest"><img src="https://img.shields.io/github/v/release/niduslabs-dev/device?label=latest&color=4F7A4A" alt="Latest release" /></a>
  <a href="https://github.com/niduslabs-dev/device/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/niduslabs-dev/device/ci.yml?branch=main&label=CI&color=4F7A4A" alt="CI" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/niduslabs-dev/device?color=4F7A4A" alt="License: GPL-3.0" /></a>
  <img src="https://img.shields.io/badge/platforms-macOS%20%C2%B7%20Linux-4F7A4A" alt="Platforms: macOS and Linux" />
</p>

  <p>
    <a href="#install"><b>Install</b></a>
    &nbsp;·&nbsp;
    <a href="#quickstart"><b>Quickstart</b></a>
    &nbsp;·&nbsp;
    <a href="#commands"><b>Commands</b></a>
    &nbsp;·&nbsp;
    <a href="#faq"><b>FAQ</b></a>
  </p>

  <img src="docs/img/session.svg" width="760" alt="A terminal session. device use ios reserves the simulator and prints a short id. open prints the Settings screen, one element per line. tap with --expect opens Home Screen & App Library. A tap on a switch prints only what changed, a second tap puts it back, and done releases the simulator." />

  <p><i>A real session on the iPhone simulator. Each action prints what it changed.</i></p>

</div>

---

## Install

With Homebrew, on macOS or Linux:

```sh
brew install niduslabs-dev/tap/device
```

Or with the install script, which verifies the download and puts the latest release in `~/.local/bin`. Set `DEVICE_INSTALL_DIR` for another folder.

```sh
curl -fsSL https://niduslabs.dev/device/install | sh
```

Or by hand: download `device_<version>_<os>_<arch>.tar.gz` for your machine (`darwin` or `linux`, `arm64` or `amd64`) from the [latest release](https://github.com/niduslabs-dev/device/releases/latest), check it against `checksums.txt`, and put the `device` inside it on your PATH. The macOS binaries are signed with a Developer ID and notarized.

Check it with `device --version`. See [Update](#update) to keep it current.

## Quickstart

Boot a simulator or emulator, then:

```sh
id=$(device use ios --as "my agent")    # reserve the device, get a session id
device $id open com.apple.Preferences   # open an app, print its screen
device $id tap e7 --expect About        # tap a ref, wait for the next screen
device $id done                         # release the device
```

- `use android --as <name>` does the same for the emulator.
- Every element on screen has a ref like `e7`. Tap, type and scroll by ref.
- `--expect <label>` waits until that label shows up, so the next call starts on the new screen.
- The id is the session. It works from any shell or folder.

## Why it exists

Agents that share one simulator step on each other. One taps while another types, an app gets relaunched mid-test, and nobody knows why the screen changed.

Device reserves a device for one workflow and tells everyone else who has it, how long, and when they last acted.

<div align="center">
  <img src="docs/img/busy.svg" width="760" alt="A second device use ios is refused with exit code 3. The message names the session that holds the simulator, how long it has held it and when it last acted. Plain device lists who has what." />
</div>

- The second agent gets exit code 3 and can wait, pick another device or stop.
- A session that goes quiet for 10 minutes expires, so a crashed agent doesn't hold a device forever.

## What you get

- **The screen as text:** one element per line with a ref, a role and a label.
- **Only what changed:** after an action on the same screen, a short diff, not the whole screen again.
- **Waits built in:** `tap --expect` and `wait` return when the screen is ready, with no sleeps.
- **Honest taps:** a tap that something covers sends nothing and says what is on top.
- **Typed errors:** `--json` gives every element with its frame, and errors come with a code.
- **Also:** screenshots, screen recordings, app logs, CPU and memory, installing builds, and React Native component state.
- **Small:** one binary, about 3.4 MiB. No server, no daemon, no config file.

## Commands

`<id>` is the session id that `device use` printed.

| Command | What it does |
| --- | --- |
| `device` | Show who has what |
| `device use ios\|android --as <name>` | Reserve a device and print a session id |
| `device <id> open <app or link>` | Open an app or a link and print its screen |
| `device <id> relaunch [app]` | Stop and start the app again |
| `device <id> tap <ref> [--expect <label>]` | Tap once, optionally wait for a label |
| `device <id> type <ref> <text>` | Replace a field's text |
| `device <id> hold <ref>` | Long press |
| `device <id> scroll up\|down` | Scroll the screen |
| `device <id> swipe left\|right [<ref>]` | Swipe across a ref or the screen |
| `device <id> back` | Go back |
| `device <id> hide-keyboard` | Close the keyboard |
| `device <id> wait <label> [--timeout <seconds>]` | Wait for a label, up to 60 s |
| `device <id> see` | Print the whole screen again |
| `device <id> shot [path]` | Save a PNG |
| `device <id> record start`, `record stop [path]` | Record the screen to an mp4 |
| `device <id> install <path>` | Install a `.app` or an `.apk` |
| `device <id> logs [--last <duration>]` | The app's recent log lines |
| `device <id> perf` | The app's CPU and memory |
| `device <id> react [filter]` | A React Native dev build's components, props and state |
| `device <id> done` | Release the device |
| `device update [version]` | Install the latest release, or that version |
| `device --version` | Print the version |

<details>
<summary><b>What each command does, exactly</b></summary>

<br/>

- `device` shows who has what.
- `device use ios|android --as <name>` reserves the device and prints a short id once it's ready. If several are running, it lists them: pass `ios:<udid>` or `android:<serial>`. Exits with code 3 if the device is taken, and says by whom, for how long and when they last acted.
- `device <id> open <app>` takes a bundle id or package name, or a link with a scheme, such as `myapp://settings`. On iOS a link opens in the one installed app that declares its scheme, and `http` links in Safari.
- `open` and `relaunch` print the screen once the app's own UI is up: not the home screen, a splash or a loading screen with nothing to tap. An app that was just started has to hold still first, for 3 seconds on iOS and 0.6 on Android, because a dev build can show a server picker before the app. After 15 seconds what's there is printed, with a line saying the app may still be loading.
- `device <id> tap <ref> [--expect <label>]` taps once. With `--expect` it waits for that exact label, which must not be on screen yet. If another control or the keyboard covers the ref, it taps a clear part of the ref or sends nothing and says what is on top.
- `device <id> type <ref> <text>` replaces a field's text. A ref that is a button inside a field, such as iOS's "Clear text", sends nothing. Put `--` before text that starts with `--`.
- `device <id> hold <ref>` long-presses, with the same covering check as `tap`.
- `device <id> swipe left|right [<ref>]` swipes across the ref, or across the middle of the screen.
- `device <id> hide-keyboard` closes the software keyboard and prints the screen. It doesn't press Return or go back. On iOS it first closes the field's edit menu (Paste, AutoFill) if that is open, with a tap in the field. With no keyboard up it says so and sends nothing. On iOS the keyboard stays away until the field loses focus or the next `type`; on Android it is a Back that the keyboard takes for itself.
- `device <id> install <path>` installs a `.app` built for the simulator, or an `.apk`. An app that is already there is replaced and keeps its data. A build that doesn't fit, or an APK signed with another key, is refused with the reason. It never uninstalls anything.
- `device <id> relaunch [app]` stops and starts the app opened in this session, or the one named, and prints the screen.
- `device <id> wait <label> [--timeout <seconds>]` waits for that exact label to be on screen and prints the screen. Default 10 s, at most 60. On a timeout it exits non-zero and prints the last screen. It sends no input.
- `device <id> see` reads the screen again and prints all of it.
- `device <id> shot [path]` saves a PNG and prints its path. Without a path it goes in the temp folder.
- `device <id> record start` records the screen and prints where the video will be. `device <id> record stop [path]` ends it and prints the mp4's path. `done` and idle expiry finish a running recording at the printed path. If the session's process is killed, the recorder stops by itself and the video is still saved at the printed path.
- `device <id> logs [--last <duration>]` prints what the opened app logged in the last minute, or in `30s` to `1h`. At most the newest 200 lines. On iOS, lines from Apple's frameworks are left out.
- `device <id> perf` prints the opened app's CPU over one second and its memory. On Android it adds frames drawn and how many were janky since the app started or the last `perf`. The simulator doesn't report frames.
- `device <id> react [filter]` prints the opened app's mounted React components with their props and state hooks, read through Metro. It needs a React Native dev build loaded from Metro on port 8081, or `--port <n>`. Without a filter it prints the tree, without `View` and `Text`; with one, the components with that in their name, in longer lines. At most 300 components. It only reads. Values under names like token, secret, password, authorization or cookie, and long opaque strings, print as `[redacted]`.
- `device <id> done` releases the device.

</details>

### Update

- `device update` installs the latest release. `device update 0.1.0` installs that version.
- A copy installed with Homebrew is left alone: run `brew upgrade device`.
- It verifies the checksum and runs the new binary before replacing the old one. Sessions that are open keep running on their old version until `done`.
- It never updates by itself. Plain `device` mentions a newer release, checking at most once a day.

## Reading the screen

- A screen is printed one element per line: `e3  button  "Account"`. A text field's contents and a toggle's state follow as `= "..."`. A tab is a `tab`.
- The chosen one of several, such as the open tab, a checkmarked row or a picked chip, ends in `selected`: `e5  button  "App Library Only"  selected`. A toggle that is on just says `= "on"`.
- After an action on the same screen, only what changed is printed: `+` new, `-` gone, `~` changed, then how many elements didn't.

  ```
  ~ e12  switch  "Notifications"  on → off
  + e41  text  "You won't get reminders"
    38 unchanged
  ```

  A new choice reads `~ e5  button  "App Library Only"  selected`, and the old one `not selected`.

- If nothing readable changed, that is one line: `no change`. If elements only moved, the count says so: `moved, 38 unchanged`.
- The whole screen is printed after `open`, `relaunch` and `see`, with a failure that comes with a screen, when fewer than half the elements are still there, when a system dialog came or went, and whenever listing the changes would be longer.
- An element keeps its ref for as long as it is certainly the same element, so a ref not mentioned in a diff still works. When in doubt, such as a reused list row or one of several identical rows that moved, it gets a new number. A number is never reused, and a ref that is no longer on the screen sends nothing.
- When two elements would print the same line, each gets the first text within or beside it that tells them apart: `e4  button  "Open Coffee"  ("$4.50")`.
- A system dialog, such as a permission prompt or Android's "keeps stopping", starts with a `system-dialog` line, followed by its text and buttons: `e8  system-dialog  "Allow “Notes” to use your location?"`. Answer it by tapping a button's ref. If the dialog appeared or went away after the last printed screen, a tap sends nothing and says so.
- `--json` always prints every element with its frame (points on iOS, pixels on Android), plus `changes` when the text output would be a diff. A selected element has `"selected": true` beside its `value`; a tab's `value` is `"selected"` too. Errors come as `{"error":{"code":"…","message":"…"}}`.

<details>
<summary><b>Error codes</b></summary>

<br/>

- `stale_ref`: run `see`.
- `expect_already_visible`: the label was on screen before the tap, so nothing was sent.
- `expect_not_seen`: the tap was sent and the label never appeared. The screen is printed.
- `wait_timeout`: the label never appeared. The screen is printed.
- `install_failed`: the build was refused and nothing was installed. The message says why.
- `not_sent`: the action was refused before it reached the device.
- `outcome_unknown`: the action may or may not have reached the device. Run `see` before retrying.
- `screen_unread`: the action was sent and the new screen couldn't be read.
- `backend_stopped`: run `done` and reserve again.
- `unsupported`: the platform can't do this yet. Nothing was sent.
- `call_running`: another call in this session hasn't finished. Nothing was sent.
- `session_outdated`: the session was started by another version of device, which can't do this. Run `done` and reserve again. Nothing was sent.
- `session_expired`, `session_done`, `session_stopped`, `unknown_session`: the id can't be used. Nothing was sent.

</details>

## How ownership works

- `device use` reserves one device and prints a session id. The id is the session and the credential, so keep it to yourself and pass it to each call.
- Only the session that holds a device can act on it. Anyone else who asks for it is told who has it, for how long and when they last acted.
- A session ends with `done`, or after 10 minutes with no calls. A later call says it expired.
- If a session's process is killed, the next `use` waits for its cleanup and takes over.
- After `done`, the iOS runner is kept for 2 minutes, so the next `use ios` is ready in about 0.15 s instead of 2.4 s. The simulator is free meanwhile and anyone can take it. The next session gets a new id and token and starts with no app opened. After the 2 minutes, or if the runner doesn't answer or `device` has been updated, it is stopped and uninstalled.
- A reservation is a promise between Device users. It doesn't block direct platform tools such as `adb` or `xcrun simctl`.
- On Linux, sessions and locks are kept in `$XDG_STATE_HOME/nidus-device`, or `~/.local/state/nidus-device`.

## Speed

Measured on a MacBook Pro (Mac15,6, macOS 27.3), iPhone 18 Pro simulator (iOS 27.3, Xcode 27.3) and an Android 16 emulator (37.3.9.0), in Settings. Medians of 20 runs, process start included. Every tap counted only when the expected label appeared in a fresh read. None was missed, stale or duplicated.

| | Android emulator | iPhone simulator |
| --- | ---: | ---: |
| `tap --expect`, passed | 20 of 20 | 20 of 20 |
| `tap --expect`, median | 0.55 s | 0.94 s |
| `tap --expect`, slowest | 0.75 s | 1.57 s |
| `see`, median | 0.07 s | 0.13 s |

| | Time |
| --- | ---: |
| `use ios`, no runner yet (median of 5) | 2.4 s |
| `use ios`, within 2 minutes of a `done` (median of 15) | 0.15 s |
| `use android` (median of 5) | 0.26 s |
| A switch tap, iOS: whole screen against the change printed | 903 bytes against 64 |
| A switch tap, Android: whole screen against the change printed | 522 bytes against 67 |
| Download, macOS on Apple silicon | 3.4 MiB |

The numbers, the method and what didn't help are in [docs/measurements.md](docs/measurements.md).

## Requirements

- macOS or Linux, on arm64 or amd64.
- **iOS:** a Mac, with Xcode and a booted simulator. Developed on Xcode 27.3 and iOS 27.3.
- **Android:** `adb` on your PATH and a running emulator with Android 14 or newer. Tested on Android 16. On Linux, Device drives Android only.

## Limits

- **No physical devices yet.** Simulators and emulators only.
- **Android and iOS differ in small ways.** The keyboard's keys are listed on iOS and not on Android, and Android leaves out elements that are wholly under the keyboard.
- **One tool at a time on Android.** A session holds the emulator's one UiAutomation connection. `uiautomator dump`, Maestro, Appium and agent-device can't read it until `done`, and a session can't start while one of them is connected.

<details>
<summary><b>More limits</b></summary>

<br/>

- Covered refs are found from the last printed screen's tree, counting controls painted after the ref. A view on top that isn't a control isn't detected.
- `no change` means nothing in the printed elements changed. State that the accessibility tree doesn't carry, such as a colour, doesn't show up. Take a `shot` when that matters.
- On Android, after `--expect` the screen is printed as soon as the label holds still, so it can include elements of the previous screen that are still animating out. iOS waits for the animation to end.
- iOS `type` replaces text with Select All and Delete. iOS `back` needs a single Back button.
- Android `type` sets the text through accessibility. It doesn't focus the field or bring up the keyboard.
- A system dialog can take a second or two to appear, after the tap's screen is printed. Use `tap --expect`, `wait` or `see`. A dialog is printed once it has stopped moving, and a tap on one of its buttons goes to where the button is now, or sends nothing if it is another dialog by then.
- An Android read waits for 100 ms without accessibility events, for at most 500 ms. After an action other than `open` or `relaunch`, a screen that is still loading is returned as it is.
- `react` redacts by name and by shape, so a short secret under an ordinary name is printed. Getters are not called, and print as `[getter]`.

</details>

## Agent skill

A skill teaches your agent the loop: reserve, act, read the diff, release. It works with agents that read skills from `~/.agents/skills`.

```sh
npx skills add niduslabs-dev/skills -g -s device
```

## FAQ

**Does it work with any app?**
Yes. It reads the accessibility tree, so it works with native, React Native, Flutter and web views as far as they expose labels. `react` needs a React Native dev build.

**Can two agents share one simulator?**
No. That is the point. The second one is told who has it and can wait or pick another device.

**What if an agent crashes without calling `done`?**
The session expires after 10 minutes with no calls. If its process was killed, the next `use` takes over after the cleanup.

**Does it work on a physical phone?**
Not yet.

**Does it send anything anywhere?**
No telemetry. Plain `device` checks GitHub for a newer release at most once a day, and `device update` downloads one when you run it.

**Why a CLI and not an MCP server?**
There is nothing to run or configure. Any agent that can run a shell command can use it, and each call's output is the context the agent needs.

## Building from source

Go 1.24 or newer. On a Mac, the first step embeds the iOS runner and needs Xcode; without it the binary builds the runner on first use and caches it. On Linux, skip it.

```sh
./internal/ios/build-runner.sh
go build -o device ./cmd/device
```

Working on the code: [AGENTS.md](AGENTS.md).

## License

[GPL-3.0](LICENSE)

<div align="center">
  <br/>
  <sub>A home for little ideas. Made by <a href="https://github.com/niduslabs-dev">Nidus Labs</a>.</sub>
</div>
