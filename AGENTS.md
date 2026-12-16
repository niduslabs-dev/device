# Device

Device is Nidus Labs' local CLI for agents driving the iOS Simulator and Android emulator. How to use it is in [README.md](README.md); this file is for working on it.

## Start here

- Read [workspace instructions](../AGENTS.md) and [workspace status](../STATUS.md). Keep progress in the workspace status.
- The project plan is [studio/device/plan.md](../studio/device/plan.md). Speed measurements and how to take them are in [docs/measurements.md](docs/measurements.md).
- This is our own implementation. Study the behavior of other tools. Discuss adopting any of their source before adding it. The released tool should run independently of Callstack's CLI, daemon and shipped helpers.

## File map

- `cmd/device/main.go`: flags, subcommand dispatch, exit codes. Nothing else.
- `internal/session/`: one reservation of one device.
  - `reserve.go`: takes the lock, starts the backend, runs the server, cleans up.
  - `server.go`: the runner behind the Unix socket. Token check, one call at a time, release.
  - `client.go`: `call`, `status` and `release` over that socket.
  - `lock.go`: socket and lock paths, the file lock.
  - `owner.go`: the owner record, and status when no runner answers.
  - `device.go`: device ID validation.
- `internal/protocol/protocol.go`: request validation, the `Backend` interface, snapshot refs and verified taps. No platform code.
- `internal/ios/`: `ios.go` builds and talks to the XCTest runner embedded from `apple/`.
- `internal/android/`: `android.go` runs adb commands, `helper.go` runs the screen reader embedded from `helper/helper.dex`.
- After editing `helper/Helper.java`, run `./internal/android/helper/build.sh` (JDK 17, SDK platform 36, build-tools 36.0.0) and commit the dex with it. Building the CLI doesn't need Java.

## Invariants

- A device has one driver for its whole workflow. Keep the lock until cleanup is safe.
- The lock is a `flock` on a file. Child processes that touch the device get the file in `ExtraFiles`, so the lock outlives a killed runner for as long as they run. Never pass it to a process that can start a daemon (`adb start-server` runs without it).
- `xcodebuild`, `xcrun` and `simctl` get the lock and start no daemon that keeps it (checked on Xcode 27.3 by sampling `lsof` on the lock file through a reservation, a release and a killed runner). Recheck the same way before giving the lock to a new command.
- Status is observational. It must never take the lock, even briefly, or it can make a reservation fail.
- A reference tap dispatches once and can report an uncertain outcome.
- Never log session tokens or text entered on a device.

## Checks

- Run `gofmt`, `go test -race ./...`, `go vet ./...` and `CGO_ENABLED=0 go build ./...`.
- Use local fixtures when testing actions and snapshots.
- One agent drives the studio's existing devices at a time. Read the [Splito device guide](../splito/AGENTS.md) before live checks, and leave the devices as directed there.
