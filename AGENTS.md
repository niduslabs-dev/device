# Device

Device is Nidus Labs' local CLI for agents driving the iOS Simulator and Android emulator. It runs on macOS, and on Linux for Android only. How to use it is in the [docs](https://niduslabs.dev/device/docs), whose source is `content/device/docs.md` in the website repo: change it in the same piece of work as the behaviour. The README stays short and links there; this file is for working on it.

## Start here

- Speed measurements and how to take them are in [docs/measurements.md](docs/measurements.md).
- At Nidus Labs this repo is checked out inside a private workspace, which holds the plan and the tracker. Read the workspace's own instructions too when they exist.
- This is our own implementation. Study the behavior of other tools. Discuss adopting any of their source before adding it. The released tool should run independently of Callstack's CLI, daemon and shipped helpers.

## File map

- `cmd/device/`: `main.go` is the entry point, `cli.go` parses arguments and prints results and exit codes. `trail.go` is `device trail`: it parses, reads and prints saved sessions.
- `internal/session/`: one session holding one device.
  - `client.go`: `use` (starts the detached runner), calls, `done`, listing.
  - `reserve.go`: the runner process. Takes the lock, starts the backend, reports ready, cleans up.
  - `server.go`: the runner's Unix socket. Token check, one call at a time, idle expiry, release.
  - `record.go`: what an id maps to, and how an ended session is remembered.
  - `keep.go`: how long a session may go without a call.
  - `queue.go`: `use --wait`. The waiters' tickets, whose turn it is, signals, and handing over the id.
  - `lock.go`: state directory, socket and lock paths, the file lock.
  - `owner.go`: who holds a device, and status when no runner answers.
  - `device.go`: device ID validation and discovery.
  - `trail.go`: starts a session's trail, and turns the trail on or off for every device or one phone.
- `internal/protocol/`: requests, the `Backend` interface, refs, matching a screen to the last printed one (`diff.go`), verified taps, hit testing (`cover.go`), keeping gestures off the keyboard (`gesture.go`), settling and compact screens. No platform code. The CLI renders a diff or the whole screen (`screenText` in `cmd/device/cli.go`).
- `internal/ios/`: `ios.go` talks to the XCTest runner in `apple/`; `runner.go` gets that runner, from the embedded archive or a cached local build. After `home` the runner reads SpringBoard (the home screen) until the next `open`. Meanwhile `ios.go` refuses `tap`, `hold` and `type` with nothing sent (unless a system dialog is up): a tapped icon would open an app the runner does not follow.
- `internal/recorder/`: runs a screen recorder behind a command that reads stdin, so a recording ends when its owner's pipe closes. Each backend supplies the command in its `record.go`. `internal/android/scrcpy.go` is the fallback for a phone that doesn't let adb's shell execute `screenrecord` (exit status 126 or 127); any other `screenrecord` failure keeps its own error. scrcpy is the person's own install: never bundle, download or install it.
- `internal/trail/`: the saved record of each session's steps, one file per session in `<state>/trail/`. `trail.go` is the file format, `writer.go` saves in its own goroutine, `filter.go` takes out what must never be saved, `reader.go` reads and cleans up, `settings.go` is on and off. `internal/protocol/observe.go` keeps what a call saw and touched.
- `internal/react/`: `device <id> react`. Finds the app's page in Metro's `/json/list` by app id and device name, sends `tree.js` in one `Runtime.evaluate` over a stdlib WebSocket, and redacts the answer. Both backends call it.
- `internal/settings/`: `device <id> set`. The `Keeper` saves a setting's original value beside the device's lock (`<lock>.settings`), changes it and puts it back. Each backend's `settings.go` maps the values and reads and writes them:

  | `set` | iOS (`simctl ui`) | Android |
  |---|---|---|
  | `appearance light`, `dark` | `light`, `dark` | `cmd uimode night no`, `yes` |
  | `text-size small` | `small` | `font_scale` 0.85 |
  | `text-size normal` | `large`, the default | 1.0 |
  | `text-size large` | `extra-extra-extra-large` | 1.3 |
  | `text-size accessibility` | `accessibility-large` | 2.0 |
