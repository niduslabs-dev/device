# Device

Device is Nidus Labs' local CLI for agents driving the iOS Simulator and Android emulator.

## Start here

- Read [workspace instructions](../AGENTS.md) and [workspace status](../STATUS.md).
- Setup and commands are in [README.md](README.md). The project plan is [studio/device/plan.md](../studio/device/plan.md). Keep progress in the workspace status.
- This is our own implementation. Study the behavior of other tools. Discuss adopting any of their source before adding it. The released tool should run independently of Callstack's CLI, daemon and shipped helpers.

## Code

- `cmd/device` is the CLI entry. `internal/session` owns the Unix socket and reservation lifetime. `internal/protocol` owns request validation, snapshot refs and verified actions.
- `internal/ios` embeds the public XCTest runner in `internal/ios/apple/`. `internal/android` uses the Android SDK tools and runs the embedded screen reader from `internal/android/helper/` (`Helper.java`, rebuilt with `build.sh` there).
- A device has one driver for its whole workflow. Keep the lock until cleanup is safe. Status is observational. A reference tap dispatches once and can report an uncertain outcome.
- Run `gofmt`, `go test -race ./...`, `go vet ./...` and `CGO_ENABLED=0 go build ./...`.
- One agent drives the studio's existing devices at a time. Use the workspace and [Splito device guide](../splito/AGENTS.md) before live checks. Leave the existing devices as directed there.
- Never log session tokens or text entered on a device. Use local fixtures when testing actions and snapshots.
