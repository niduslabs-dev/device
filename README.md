# Device

A local CLI for agents driving the iOS Simulator and Android emulator. One session reserves a device, reads its screen and acts on it until it's done.

## Setup

- Build the iOS runner, then the CLI (Go 1.24 or newer):

```sh
./internal/ios/build-runner.sh
go build -o device ./cmd/device
```

- Without the first step the CLI still works. It builds the runner on first use (about 6 s) and caches it per Xcode version.
- iOS needs Xcode and a booted simulator.
- Android needs `adb` on PATH and a running emulator with Android 14 or newer. Tested on Android 16.

## Try it

```sh
./device use ios --as "settings check"          # prints an id, say 3y3gq4ej
./device 3y3gq4ej open com.apple.Preferences    # prints the screen: e7  button  "General"
./device 3y3gq4ej tap e7 --expect About         # taps, waits for About, prints the new screen
./device 3y3gq4ej back
./device 3y3gq4ej done
```

On Android, use `android` and `com.android.settings`.

## Commands

- `device` shows who has what.
- `device use ios|android --as <name>` reserves the device and prints a short id once it's ready. If several are running, it lists them: pass `ios:<udid>` or `android:<serial>`. Exits with code 3 if the device is taken, and says by whom, for how long and when they last acted.
- `device <id> open <app>` takes a bundle id or package name, or a link with a scheme, such as `myapp://settings`. On iOS a link opens in the one installed app that declares its scheme, and `http` links in Safari.
- `device <id> tap <ref> [--expect <label>]` taps once. With `--expect` it waits for that exact label, which must not be on screen yet. If another control or the keyboard covers the ref, it taps a clear part of the ref or sends nothing and says what is on top.
- `device <id> type <ref> <text>` replaces a field's text. Put `--` before text that starts with `--`.
- `device <id> scroll up|down`
- `device <id> back`
- `device <id> wait <label> [--timeout <seconds>]` waits for that exact label to be on screen and prints the screen. Default 10 s, at most 60. On a timeout it exits non-zero and prints the last screen. It sends no input.
- `device <id> see` reads the screen again.
- `device <id> shot [path]` saves a PNG and prints its path. Without a path it goes in the temp folder.
- `device <id> done` releases the device.

## Sessions

- The id is the session and the credential. Commands work from any shell or folder.
- A session ends after 10 minutes with no calls. A later call says it expired.
- If a session's process is killed, the next `use` waits for its cleanup and takes over.
- A reservation doesn't block direct platform tools.

## Output

- Every action prints the new screen, one element per line: `e3  button  "Account"`. A text field's contents follow as `= "..."`.
- Refs belong to the last printed screen. A ref from an older screen sends nothing.
- `--json` prints elements with their frames (points on iOS, pixels on Android). Errors come as `{"error":{"code":"…","message":"…"}}`.

## Error codes

- `stale_ref`: run `see`.
- `expect_already_visible`: the label was on screen before the tap, so nothing was sent.
- `expect_not_seen`: the tap was sent and the label never appeared. The screen is printed.
- `wait_timeout`: the label never appeared. The screen is printed.
- `not_sent`: the action was refused before it reached the device.
- `outcome_unknown`: the action may or may not have reached the device. Run `see` before retrying.
- `screen_unread`: the action was sent and the new screen couldn't be read.
- `backend_stopped`: run `done` and reserve again.
- `unsupported`: the platform can't do this yet. Nothing was sent.
- `call_running`: another call in this session hasn't finished. Nothing was sent.
- `session_expired`, `session_done`, `session_stopped`, `unknown_session`: the id can't be used. Nothing was sent.

## Limits

- Covered refs are found from the last printed screen's tree, counting controls painted after the ref. A view on top that isn't a control isn't detected.
- The keyboard's keys are listed on iOS and not on Android. Android also leaves out elements that are wholly under the keyboard.
- On Android, after `--expect` the screen is printed as soon as the label holds still, so it can include elements of the previous screen that are still animating out. iOS waits for the animation to end.
- iOS `type` replaces text with Select All and Delete. iOS `back` needs a single Back button.
- Android `type` sets the text through accessibility. It doesn't focus the field or bring up the keyboard.
- An Android session holds the emulator's one UiAutomation connection. `uiautomator dump`, Maestro, Appium and agent-device can't read it until `done`, and a session can't start while one of them is connected.
- An Android read waits for 100 ms without accessibility events, for at most 500 ms. A screen that is still loading is returned as it is.