- `internal/update/`: `device update` and the once-a-day new-version line. `internal/version/`: the version, set by the release build.
- `internal/android/`: `phone.go` holds what differs on a physical phone (any serial not starting with `emulator-`; experimental, see `docs/android-phones.md`). `android.go` runs adb commands, `helper.go` runs the helper embedded from `helper/helper.dex`, which reads the screen, reports accessibility events and sends taps, swipes, text, Back and Home.
- `internal/android/frames.go`: `tap --frames`. It reads `dumpsys gfxinfo <app> framestats` after a quiet window; the report is `internal/protocol/frames.go`. `trace.go` adds `--trace`, a perfetto trace around the same tap, run behind `internal/recorder` with the wrapper in `record.go`.
- After editing `helper/Helper.java`, run `./internal/android/helper/build.sh` (JDK 17, SDK platform 36, build-tools 36.0.0) and commit the dex with it; CI rebuilds the dex and fails if it differs. Building the CLI doesn't need Java.
- `./internal/ios/build-runner.sh` writes the runner archive into `internal/ios/prebuilt/` for go:embed. It is gitignored and named by a hash of the runner source, so run it again after editing `apple/` and before building a binary to release. The CLI must build and work without it.

## After an Xcode update

- The runner starts with the two search paths from Xcode's xctestrun file moved to `DYLD_FALLBACK_*_PATH` (`withFallbackSearchPaths` in `internal/ios/runner.go`). That relies on the shape of the file and on XCTest's libraries not being in the simulator runtime. A file of another shape is used as is, and a cached runner that doesn't start with the change is retried without it, so a break shows up as a slow `use`, not a failure.
- Recheck on each new Xcode: run `build-runner.sh`, time `use ios` against the previous Xcode's numbers in [docs/measurements.md](docs/measurements.md) (about 2.5 s; 3 s or more suggests the change no longer applies, much more suggests it fails first), then run `open`, a verified `tap --expect` and `type`.

- Recheck the hit test on a new Xcode: in Settings, a tap on the row under the floating search field must be refused, and with the keyboard up in an app with a tab bar, a tap on a tab must say it is under the keyboard. iOS `type` into a field that already has text must replace it (it relies on Command-A).

- Recheck `type` on a web page on a new Xcode: in Safari, on a local page with an empty text field, a filled one and a password field, `type` must fill each and replace what is there. With a transparent layer over one of them and the focus in another, `type` into the covered one must be refused and leave the other unchanged. `fill` in `Runner.swift` reads `hasKeyboardFocus` and `accessibilityElement` from XCTest's snapshots, which Apple doesn't publish. Without the first, every `type` is refused as not focused; without the second, only a field that didn't move is recognized.

- Recheck switches on a new Xcode: in Settings > General > Keyboard each switch must print on one line, and tapping its ref must print `off → on`. In Settings > Home Screen & App Library, tapping App Library Only must print it as `selected` and Add to Home Screen as `not selected`; tap that one again to put it back. XCTest lists a switch row, a button for its title and the control inside it, and `mergeSwitches` in `internal/ios/ios.go` relies on that shape.

- Recheck `hide-keyboard` on a new Xcode. It calls the private `GSEventSetHardwareKeyboardAttached` from the runner, and the flag belongs to the whole simulator, so the runner clears it when the field loses focus, before a `type` and on exit. After `hide-keyboard` then `done`, tapping a field in a new session must bring the keyboard up. With a field's edit menu open (tap the focused, empty field again), `hide-keyboard` must leave no Paste or AutoFill on the printed screen. Don't send it key presses with `typeKey`: after one while the flag is set, the software keyboard can stay away for good.

- Recheck system dialogs on a new Xcode: trigger a permission prompt in any app; `see` must start with a `system-dialog` line. It relies on SpringBoard exposing the prompt as an alert.

- Reads that follow an action wait out animations with the private `-[XCUIApplication _waitForQuiescence]` (`waitUntilIdle` in `Runner.swift`). Without it nothing fails, but the first verified tap after an app launches prints a screen halfway through the push. Recheck: terminate Settings, `open` it, `tap` General with `--expect About`; the printed screen must have the Back button and none of the first page's rows.

## Invariants

