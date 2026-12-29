# Device measurements

## Performance check

On the same simulator or emulator, run the same read-only Splito flow with each tool and restore the opening screen between trials. Record cold startup separately from warm tap-to-observed-result latency. Report the number of trials, median, p95, and any missed, duplicated or stale results. Use exact device IDs and run only one tool on a device at a time.

## Output size

2026-12-17. What an agent reads over a fixed 10-step flow in Settings, printing the whole screen after every action (0.2.0) and printing only what changed. Stdout of the 10 actions, one run each; `open` is not counted.

- iOS (iPhone 18 Pro simulator, iOS 27.3): General, Keyboard, Sound switch off and on, scroll down, scroll up, Auto-Capitalization switch off and on, back, back.
- Android (Android 16 emulator, headless): scroll down, scroll up, Network & internet, Data Saver, its switch on and off, back, back, scroll down, scroll up.

| | Whole screens | Changes | Saved |
| --- | ---: | ---: | ---: |
| iOS, lines | 311 | 167 | 46% |
| iOS, bytes | 11,740 | 6,356 | 46% |
| Android, lines | 162 | 153 | 6% |
| Android, bytes | 6,097 | 5,223 | 14% |

One switch tap:

| | Whole screen | Changes |
| --- | ---: | ---: |
| iOS, Keyboard (39 elements) | 39 lines, 1,464 bytes | 3 lines, 87 bytes |
| Android, Data Saver (7 elements) | 7 lines, 521 bytes | 2 lines, 74 bytes |

- New screens and full-page scrolls are printed whole, so they cost the same as before. The saving is in actions that stay on a screen, and grows with the screen.

## Launch numbers, 0.5.0

2026-12-17, the installed 0.5.0. MacBook Pro (Mac15,6), macOS 27.3, Xcode 27.3, Android emulator 37.3.9.0 (dev_android36, Android 16, started headless). iPhone 18 Pro simulator (iOS 27.3), already booted. Settings flows, CLI process time included, 1 s between trials. Every tap counted only when the expected label appeared in a fresh read. The emulator was shut down for the iOS runs, and the simulator was idle during the Android runs. The Mac was also running a browser and other apps.

- Android: tap "Network & internet" until "SIMs" is seen, then Back. iOS: tap "General" until "About" is seen, then Back.
- Each platform was run from `relaunch` of Settings, so every trial starts on the Settings root.

| | Android emulator | iPhone simulator | n |
| --- | ---: | ---: | ---: |
| `tap --expect`, passed | 20 of 20 | 20 of 20 | 20 |
| `tap --expect`, median | 555 ms | 939 ms | 20 |
| `tap --expect`, p95 | 641 ms | 965 ms | 20 |
| `tap --expect`, slowest | 748 ms | 1569 ms | 20 |
| `see`, median | 68 ms | 134 ms | 20 |
| `use`, no runner yet, median | n/a | 2425 ms (2331 to 2537) | 5 |
| `use`, within 2 minutes of a `done`, median | n/a | 148 ms (105 to 180) | 15 |
| `use`, median | 263 ms (239 to 364) | n/a | 5 |

- No missed, stale or duplicate taps.
- Android `tap --expect` came out in two groups, about 270 to 390 ms and about 520 to 750 ms, in both runs of the day (median 592 ms in the first, 555 ms in the second). On 2026-12-16 the same flow measured 356 ms. The headless emulator used 40 to 140% of a core while idle, and the Mac was busier than on that day.
- iOS warm `use` was 43 ms on 2026-12-17 earlier in the day (the warm runner section below). Today's runs were 105 to 180 ms.
- Warm trials start 1 s after a `done`. Cold trials start more than 2 minutes after one. In two of five rounds a runner was still alive after a 125 s wait, so those trials were warm (148 and 160 ms). They were left out and two cold trials were taken after 170 s.
- `use` is the time from the command to the printed id.

One switch tap, 5 taps each, a whole screen printed after the action against the change printed (the whole screen is what `see` prints). Lines and bytes of stdout.

