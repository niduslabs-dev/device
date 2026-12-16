# Device

A command-line tool that lets a coding agent use an app in the iOS Simulator or the Android emulator: read the screen as text, tap, type, scroll, take screenshots and read a dev build's React components.

- One session holds one device, so two agents can't drive the same simulator at once.
- Every action prints what it changed, or the new screen, so there is no separate "look again" step.
- One binary. No server, no daemon, no config file.

```
$ device use ios --as "settings check"
3y3gq4ej
$ device 3y3gq4ej open com.apple.Preferences
e7  button  "General"
e8  button  "Accessibility"
...
$ device 3y3gq4ej tap e7 --expect About
e3  button  "About"
...
$ device 3y3gq4ej done
```

## Requirements

- macOS or Linux (amd64 or arm64). iOS needs a Mac. On Linux, Device drives Android only.
- iOS: Xcode and a booted simulator. Developed on Xcode 27.3 and iOS 27.3.
- Android: `adb` on PATH and a running emulator with Android 14 or newer. Tested on Android 16.

## Install

Each release has one binary per platform: `device_<version>_<os>_<arch>.tar.gz`, for `darwin` or `linux` and `arm64` or `amd64`. The macOS binaries are signed with a Developer ID and notarized.

This installs the latest release in `~/.local/bin`. Use any folder on your PATH.

```sh
version=$(curl -fsSLI -o /dev/null -w '%{url_effective}' https://github.com/niduslabs-dev/device/releases/latest | sed 's|.*/v||')
os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')
mkdir -p ~/.local/bin
curl -fsSL "https://github.com/niduslabs-dev/device/releases/download/v$version/device_${version}_${os}_${arch}.tar.gz" | tar -xz -C ~/.local/bin device
device --version
```