- A device has one driver for its whole workflow. Keep the lock until cleanup is safe.
- The lock belongs to an open file description: a `flock` on macOS, and an OFD `fcntl` lock on Linux, where a flock can't be queried without taking it (`lock_darwin.go`, `lock_linux.go`). Child processes that touch the device get the file in `ExtraFiles`, so the lock outlives a killed runner for as long as they run. Never pass it to a process that can start a daemon (`adb start-server` and `scrcpy`, which runs it, get no lock).
- `xcodebuild`, `xcrun` and `simctl` get the lock and start no daemon that keeps it (checked on Xcode 27.3 by sampling `lsof` on the lock file through a reservation, a release and a killed runner). Recheck the same way before giving the lock to a new command.
- After `done` an iOS session's runner process parks (`internal/session/warm.go`): it keeps the lock and the backend, drops its token and answers status as unreserved. A later `use` takes it over with `/adopt`, so the lock never changes hands and `viewMu` decides between two callers. A runner is handed over only to the same executable and only after `Park` answered; otherwise it releases in full and the caller starts cold. A call's token is checked in the same critical section that admits it, or a call from the ended session could run in the next one. State added to a parkable backend or to the XCTest runner's `Session` must be cleared by `Park` and `reset`.
- The idle limit belongs to the session, not the runner. `use --keep` sends it to a new runner over stdin and to a warm one in `/adopt`, which sets it on every handover, so it can't carry over. The session's record keeps it for the expiry message. An older warm runner doesn't know the field, but it is another build, so it refuses the handover and the session starts cold.
- Status is observational. It must never take the lock, even briefly, or it can make a reservation fail. The same goes for a waiter's ticket.
- A `use --wait` caller holds a lock on its own numbered ticket (`<lock>.wait-<number>-<id>`). A ticket counts only while it is locked, never by PID, so a dead waiter drops out. The queue only decides who tries: the device's own lock decides who gets it, and a waiter that loses keeps its ticket. A waiter that can't find its own ticket stops; it must never count as first. Leftover files are deleted by the next `--wait`, never by the listing.
- Versions before 0.13.0 don't know the queue, so they can jump it.
- A plain `use` checks the queue in the client and is refused while anyone waits. A waiter starts its runner without that check.
- A runner is not killed when its caller is stopped during the start: the warm runner it is taking over would stay reserved. The caller closes the readiness pipe, so the report fails and the runner ends the session. The session's record is written before the report, so a report that just made it is found by its record and ended with `done`.
- A new session's id reaches stdout or the session is ended (`Deliver`). Say `Nothing was reserved` only once that is known.
- `done` waits for the device's lock, but the next in line can take it between two looks. Another start time in the owner record means the old session is gone.
- An iOS start that fails must have exited and been uninstalled before the fallback runner starts.
- iOS system alerts are SpringBoard's and are not in the app's tree: the runner checks for one on every command and reads it instead of the app. Android's are the active window, marked by the owning package in `Helper.java`. On both, a tap is refused if a system dialog appeared or went away since the last read.
- A system dialog's buttons move while it slides into place, far enough that a touch at a printed frame can land on another button. A dialog is printed once it holds still, and a touch on it is aimed from a fresh read, at the one element with the same role, label and id (`inDialog`).
- Only controls and the keyboard count as cover. A view that isn't a control can't be told apart from one that lets touches through: on both platforms a blocking and a pass-through view over a button have the same accessibility attributes, and XCTest's `isHittable` is false for the button under either, and under a plain `UILabel` that touches go through. Counting them would refuse taps that work.
- An element keeps its ref only when `matchElements` is certain it is the same element; a wrong match sends a tap meant for one row to another. Loosening it needs a test for the recycled-row and duplicate cases in `diff_test.go`. Matching is against the last published screen, and nothing is matched after `open`, `relaunch`, `stop`, an unknown outcome, or a system dialog coming or going.
- Toggles carry their state as their value (`on`/`off`) on both platforms. Without it a toggle prints as `no change`, which invites a second tap that undoes it.
- `Selected` is its own field, beside the value, so a switch or a field keeps its value. A tab also keeps `"selected"` as its value: older runners send only that, and older CLIs and `--json` readers look for it there. An older CLI prints a selection change on anything else as a changed line without the word.
- Each selection is marked once (`dropRedundantSelection` in `internal/protocol/compact.go`). Android marks everything inside a selected view, so the text in it loses its mark. So do a toggle that is on and the keyboard's keys (iOS selects shift). A control inside a selected view keeps its mark, since it may be another choice. The mark is not part of `lineKey` or `identity`, or choosing a row would change its ref.
- iOS `type` sends keys only while the focused field is the one that was picked (`picked` in `Runner.swift`), checked again after clearing. Don't look a field up by its place in a list: XCTest searches again on each use and ends the runner when the element isn't there, and Safari's address bar comes and goes as a text field. Clearing is the one step that repeats, up to 3 times, because the simulator sometimes drops Command-A.
- A mutation is dispatched once and never retried. A backend error is an unknown outcome unless it wraps `ErrNotSent`, `ErrUnsupported` or `ErrBackendStopped`. A backend that stops with an action under way returns `ErrStoppedDuringAction`: still an unknown outcome, but without the advice to run `see`.
- When the iOS runner's connection closes, a call fails at once and never waits for `xcodebuild`, which can take 17 s more to exit. `close` does that waiting, so the lock is kept until both are gone. The error shows only fixed words from `failureReasons`, never a line of the log: XCTest's lines can hold text given to `type`.
- A tap with `--frames` never fails because of the measuring once the touch is sent: the reason goes in the result's `Frames` or `Trace`. Nothing reads the screen between the touch and the end of `frameWindow`; `--expect` and the usual reads come after it. The helper reports the touch in `SystemClock.uptimeMillis`, the same monotonic clock as the frame times.
- A late frame is one with `GpuCompleted` at or past `FrameDeadline`, the test in Android's `JankTracker` (13 and 16). The listed deadline already has its buffer stuffing adjustment: one frame on 13, the whole backlog on 16. Perfetto forgives frames held up behind a slow one differently, so its count can differ. A frame longer than one refresh is often healthy, so don't count by the refresh rate. A frame with no usable deadline is reported as unknown, never as on time. Unlike Android's janky count, ours leaves out frames with a flag set.
- `--frames` doesn't reset Android's frame stats. After a reset, a frame that follows a skipped one is written to a slot the list no longer shows (Android 13 source), and `perf` would lose its counts. Frames are picked by time instead, and a full list whose oldest frame is after the touch means frames were lost. That check is per window.
- Android asks the app's main thread for the frame list, so the read waits up to 5 s for a freeze to end. The list is read twice, because the frame a freeze held up is drawn just after the first read. A frame's time starts when it was due, so a block with no frame due shows only as a gap: never word the output as if there was no freeze. The wait before the longest frame is `HandleInputStart` minus `IntendedVsync`. Don't use `FrameStartTime`: Android 12 to 15 print that name above the frame interval. An unknown wait is left out, never 0.
- A `--trace` tap is sent only after perfetto says every data source has started and is still running. The trace is deleted from the device on every path: by the wrapper after a save, by the script on the device when its input ends without a line, and by the next session. perfetto runs detached from the shell that started it, so `traceLimit` is the backstop if nothing is left to stop it.
- `record stop` prints only the path on stdout. A note, such as a recording that ended by itself, goes to stderr so scripts can still read the path. It names the 3 minute limit only if the limited recorder exited with 0 after that long.
- `recorder.Start` takes any output line that contains the start sign as a start. Use a sign that no error message contains.
- A tap or type on a ref is hit-tested against the last printed screen before anything is sent. Backends fill in `Order` and `End` (paint order, over the whole tree, not just the elements they return), `Blocks` (takes a touch) and a `keyboard` element while the software keyboard is up. Screens are compared without those fields.
- An action without `--expect` reads the screen once more before it is sent, and settling compares with that read. Comparing with the last printed screen returns the pre-action screen when the screen changed by itself in between (`settle_test.go`).
- On a phone, nothing is read or sent while the screen is off or locked, except to put settings back. `Helper.java` checks before its own reads and input; an operation that mutates through adb (`open`, `relaunch`, `stop`) asks the helper first, and a new one must too. There are no allowlists or foreground-app guards, by decision.
- A swipe's direction is the finger's and a scroll's is the content's, so `swipe up` matches refs like `scroll down`. A swipe up or down never starts in `verticalEdge` at the top or bottom of the screen, where the system takes it, and one on a ref without room for `verticalLeast` is refused (`verticalSwipePath` in `cover.go`). A swipe down isn't inert, so an unchanged screen gets a second to show what the pull started.
- A scroll or swipe stays above the software keyboard, because one that starts on it types (`gesture.go`). Its place comes from the read just before the gesture, also when nothing was printed yet, and if that read fails nothing is sent. The highest part of the keyboard counts, so a split or floating one limits the whole width. `keyboardGaps` leaves room for the bar of suggestions iOS can draw above the frame it reports; on Android the bar is part of the keyboard. Taps go ahead when that read fails.
- With no keyboard in the way, a gesture without a ref has no points and the backend picks them; keep its fractions the same as those in `gesture.go`. The iOS runner's `scroll` takes no points, so `ios.go` sends one that has them as a swipe, which can glide on a little further.
- After `stop` on iOS, `ios.go` refuses everything the runner would do to the stopped app, reads too, until `open`, `relaunch` or `home`. The runner never starts an app outside `open`.
- A device setting is changed only after its original value is on disk and synced, and the file goes only once the device reports that value again. The original is kept in the device's own words (`auto`, a schedule, an unset font scale). It is put back in `Close`, `Park` and `New`, so `done`, idle expiry, a parked session and the `use` after a killed runner all cover it. The first original wins: a later `set` never replaces it. Emulators take turns on a port, so their file also has the AVD's name.
- A failed restore keeps the file for the next `use`, and never stops a device from being released or reserved: `done` fails with `not_restored`, and `use` prints the problem on stderr.
- On a phone `set` asks the helper first, but putting settings back doesn't: a session that expired has usually left the screen off.
- Text to type reaches a device over the backend's socket or the helper's stdin, never in a child process's arguments.
- The session token goes to the runner over stdin and lives in 0600 files. Never put it in the environment or arguments, where children such as the adb server could keep it. The readiness pipe (fd 3) is close-on-exec for the same reason.
- `tree.js` only reads: no getters called, nothing assigned in the app, no debugger domain enabled. Everything it returns goes through `redact.go` before it leaves `internal/react`.
- Never log or save session ids, tokens, text given to `type`, the content of password fields, a link's query, or what `logs` and `react` print.
- The trail may save, on this computer only: each step's command without the text above, the element and points it touched, its result, and the screens as printed. So text typed into an ordinary field can show on a later saved screen.
- Every operation that does something to the device goes through `Executor.act`, new ones too. It records whether it was sent and where, which the trail reports.
- `runner.trail` is guarded by `opMu`, like the call that it saves. A warm runner closes it when a session ends and starts another for the next one.
- A password field is marked in the backend with `Element.Secret`, also when the backend can't tell. iOS says it with the role `secure-text-field`. The trail's filter relies on it.
- Keys of the software keyboard are never saved, not even which one was tapped (`OnKeyboard`).
- `trail.Switch` with an empty serial changes every device. Never pass it a phone's serial number without checking that it was read (`phoneSerialNumber`).