| | Whole screen | Change |
| --- | ---: | ---: |
| iOS, Settings > General > Keyboard, Auto-Capitalization (24 elements) | 24 lines, 903 or 904 bytes | 2 lines, 64 bytes |
| Android, Settings > Network & internet > Data Saver (7 elements) | 7 lines, 522 or 523 bytes | 2 lines, 67 bytes |

- The change is the changed line and how many elements didn't change. The change is 93% smaller in bytes on iOS and 87% on Android here (903 to 64 and 522 to 67 bytes).

Download sizes, from the v0.5.0 release assets:

| Asset | Bytes | MiB |
| --- | ---: | ---: |
| `device_0.5.0_darwin_arm64.tar.gz` | 3,573,463 | 3.41 |
| `device_0.5.0_darwin_amd64.tar.gz` | 3,982,503 | 3.80 |
| `device_0.5.0_linux_arm64.tar.gz` | 3,208,269 | 3.06 |
| `device_0.5.0_linux_amd64.tar.gz` | 3,574,273 | 3.41 |

## First measurements

Settings runs on a MacBook Pro (Mac15,6). A tap counted only when the expected label appeared in a fresh snapshot.

| Tool | Device | Passed | Median | Slowest |
| --- | --- | ---: | ---: | ---: |
| Device | iPhone 18 Pro simulator | 3/3 | 0.903 s | 0.905 s |
| Device | Android emulator | 5/5 | 2.975 s | 3.000 s |
| Installed Nidus fork | Same Android emulator | 3/3 | 1.889 s | 1.889 s |

- iOS first open, including runner build and launch, took 7.604 s.
- Android UI tree capture took about 2 s. These runs predate the Android helper.
- Local Android Splito reached Appearance from Account and returned with Back. Fresh snapshots confirmed both screens. The expected `Accent` label was absent from the captured tree, so the combined tap reported `result_unseen`.

## Android helper measurements

2026-12-16, same emulator and Mac. Settings, tap "Network & internet" until "SIMs" is seen. 20 warm trials each, CLI process time included.

| Tool | Passed | Median | p95 | Slowest |
| --- | ---: | ---: | ---: | ---: |
| Device with helper | 20/20 | 0.370 s | 0.447 s | 0.450 s |
| Installed Nidus fork (0.21.45-nidus.1) | 20/20 | 0.532 s | 0.550 s | 0.580 s |
| Device before the helper | 20/20 | 2.983 s | 3.021 s | 3.022 s |

- No missed, stale or duplicate taps in any of the three runs.
- Device is one `call` with `expect`. The fork is `press` by label, then `wait text`.
- A warm `snapshot` call took 65 ms median (2.059 s before). The read inside the helper took 3 to 18 ms, depending on the screen.

## Session CLI measurements

2026-12-16, same Mac. Settings, 20 warm trials each, CLI process time included. Android: tap "Network & internet" until "SIMs" is seen. iOS: tap "General" until "About" is seen.

| Device | Passed | Median | p95 | Slowest | `see`, median |
| --- | ---: | ---: | ---: | ---: | ---: |
| Android emulator (Android 16, headless) | 20/20 | 0.356 s | 0.448 s | 0.450 s | 0.056 s |
| iPhone 18 Pro simulator (iOS 27.3) | 20/20 | 0.926 s | 0.949 s | 0.950 s | 0.128 s |

- No missed, stale or duplicate taps.
- `use android` was ready in 0.25 s.

### iOS runner start

Booted simulator, Xcode 27.3, time until Settings is open in a new reservation.

| Runner | Time |
| --- | ---: |
| Before: `xcodebuild test`, building each time | 7.2 s (13.2 s first run) |
| Embedded prebuilt archive | 3.0 s |
| Cached local build | 3.0 s |
| First use with no archive and no cache | 8.8 s |
| Embedded runner broken, falls back to the cache | 4.1 s |

- Two warm runs per row for the first three, one run for the last two.
- The archive is about 220 KB.

## Profile before the speed work

