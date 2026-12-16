# Device

A local CLI for agents driving the iOS Simulator and Android emulator. One owner reserves a device, reads its screen and acts on it until they release it.

## Setup

- Build: `go build -o device ./cmd/device` (Go 1.24 or newer).
- iOS needs Xcode and a booted simulator. Device builds and starts its own XCTest runner for each reservation.
- Android needs `adb` on PATH and a booted emulator running Android 14 or newer. Tested on Android 16.

## Try it

Use the same shell for the runner and its calls.

```sh
target=android:emulator-5554   # or ios:<simulator UDID>
export NIDUS_DEVICE_TOKEN="$(openssl rand -hex 24)"
./device serve --device "$target" --owner "Android QA" &
runner_pid=$!
./device status --device "$target"
printf '%s\n' '{"op":"open","app":"com.android.settings"}' | ./device call --device "$target"
printf '%s\n' '{"op":"snapshot"}' | ./device call --device "$target"
./device release --device "$target"
wait "$runner_pid"
unset NIDUS_DEVICE_TOKEN
```

Wait for status to show `"op":"ready"` before the first call. On iOS, Settings is `com.apple.Preferences`.

## Commands

- `serve --device <target> --owner <name>` reserves the device and keeps running until release. Exits with code 3 if the device is taken.
- `status --device <target>` shows the owner and current operation. No token needed, from any terminal.
- `call --device <target>` sends one JSON request from stdin. Calls run one at a time.
- `release --device <target>` finishes the active call and ends the reservation. Wait for `serve` to exit before reserving again.
- `call` and `release` need the token `serve` was started with. Direct platform tools are not blocked by a reservation.

## Requests

- `{"op":"open","app":"<bundle or package id>"}`
- `{"op":"snapshot"}` returns the elements on screen, each with a `ref`. A ref is valid until the next snapshot or action.
- `{"op":"tap","ref":"…","expect":"…"}` taps once, then waits for the exact label and returns the new snapshot. Pick a label that isn't on screen yet.
- `{"op":"tap","x":100,"y":200}` taps a point without verifying.
- `{"op":"fill","ref":"…","text":"…"}` replaces a field's text (iOS).
- `{"op":"back"}`
- `{"op":"screenshot","path":"/absolute/path.png"}`. Relative paths resolve from the runner's working directory.

## Errors

- `stale_ref`: take a new snapshot.
- `expect_already_visible`: the label was on screen before the tap, so nothing was sent.
- `result_unseen`: the tap was sent and the label never appeared.
- `outcome_unknown`: the action may or may not have reached the device. Look before retrying.
- `backend_stopped`: release and reserve again.
- `unsupported`: the platform can't do this. Nothing was sent.

## Limits

- iOS snapshots use points. XCTest can include elements covered by another view.
- iOS text replacement needs a clear control in the field. Back needs a single accessible Back control.
- Android snapshots use pixels. Android has no `fill` yet.
- An Android reservation holds the emulator's one UiAutomation connection. `uiautomator dump`, Maestro, Appium and agent-device can't read it until release, and a reservation can't start while one of them is connected.
- An Android snapshot waits for 100 ms without accessibility events, for at most 500 ms. A screen that is still loading is returned as it is.
- If the runner is killed, the device stays locked until the processes it left on the device have stopped.
