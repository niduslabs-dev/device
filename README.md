# Device

Local prototype for the iOS Simulator and Android emulator. Go owns the command line, device reservations, element references and action deadlines. The platform backends use Apple and Android tooling.

## Scope

- Keep one runner warm for each reserved device.
- Show the owner and current operation from another terminal.
- Bind each element reference to the snapshot that produced it.
- Send an action once. If an action fails after it may have reached the device, report that uncertainty.
- A tap can wait for a named element to appear in a fresh snapshot.

Source and build steps for the platform helpers live here. The earlier fork-assisted spike is separate.

## Setup

- Go 1.24 or newer builds the CLI. Run `go build -o device .` from this directory.
- iOS needs Xcode and a booted simulator. Device builds its embedded XCTest runner on startup.
- Android needs `adb` on PATH and a booted emulator.
- Use the studio's existing devices. Their IDs and setup are in the [Splito device guide](../splito/AGENTS.md).

## Try it

Use the same shell for the runner and its calls. A second terminal can check status without the session token.

```sh
target=android:emulator-5554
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

Wait for status to show the owner before the first call. A second reservation for the same device exits with code 3. A snapshot returns element refs. Pass the ref and the exact label you expect to appear in `{"op":"tap","ref":"…","expect":"…"}`. Use a label absent from the starting snapshot so the runner can verify it appeared after the tap.

Use `ios:<simulator UDID>` and `com.apple.Preferences` to try iOS Settings. Device builds and starts its embedded XCTest runner with Xcode for each reservation, then keeps it warm. Use a simulator already booted. Android needs a running emulator and `adb` on PATH.

For a screenshot, send `{"op":"screenshot","path":"/absolute/path/to/evidence.png"}`. Relative paths resolve from the runner's working directory.

## Ownership

The runner holds an OS file lock for the whole reservation. Status is visible without the token. App calls require the token and run one at a time. The owner can use `release` to drain the active call and close the backend. Wait for the runner to exit before starting the next one with a fresh token. Direct platform tools use their own access paths.

Progress lives in [workspace status](../STATUS.md). The [Device plan](../studio/device/plan.md) has the scope and benchmark.

## Current limits

- iOS snapshots use points. XCTest can include elements covered by another view.
- iOS replacement of existing text requires a clear control in the field. Back requires a single accessible Back control.
- Android snapshots use pixels. Android fill reports `unsupported` before sending input.

## Performance check

On the same simulator or emulator, run the same read-only Splito flow with each tool and restore the opening screen between trials. Record cold startup separately from warm tap-to-observed-result latency. Report the number of trials, median, p95, and any missed, duplicated or stale results. Use exact device IDs and run only one tool on a device at a time.

## First measurements

Settings runs on a MacBook Pro (Mac15,6). A tap counted only when the expected label appeared in a fresh snapshot.

| Tool | Device | Passed | Median | Slowest |
| --- | --- | ---: | ---: | ---: |
| Device | iPhone 18 Pro simulator | 3/3 | 0.903 s | 0.905 s |
| Device | Android emulator | 5/5 | 2.975 s | 3.000 s |
| Installed Nidus fork | Same Android emulator | 3/3 | 1.889 s | 1.889 s |

- iOS first open, including runner build and launch, took 7.604 s.
- Android UI tree capture took about 2 s.
- Local Android Splito reached Appearance from Account and returned with Back. Fresh snapshots confirmed both screens. The expected `Accent` label was absent from the captured tree, so the combined tap reported `result_unseen`.