2026-12-16, same Mac. iPhone 18 Pro simulator (iOS 27.3, Xcode 27.3) and Android 16 emulator (headless), Settings. Medians, CLI process time included.

| Command | iOS | Android | n |
| --- | ---: | ---: | ---: |
| `use` | 2848 ms | 171 ms | 5 |
| `done` | 682 ms | 58 ms | 5 |
| `open`, app in front | 1356 ms | 1184 ms | 8 |
| `see` | 98 ms | 28 ms | 20 |
| `tap --expect` | 926 ms | 570 ms | 20 |
| `tap`, settled | 1435 ms | 767 ms | 10 |
| `tap` that changes nothing | 1659 ms | 1168 ms | 8 |
| `back` | 1431 ms | 540 ms | 20 |
| `scroll` | 3414 ms | 1308 ms | 10 |
| `shot` | 445 ms | 134 ms | 10 |
| `type`, empty search field | 2106 ms | n/a | 5 |

Where the time goes, from a temporarily instrumented build:

**iOS `tap --expect`, about 920 ms**

| Step | Time |
| --- | ---: |
| `app.state` | < 1 ms |
| `app.frame` | 20 to 26 ms |
| `tap()`: idle wait before the event | 1 ms |
| `tap()`: finding the point and sending the event | about 395 ms |
| `tap()`: idle wait after the event (the push animation) | 260 to 365 ms |
| `app.snapshot()` that sees the label | 65 to 85 ms |
| File IPC polling, per call to the runner | about 25 ms |

- The idle wait after the event is about 360 ms. After a tap that animates nothing it is 5 ms, and `tap()` takes 400 ms.

**iOS `use`, about 2.85 s**

| Step | Time |
| --- | ---: |
| `simctl list` to find the simulator | 110 ms |
| `xcodebuild test-without-building` until the test body runs | 2.7 s |
| First ready signal back to the CLI | 20 ms |

- `done` is 345 ms for xcodebuild to exit plus 285 ms to uninstall the runner and verify it.

**Other commands**

- iOS `scroll`: 1.4 s gesture, 1.58 s idle wait after it (deceleration), 0.4 s settling.
- A settled action costs the action plus 2 to 5 reads with a 150 ms pause between them. A tap that changes nothing waits out the full second: 1.2 s on iOS.
- Android `tap --expect`: 37 ms for `adb shell input tap`, then a read of about 90 ms, the 150 ms pause, and a read of 60 to 360 ms that waits for the transition's accessibility events to stop.
- Android `scroll`: 450 ms is the swipe.

## Tried and not kept

2026-12-16, same setup.

**Launching the runner with `simctl launch` instead of `xcodebuild`**

- It works, with `DYLD_FRAMEWORK_PATH` and `DYLD_LIBRARY_PATH` pointed at the simulator platform's XCTest.
- It isn't faster. Install and launch until the runner connects: 2.95 s median (n=6). `xcodebuild test-without-building` until the test body runs: 2.76 s median (n=5).
- With the app already installed it is still 2.7 s. The time is the runner app and XCTest starting up, not xcodebuild.

**Skipping XCTest's idle wait after a tap**

- It works, by overriding the private `-[XCUIApplicationProcess shouldSkipPostEventQuiescence]` during `tap()`.
- `tap --expect` went from 926 to 715 ms and `back` from 1431 to 862 ms.
- It breaks verified taps. The label is readable before the push animation ends, so the printed screen still lists the previous page's rows as refs, and the next `--expect` is refused because its label is "already on screen".
- 10 round trips into General and back with no pause between calls: 12/20 taps passed with the skip, 20/20 without it on the same code, 20/20 on the build from before this work.
- The idle wait is the push animation. A version that waits for the animation some other way waits just as long.
- The ordinary benchmark, which pauses between trials, passed 20/20 with the skip. Test changes to tap timing back to back.

## Limiting XCTest's idle wait

2026-12-27, iPhone 18 Pro simulator, 0.24.0 against a 3 s limit on each wait (1 s after one that ran out). Medians, CLI process time included, n=20 each, no failures and no half-pushed screens.

