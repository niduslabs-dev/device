# Device on Splito

Can Device replace the agent-device fork for Splito work? Tested 2026-12-16.

## Verdict

- **Yes, as the default for driving Splito's screens.** Reading, tapping, typing, waiting and deep links pass on both platforms.
- Keep the fork for what Device doesn't do, listed under What's missing.
- One tool per device at a time. Release the Device session (`done`) before using the fork or Maestro.

## Setup

- MacBook Pro (Mac15,6), iPhone 18 Pro simulator (iOS 27.3, Xcode 27.3), Android 16 emulator (headless, booted without a hardware keyboard so Gboard shows its full keyboard).
- Splito dev client on the local stack, signed in as seeded Jatin.
- Device at a7c18e9. agent-device 0.21.45-nidus.1.
- 3 runs of the flow per tool and platform, 1 s between steps. Device and the fork were timed in separate runs, so compare roughly.
- A Device step is one command, which prints the new screen (`tap --expect` for most taps).
- A fork step is `press`, `back`, `scroll` or `fill` with `--settle`, plus `wait text` when its diff didn't show the expected text.
- Times are medians in seconds, CLI process time included.

## The flow

| Step | iOS Device | iOS fork | Android Device | Android fork |
| --- | ---: | ---: | ---: | ---: |
| Start to first screen | 2.9 | 1.9 | 0.8 | 2.2 |
| Groups tab | 2.21 | 0.61 | 0.32 | 1.10 |
| Open a group | 1.12 | 1.41 | 1.04 | 1.36 |
| Open an expense | 1.12 | 1.53 | 1.17 | 1.18 |
| Back to the group | 1.35 | 2.37 | 0.94 | 1.21 |
| Scroll down | 3.45 | 1.56 | 2.00 | 1.26 |
| Back to Groups | 1.32 | 2.41 | 1.07 | 1.06 |
| Account | 1.04 | 1.42 | 0.97 | 1.15 |
| Appearance | 1.26 | 1.40 | 1.44 | 1.20 |
| Back to Account | 1.19 | 2.12 | 0.86 | 1.08 |
| Back to Groups | 1.24 | 2.19 | 1.00 | 1.03 |
| Activity tab | 2.51 | 0.62 | 0.89 | 1.29 |
| Search tab | 2.56 | 1.17 | 1.11 | |
| Type in search | 2.06 | 2.44 | 0.53 | |
| Replace it with `दाल ₹90` | 3.67 | | 0.56 | |
| Clear search | 0.84 | 1.04 | 0.64 | |
| Friends tab | 2.20 | 1.05 | 0.28 | 1.15 |
| `wait` for a label already there | 0.11 | | 0.19 | |
| Deep link to Groups | 2.15 | | 1.06 | |

Every step passed 3/3 on both platforms.

## Also checked in the flow

| Case | iOS | Android |
| --- | --- | --- |
| Tap a Goa row under Add expense | Refused, names the button, 3/3 | Refused, names the button, 3/3 |
| Tap the Friends tab with the keyboard up | Refused, says keyboard, 3/3 | Tabs aren't listed, 3/3 |
| `wait` for a label that never comes | Exit 1 with the screen, 3/3 | Exit 1 with the screen, 3/3 |

On Android, a row partly under the full keyboard is listed and refused too (checked by hand).

## What's missing

- Long press, sideways swipe, relaunching or stopping an app, logs.
- Dismissing the keyboard, unless the app has a button for it (Splito's search does).
- The keyboard's keys as refs on Android. Use `type`.
- System alerts and permission dialogs, sheets with their own scroll and pull to refresh are untested.

## Where it can still mislead

- A view on top that isn't a control isn't detected as cover.
- One settled tap on Android once printed the screen from before the tap. Not reproduced. `--expect` avoids it.
- Different rows can print as the same line (Goa has two `Open Club entry at Tito’s` on iOS).
- Android tabs print like titles: the Friends title and the Friends tab are both `other  "Friends"`. Take the last match.
- Every command prints the full screen, about 90 lines on an Android group.

## Splito's side

- Expense rows on iOS are labelled `Open <name>` only, without payer or amount, so no tool can read a row's money.
