# Device measurements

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