| Command | 0.24.0 | With the limit |
| --- | ---: | ---: |
| `tap` that changes a label | 0.94 s | 0.96 s |
| `tap` that pushes a page | 1.17 s | 1.17 s |
| `tap --expect` on the same push | 0.73 s | 0.74 s |
| `tap` General in Settings, `--expect About` | 0.96 s | 0.96 s |

- One tap in Settings took 1.94 s with the limit. The slowest without it took 1.00 s.
- A normal wait ends long before the limit, so this makes nothing faster in a healthy app.
- In an app with an endless animation: 10 s and a lost session before, 2.7 to 4.5 s after.

## Sending a tap without XCTest's snapshot

2026-12-27, iPhone 18 Pro simulator, Xcode 27.3, 0.27.1 against a tap that sends its own touch (`quickTap`). Four turns of 5 taps for each, in alternating order. Medians, CLI process time included, no failures.

| Command | n | 0.27.1 | Own touch |
| --- | ---: | ---: | ---: |
| `tap` that changes a label | 20 | 0.96 s | 0.92 s |
| `tap` that pushes a page | 20 | 1.18 s | 1.13 s |
| `tap` General in Settings | 20 | 1.54 s | 1.41 s |
| Splito's flow of 28 steps, 14 of them `tap` | 3 | 34.8 s | 32.2 s |

- Before each of its events XCTest reads the whole app again: 45 ms in a fixture, 122 ms in Settings, 157 ms in Splito. That read is what is gone, so an app with more on the screen gains more.
- Both waits for the app to be idle stay.
- The press is as long as XCTest's: 67 ms from down to up in the app, for both.

## Where a flow's taps spend their time

2026-12-27, iPhone 18 Pro simulator, 0.27.1, the 28-step Splito flow above. Its 14 taps take 19 of its 35 s.

| Part | Time |
| --- | ---: |
| Device making sure it taps the new screen | 5.9 s |
| XCTest | 5.8 s |
| Animations | 3.6 s |
| The app loading, and Device's reads | 2.9 s |
| The touches | 1.0 s |

- XCTest's part includes the read that 0.28.0 leaves out.
- Not worth skipping: XCTest's fixed 0.2 s pause. The animations are still running then.

## Where a session's time goes

2026-12-26, 57 saved sessions over 3 days, about 17 hours of device time, nearly all in one app.

| Part | Share |
| --- | ---: |
| Pauses over 30 s, device held but unused | 44% |
| Pauses of 2 to 30 s, mostly the agent deciding | 26% |
| Device working | 20% |
| Gaps under 2 s | 10% |

- Over a whole session, fewer pauses and fewer steps save the most. In a short, focused check, faster commands count too.

## Keys lost after a field empties

`taps Delete:x3 6 0 0` in a React Native field on Android left 0. When Backspace empties the field, the keyboard restarts and a key pressed then is lost.

| Gap between keys | Runs with a lost key |
| --- | ---: |
| 100 ms | 9 of 15 |
| 200 ms | none |

- The app does this, not Device.

## After the speed work

2026-12-16, same Mac, devices, app and commands as the profile above, at 2c16509. Medians, CLI process time included, 1 s between trials.

| Command | iOS before | iOS after | Android before | Android after | n |
| --- | ---: | ---: | ---: | ---: | ---: |
| `use` | 2848 ms | 3068 ms | 171 ms | 223 ms | 5 |
| `done` | 682 ms | 750 ms | 58 ms | 73 ms | 5 |
| `open`, app in front | 1356 ms | 1258 ms | 1184 ms | 1247 ms | 8 |
| `see` | 98 ms | 116 ms | 28 ms | 66 ms | 20 |
| `tap --expect` | 926 ms | 977 ms | 570 ms | 331 ms | 20 |
| `tap`, settled | 1435 ms | 1410 ms | 767 ms | 493 ms | 10 |
| `tap` that changes nothing | 1659 ms | 873 ms | 1168 ms | 401 ms | 8 |
| `back` | 1431 ms | 1216 ms | 540 ms | 516 ms | 20 |
| `scroll` | 3414 ms | 3403 ms | 1308 ms | 1263 ms | 10 |
| `shot` | 445 ms | 482 ms | 134 ms | 204 ms | 10 |
| `type`, empty search field | 2106 ms | 2270 ms | n/a | n/a | 5 |