## Releasing

- **Ship each requested feature on its own** (Jatin, 2026-12-22): once CI and the Emulator workflow pass on the commit, push, tag the next version without asking again, run `device update` on this Mac, and ask the session that requested it to test the released version. The notes say what hasn't run on real hardware.
- Push a tag `vX.Y.Z` only on code that CI and the Emulator workflow passed on. Jatin's sessions do it with `scripts run release-when-green -- <repo dir> <version> --start emulator.yml`, never with a script of their own: a hand-written one once released a commit whose check had failed. `.github/workflows/release.yml` tests, builds, signs, notarizes and publishes it. Run the workflow by hand with `dry_run` to build without secrets or publishing.
- Installed copies update from `device_<version>_<os>_<arch>.tar.gz` (`darwin` or `linux`, `arm64` or `amd64`, `device` at its root) and `checksums.txt`. Don't rename them, and keep `device --version` printing exactly `device X.Y.Z`: `update` checks it.
- An update leaves running sessions on their old runner. Keep `/status`, `/release` and the session record readable across versions, and add to `/call` only with `omitempty` fields or new operations, which an old runner refuses with a 400 before acting (the client turns that into `session_outdated`).

## Checks

- Run `gofmt`, `go test -race ./...`, `go vet ./...` and `CGO_ENABLED=0 go build ./...`. `GOOS=linux go vet ./...` catches most Linux-only breaks on a Mac.
- CI runs the tests on macOS, Ubuntu amd64 and Ubuntu arm64. `.github/workflows/emulator.yml` drives a real emulator on Linux with `.github/scripts/emulator-e2e.sh`, on Android 13 and 16, nightly and by hand (`gh workflow run emulator.yml`), not on every push.
- Use local fixtures when testing actions and snapshots.
- One agent drives a simulator or emulator at a time. Release your session with `done` after live checks.
- Tests redirect state with `NIDUS_DEVICE_STATE_DIR` and shorten idle expiry with `NIDUS_DEVICE_TEST_IDLE` (a Go duration). Neither is part of the CLI.