SHA-256 checksums are in `checksums.txt` on each [release](https://github.com/niduslabs-dev/device/releases).

On Linux, sessions and locks are kept in `$XDG_STATE_HOME/nidus-device`, or `~/.local/state/nidus-device`.

## Update

- `device update` installs the latest release. `device update 0.1.0` installs that version.
- A copy installed with Homebrew is left alone: run `brew upgrade device`.
- It verifies the checksum and runs the new binary before replacing the old one. Sessions that are open keep running on their old version until `done`.
- It never updates by itself. Plain `device` mentions a newer release, checking at most once a day.

## Commands

- `device` shows who has what.
- `device use ios|android --as <name>` reserves the device and prints a short id once it's ready. If several are running, it lists them: pass `ios:<udid>` or `android:<serial>`. Exits with code 3 if the device is taken, and says by whom, for how long and when they last acted.
- `device <id> open <app>` takes a bundle id or package name, or a link with a scheme, such as `myapp://settings`. On iOS a link opens in the one installed app that declares its scheme, and `http` links in Safari.
- `open` and `relaunch` print the screen once the app's own UI is up: not the home screen, a splash or a loading screen with nothing to tap. An app that was just started has to hold still first, for 3 seconds on iOS and 0.6 on Android, because a dev build can show a server picker before the app. After 15 seconds what's there is printed, with a line saying the app may still be loading.
- `device <id> tap <ref> [--expect <label>]` taps once. With `--expect` it waits for that exact label, which must not be on screen yet. If another control or the keyboard covers the ref, it taps a clear part of the ref or sends nothing and says what is on top.
- `device <id> type <ref> <text>` replaces a field's text. A ref that is a button inside a field, such as iOS's "Clear text", sends nothing. Put `--` before text that starts with `--`.
- `device <id> hold <ref>` long-presses, with the same covering check as `tap`.
- `device <id> scroll up|down`
- `device <id> swipe left|right [<ref>]` swipes across the ref, or across the middle of the screen.
- `device <id> back`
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
- `device update [version]` and `device --version`, see [Update](#update).

## Sessions

- The id is the session and the credential. Commands work from any shell or folder.
- A session ends after 10 minutes with no calls. A later call says it expired.
- If a session's process is killed, the next `use` waits for its cleanup and takes over.
- After `done`, the iOS runner is kept for 2 minutes, so the next `use ios` is ready in well under a second instead of about 3. The simulator is free meanwhile and anyone can take it. The next session gets a new id and token and starts with no app opened. After the 2 minutes, or if the runner doesn't answer or `device` has been updated, it is stopped and uninstalled.
- A reservation doesn't block direct platform tools.

## Output

- A screen is printed one element per line: `e3  button  "Account"`. A text field's contents and a toggle's state follow as `= "..."`. A tab is a `tab`, and the one that is open says so: `e18  tab  "Search"  selected`.
- After an action on the same screen, only what changed is printed: `+` new, `-` gone, `~` changed, then how many elements didn't.

  ```
  ~ e12  switch  "Notifications"  on → off
  + e41  text  "You won't get reminders"
    38 unchanged
  ```

- If nothing readable changed, that is one line: `no change`. If elements only moved, the count says so: `moved, 38 unchanged`.
- The whole screen is printed after `open`, `relaunch` and `see`, with a failure that comes with a screen, when fewer than half the elements are still there, when a system dialog came or went, and whenever listing the changes would be longer.
- An element keeps its ref for as long as it is certainly the same element, so a ref not mentioned in a diff still works. When in doubt, such as a reused list row or one of several identical rows that moved, it gets a new number. A number is never reused, and a ref that is no longer on the screen sends nothing.
- When two elements would print the same line, each gets the first text within or beside it that tells them apart: `e4  button  "Open Coffee"  ("$4.50")`.
- A system dialog, such as a permission prompt or Android's "keeps stopping", starts with a `system-dialog` line, followed by its text and buttons: `e8  system-dialog  "Allow “Notes” to use your location?"`. Answer it by tapping a button's ref. If the dialog appeared or went away after the last printed screen, a tap sends nothing and says so.
- `--json` always prints every element with its frame (points on iOS, pixels on Android), plus `changes` when the text output would be a diff. Errors come as `{"error":{"code":"…","message":"…"}}`.

## Error codes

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

## Limits

- Covered refs are found from the last printed screen's tree, counting controls painted after the ref. A view on top that isn't a control isn't detected.
- `no change` means nothing in the printed elements changed. State that the accessibility tree doesn't carry, such as a colour, doesn't show up. Take a `shot` when that matters.
- The keyboard's keys are listed on iOS and not on Android. Android also leaves out elements that are wholly under the keyboard.
- On Android, after `--expect` the screen is printed as soon as the label holds still, so it can include elements of the previous screen that are still animating out. iOS waits for the animation to end.
- iOS `type` replaces text with Select All and Delete. iOS `back` needs a single Back button.
- Android `type` sets the text through accessibility. It doesn't focus the field or bring up the keyboard.
- A system dialog can take a second or two to appear, after the tap's screen is printed. Use `tap --expect`, `wait` or `see`. A dialog is printed once it has stopped moving, and a tap on one of its buttons goes to where the button is now, or sends nothing if it is another dialog by then.
- An Android session holds the emulator's one UiAutomation connection. `uiautomator dump`, Maestro, Appium and agent-device can't read it until `done`, and a session can't start while one of them is connected.
- An Android read waits for 100 ms without accessibility events, for at most 500 ms. After an action other than `open` or `relaunch`, a screen that is still loading is returned as it is.

- `react` redacts by name and by shape, so a short secret under an ordinary name is printed. Getters are not called, and print as `[getter]`.

## Building from source

Go 1.24 or newer. On a Mac, the first step embeds the iOS runner and needs Xcode; without it the binary builds the runner on first use and caches it. On Linux, skip it.

```sh
./internal/ios/build-runner.sh
go build -o device ./cmd/device
```

Working on the code: [AGENTS.md](AGENTS.md).

## License

[GPL-3.0](LICENSE)