- p95 for `see` / `tap --expect`: 119 / 998 ms on iOS, 70 / 382 ms on Android. No failed trials.
- Each `tap --expect` trial is General until About on iOS and Network & internet until SIMs on Android. The tap that changes nothing is on a screen title.
- `see` and `shot` on Android read slower than at the profile. It isn't the code: 89ecec9 reads in the same time on the same emulator boot (below).

**Android against 89ecec9**, interleaved on one emulator boot, 15 taps and 20 reads per round:

| Round | `tap --expect`, 89ecec9 | `tap --expect`, now | `see`, 89ecec9 | `see`, now |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 448 ms | 397 ms | 65 ms | 66 ms |
| 2 | 436 ms | 401 ms | 65 ms | 64 ms |
| 3 | 420 ms | 358 ms | 65 ms | 62 ms |

- The verified tap moves by 100 ms or more between runs, so compare builds interleaved, never against a number from another session.

**Back to back**, 10 round trips (20 verified taps) with no pause between calls:

| | Passed | Missed | Stale | Duplicate |
| --- | ---: | ---: | ---: | ---: |
| Android | 20/20 | 0 | 0 | 0 |
| iOS, Settings already used | 20/20 (2 runs) | 0 | 0 | 0 |
| iOS, Settings just launched | 19/20 (every run) | 0 | 0 | 0 |

- The one iOS failure was always the first push into General after a launch. Fixed afterwards, see below.

**First tap after a launch**, fixed 2026-12-16

- Cause: XCTest's idle wait after a tap ends before the animation has begun when the app is still loading the next screen, as on a first push. The new label is in the tree at once with its final frame, the Back button appears about 0.4 s later and the old rows leave after about 0.55 s. Frames don't move meanwhile, so waiting for equal reads doesn't detect it.
- Fix: reads that follow an action run XCTest's idle check after the snapshot, and read again if it had to wait.

| | Clean first tap, fresh launches | First tap, median | Warm verified tap, median of 3 interleaved runs of 20 |
| --- | ---: | ---: | ---: |
| Before | 0/10 | 0.70 s (wrong screen) | 891 ms |
| After | 10/10 | 1.27 s | 893 ms |

- Android doesn't use the check. Same round trips, two interleaved runs of 20 per build: 20/20 each, medians 353 and 326 ms before, 323 and 344 ms after.

**Owner killed with SIGKILL**, then `use` again:

| | New session ready | Old id refused |
| --- | ---: | --- |
| Android | 0.23 s | yes |
| iOS, after a short session | 4.2 s | yes |
| iOS, after a session that relaunched Settings 6 times | 23.6 s | yes |

- `xcodebuild` looks for crash reports for every app terminated during the test before it exits. `use` waited 20 s for that and gave up with "taken, cleaning up"; it now waits 60 s. The last row is with that change.

## Where XCTest startup goes

2026-12-16, same simulator. `xcodebuild test-without-building` with the prebuilt runner until the test body connects, runner uninstalled between launches. 10 launches, median 2.83 s (2.73 to 3.59). Split at timestamps in the simulator's unified log (`xcrun simctl spawn <udid> log show --info --debug`); the two loading steps confirmed with `sample` on the runner.

| Step | Median | Range | Ours to remove? |
| --- | ---: | ---: | --- |
| xcodebuild starts, until it asks to install | 698 ms | 678 to 717 | only by dropping xcodebuild |
| Install the runner app | 105 ms | 97 to 156 | yes, by leaving it installed |
| Launch request, until the process exists | 38 ms | 35 to 54 | no |
| dyld loads the runner and XCTest, until XCTest runs | 539 ms | 531 to 631 | partly (search paths) |
| testmanagerd handshake (15 ms) and switching accessibility on for the whole simulator | 372 ms | 367 to 382 | not without a simulator setting |
| Runner dlopens UIKit's accessibility bundles | 921 ms | 882 to 1624 | partly (search paths) |
| Test discovery, screen recording start, into the test body | 125 ms | 121 to 159 | little |

