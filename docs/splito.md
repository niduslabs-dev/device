# Device on Splito

Can Device replace the agent-device fork for Splito work? Tested 2026-12-16.

## Verdict

- **Not yet as the default. Usable today for looking around and tapping through the app.**
- The whole read-mostly flow passed on both platforms, 3/3, with no refs or screens fixed up by hand.
- What blocks the switch: no typing on Android, iOS can't replace text in Splito's fields, and a ref under another view taps the wrong thing without a word. See the ranked list.

## Setup

- MacBook Pro (Mac15,6), iPhone 18 Pro simulator (iOS 27.3, Xcode 27.3), Android 16 emulator (headless).
- Splito dev client on the local stack, signed in as seeded Jatin.
- Device at 4b75a03. agent-device 0.21.45-nidus.1.
- One tool on a device at a time. 3 runs of the flow per tool and platform, 1 s between steps.
- A Device step is one command, which prints the new screen (`tap --expect` for taps).
- A fork step is `press`, `back`, `scroll` or `fill` with `--settle`, which prints a diff, plus `wait text` when the diff didn't show the expected text.
- Times are medians in seconds, CLI process time included. Three runs is enough to see failures and rough speed, not small differences.

## The flow

| Step | iOS Device | iOS fork | Android Device | Android fork |
| --- | ---: | ---: | ---: | ---: |
| Start to first screen, cold | 3.1 | 1.9 | 0.8 | 2.2 |
| Groups tab | 2.19 | 0.61 | 0.28 | 1.10 |
| Open a group | 1.05 | 1.41 | 1.05 | 1.36 |
| Open an expense | 1.13 | 1.53 | 1.15 | 1.18 |
| Back to the group | 1.35 | 2.37 | 0.95 | 1.21 |
| Scroll down | 3.44 | 1.56 | 1.98 | 1.26 |
| Back to Groups | 1.30 | 2.41 | 1.08 | 1.06 |
| Account | 1.03 | 1.42 | 0.99 | 1.15 |
| Appearance | 0.97 | 1.40 | 1.10 | 1.20 |
| Back to Account | 1.15 | 2.12 | 0.93 | 1.08 |
| Back to Groups | 1.24 | 2.19 | 1.04 | 1.03 |
| Activity tab | 2.49 | 0.62 | 0.91 | 1.29 |
| Search tab | 2.27 | 1.17 | | |
| Type in search | 1.98 | 2.44 | | |
| Clear search | 0.53 | 1.04 | | |
| Friends tab | 2.26 | 1.05 | 0.39 | 1.15 |

- **Worked:** every step, 3/3, with both tools on both platforms.
- **One exception, fork:** `fill 'label="Friends, groups, or expenses"'` matched nothing 3/3 on iOS. Each run needed `snapshot -i` and a ref (included in its time).
- **One exception, Device:** the search field wasn't listed at all until 4b75a03, found by this flow.
- **Cold:** the fork's daemon was stopped or new. Later fork sessions on a running daemon start in 0.3 to 0.8 s.
- **Speed:** Device is faster on pushes and Back. It is slower on iOS tab switches (XCTest waits about 1.5 s on the native tab bar, the same before and after the animation fix) and on scrolls.

## Where Device failed or misled

Ranked by how badly it would block an agent.

1. **No typing on Android.** Any form, search or sign-in needs another tool, and the other tool can't connect until the Device session is released.
2. **A ref under another view taps that view.** Scroll Goa Trip 2026 once: `Open Petrol for the scooters` is listed, but its centre is under the floating Add expense button. `tap` opened the Add an expense sheet and printed it as a normal result. Nothing says the tap missed. The fork does the same with the row under that button.
3. **A ref under the keyboard taps a key.** With the search field focused, the tab bar is still listed. `tap` on `Friends` pressed the Emoji key. The fork refuses this and says to hide the keyboard.
4. **`type` can't replace text in Splito's fields on iOS.** It looks for a button called `Clear text`; Splito's is `Clear search`. It taps the field, which opens the edit menu, then fails as `outcome_unknown` although nothing was typed. The fork's `fill` replaces the text.
5. **One settled tap printed the screen from before the tap (Android).** `tap` on a group row, without `--expect`, printed the Groups list unchanged. The tap had worked and the next command was on the group. Seen once, not reproduced in 8 more tries, 3 of them after a force stop. An agent would likely tap again.
6. **Nothing to wait with.** There is no `wait <text>`, and `--expect` exists only on `tap`. After a slow load, `back` or `type`, an agent has to poll `see`.
7. **No way to do several everyday things:** open a `splito://` link, relaunch or stop the app, dismiss the keyboard, long press, swipe sideways, read logs. Splito work uses deep links constantly.
8. **Different rows can print as the same line.** Goa has two `Open Club entry at Tito’s` rows with different payers and amounts. On iOS the row's label is all there is, so the two lines differ only by ref. Splito's labels are the cause (no amount or payer on iOS), but the output gives no hint, such as position.
9. **Android tabs look like titles.** The Friends screen's title and its Friends tab both print as `other  "Friends"`. Picking the first match taps the title. There is no selected state either.
10. **Screens are long.** Every command prints the full screen: about 90 lines on an Android group, with each row's texts repeated under its button, and every key when the iOS keyboard is up. The fork prints a diff after an action.

Not tested: system alerts and permission dialogs, sheets with their own scroll, pull to refresh, anything that saves data.

## Splito's side

Not fixed here, listed for when Splito is next open.

- Expense rows on iOS are labelled `Open <name>` only, without payer or amount, so no tool can read a row's money.
- The search field's clear button is `Clear search`, which is fine for people and is why item 4 above bites.