- No fixed sleep or retry stood out. testmanagerd answers within 15 ms. The time is process startup work. The two big in-process steps are mostly dyld loading libraries.
- The xctestrun file sets `DYLD_FRAMEWORK_PATH` and `DYLD_LIBRARY_PATH` to two directories each, so dyld tries both before the normal location for every one of the hundreds of libraries it loads, including all the accessibility bundles.

Throwaway experiments on the xctestrun file, 5 launches each:

| Change | Until test body | dyld step | Accessibility bundles |
| --- | ---: | ---: | ---: |
| None (n=10) | 2830 ms | 539 ms | 921 ms |
| Remove `libRPAC` and the `PERFC_*` diagnostics | 2788 ms | 551 ms | 896 ms |
| Keep only the platform directory in both paths | 2561 ms | 477 ms | 730 ms |
| Replace both with `DYLD_FALLBACK_*_PATH` (searched last) | 2427 ms | 429 ms | 573 ms |
| Remove both | crashes, XCTest isn't found | | |

- The fallback paths, built into a throwaway binary and run as `device use ios`, interleaved with HEAD: 2964 and 2951 ms before, 2477 and 2456 ms after (5 runs each). `see`, verified taps and 20/20 round trips worked on it.

**Fallback search paths are in.** Measured as built, `device use ios` interleaved with the commit before it, 7 runs each, embedded runner:

| | Median | Range |
| --- | ---: | ---: |
| Before | 2955 ms | 2759 to 3036 |
| With fallback paths | 2462 ms | 2348 to 2707 |

- About 0.49 s (17%). The cached runner starts in the same 2.45 s (2 runs), and the cached xctestrun file is left as Xcode wrote it.
- `type` and 20/20 back-to-back verified taps work on it.
- What to recheck on a new Xcode is in [AGENTS.md](../AGENTS.md).

Options, not implemented:

- **Leave the runner installed between sessions.** At most 0.1 s, plus some of the 0.29 s uninstall in `done`. Costs the current guarantee that a released simulator has nothing of ours on it.
- **Drop xcodebuild.** Already measured as no faster (see "Tried and not kept"), and it adds private launch details.
- **Keep accessibility on.** Up to 0.37 s, but it's a persistent simulator setting that changes how apps under test run.
- **Keep a runner warm across sessions.** Removes nearly all 2.8 s from a repeat `use`. It's a design change: a process outliving `done`, against one owner per device and clean release.

## The read before an unverified action

Measured 2026-12-17 against the previous release, on the same Mac, simulator and emulator, with a small native test app (a button that opens an alert, then its OK button). Two interleaved rounds of 8 per binary, medians.

| Step | iOS before | iOS after | Android before | Android after |
| --- | ---: | ---: | ---: | ---: |
| `tap --expect` | 0.67 s | 0.70 s | 0.23 s | 0.22 s |
| `tap` without `--expect` | 0.90 s | 1.03 s | 0.29 s | 0.30 s |

- A tap without `--expect` reads the screen once more before it is sent, which is what the extra iOS time is.
- The iOS numbers also include the check for a system dialog on every command.

## Warm iOS runner

2026-12-17, same Mac and simulator, Xcode 27.3, embedded runner. CLI process time included. Cold trials start with no runner; warm trials start 1 s after a `done`. 5 rounds of one cold and three warm.

| | Cold, median (n=5) | Warm, median (n=15) | Warm, range |
| --- | ---: | ---: | ---: |
| `use ios` | 2343 ms | 43 ms | 12 to 48 ms |
| `use ios`, then `open` Settings | 2924 ms | 591 ms | 524 to 600 ms |

- `done` with the runner kept takes 19 ms median (n=20). Releasing it took about 750 ms.
- A runner nobody takes is gone 2 minutes after `done`, with nothing left installed. Measured: 122 s.
