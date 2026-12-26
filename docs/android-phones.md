# Android phones (experimental)

Phones over USB or Wi-Fi are supported, experimentally, from Android 13 (API 33). Tested on a Pixel 7a (Android 17 beta), and in part on a OnePlus Nord CE (Android 13, OxygenOS): reading, tapping, typing, scrolling, `back`, `home`, `open`, `install`, screenshots, `logs`, `perf`, recording through scrcpy, `--frames`, `--trace`, and refusing while the screen is off or locked. Other manufacturers' builds are untested.

## Build it

```sh
go build -o /tmp/device-phone ./cmd/device
alias dp=/tmp/device-phone
```

## Setting a phone up

1. On the phone, open Settings > About phone and tap Build number seven times.
2. In Developer options, turn on USB debugging.
3. On Xiaomi, Redmi and POCO, also turn on "USB debugging (Security settings)". Without it the phone refuses taps and typing from adb.
4. Plug the phone in with a data cable, unlock it and tap Allow on the "Allow USB debugging?" prompt.
5. Run `device use android --as <name>`. With an emulator running too, or more than one phone, it lists them and you pick one with `android:<serial>`. A phone on Wi-Fi is marked `(Wi-Fi)`. A phone on both USB and Wi-Fi is listed once, by USB.

Over Wi-Fi instead of a cable (same network as the Mac):

1. On the phone, Developer options > Wireless debugging > Pair device with pairing code.
2. On the Mac, `adb pair <ip:port> <code>` with the address and code it shows.
3. Run `device use android --as <name>`. adb usually connects on its own after pairing; if it doesn't, `adb connect <ip:port>` with the address on the Wireless debugging screen.

Using one:

- It's your real phone: a session can open any app and tap anything in it. There is no allowlist.
- While the screen is off or locked, reads and actions say so and nothing is sent. Only a setting changed with `set` is still put back. Turn on "Stay awake" in Developer options for longer sessions.
- If the cable comes out or Wi-Fi drops, an action that was under way is `outcome_unknown`. Reconnect, run `done` and reserve again.
- `device trail` saves nothing from a phone unless you turn it on for that phone. An emulator's sessions are saved by default.
  - `device trail on android:<serial>` turns it on, with the phone connected. It goes by the phone's own serial number, so it counts over USB and Wi-Fi. `use` then says that the session is saved.
  - `device trail off android:<serial>` turns it off, also for a session that is running. Sessions saved earlier stay until they are 3 days old.
  - Saved screens can hold private things, such as messages. They stay on this computer.
- A phone on a second adb server works too: `ANDROID_ADB_SERVER_PORT=5038 device use android:<serial> --as <name>`. Only `use` needs the port. The session keeps it.
- Other accessibility services, such as TalkBack, are paused until `done`.
- Some phones don't let adb run Android's `screenrecord`. `record` then uses [scrcpy](https://github.com/Genymobile/scrcpy) 2.5 or newer from your PATH. Install it yourself: `brew install scrcpy`, or on Linux see its [guide](https://github.com/Genymobile/scrcpy/blob/master/doc/linux.md). Run `use` after installing it.
- `tap <ref> --frames` reports how long the opened app took for each frame in the 1.8 s after the tap.
  - A frame is late when it missed the deadline Android gave it. That can be longer than one refresh, so a frame of 20 ms at 60 Hz may be on time. Frames held up behind a slow one can be late too.
  - The longest frame counts from when it was due, so it includes the wait for a busy app. Perfetto's frames start after that wait.
  - When that wait was 2 ms or more, the line says how long it was. `--json` has any known wait as `longest_wait_ms`. If Android doesn't give a usable time, it is left out.
  - Frames already under way at the tap, and ones Android marks as not normal (such as a window's first), are listed apart and not counted.
  - A window that closes during the 1.8 s takes its frames with it.
  - A display over 60 Hz that animates all the time can draw more than the 120 frames Android keeps per window. The output then says the first ones are missing.
- `tap <ref> --trace <file>` saves a Perfetto trace of the tap on this computer. Open it at https://ui.perfetto.dev
  - It covers scheduling, binder, frames and the app's own trace sections. Android shows an app's own sections only if it is debuggable or profileable.
  - It holds at most the last 64 MB of events, and saving it over Wi-Fi can take several seconds.
- `react` needs the phone to reach Metro: `adb -s <serial> reverse tcp:8081 tcp:8081`.

## Checklist for a new phone

Set the phone up as in [Setting a phone up](#setting-a-phone-up). Close any emulator for steps 1 to 14.

1. **Unauthorized.** In Developer options tap "Revoke USB debugging authorisations", replug, don't tap Allow. `dp use android --as test` should say to unlock the phone and tap Allow.
2. **Reserve.** Tap Allow (tick "Always allow"). Note whether auto-rotate is on. `id=$(dp use android --as test)` should print an id within a few seconds.
3. **Open.** `dp $id open com.android.settings` should print Settings' rows. Auto-rotate must be as it was.
4. **Tap and back.** `dp $id tap <ref of a row>`, then `dp $id back`. Each should print the new screen.
5. **Scroll.** `dp $id scroll down`, then `dp $id scroll up`.
6. **Type.** Tap Settings' search, `dp $id see`, then `dp $id type <field ref> wifi`. The field should read `wifi`.
7. **Hold and swipe.** `dp $id hold <ref>` on something with a long-press menu. `dp $id swipe left` on a pager or the launcher.
   - `dp $id swipe down` in an app that pulls to refresh should refresh and not open the notification shade.
   - `dp $id swipe down <ref>` on a sheet's title should close the sheet.
   - `dp $id stop` should close the app. With the phone locked it should say so and close nothing.
8. **Screen off.** Press the power button. `dp $id see` and `dp $id back` should both say the screen is off. Nothing should happen on the phone.
9. **Locked.** Wake it, stay on the lock screen. `dp $id see`, `dp $id back` and `dp $id open com.android.settings` should say it's locked. No app should open behind the lock. Unlock and `dp $id see` should work again in the same session.
10. **Permission prompt.** In any app, trigger a camera or location prompt. `dp $id see` should start with a `system-dialog` line. Tap Deny by ref.
11. **Shot, logs, perf.** `dp $id shot`, `dp $id logs`, `dp $id perf`.
12. **Recording.** `dp $id record start`, scroll, `dp $id record stop`. The mp4 should play.
13. **Cable out.** `dp $id record start`, then pull the cable. `dp $id see` should say the phone is disconnected. `dp $id done` should return, and `dp` should show nothing reserved.
14. **Cable back.** Replug. `adb shell 'ps -A | grep -E "screenrecord|nidus"'` should show nothing (if it does, note it, then continue). `id=$(dp use android --as test)` should work, and `adb shell ls /data/local/tmp` should have no `nidus-device-record-*.mp4`. `dp $id done`.
15. **Two devices.** Start the emulator too. `dp use android --as test` should list both with model names. `dp use android:<phone serial> --as test` should reserve the phone.
16. **A dev build, if handy.** `adb -s <serial> reverse tcp:8081 tcp:8081`, open the app, `dp $id react`.
17. **Frame times.** Open an app and animate something, then:
    - `dp $id tap <ref> --frames` on a row that opens a new screen: it should count frames and name the display's real rate (Developer options > Show refresh rate).
    - Tap something known to freeze for about 100 ms: the longest frame should be about that long, and counted as late. If the freeze held the frame up, the line should also say how long the app was busy before starting.
    - Scroll-like animations that look smooth should have few or no late frames, and none with an unknown deadline.
    - Tap a control on a still screen, wait 5 s, tap it again: the first frame should start within about 50 ms of the tap. Android 13's source says a frame after a skipped one can be missing from the list after a stats reset. We don't reset, so none should be missing.
    - `dp $id perf` before and after: its count should keep growing.
18. **Trace.** `dp $id tap <ref> --trace /tmp/tap.pftrace --frames` should print the frames, the trace's path and the screen.
    - The file should open at https://ui.perfetto.dev and show the tap and the app's threads.
    - `adb shell ls /data/misc/perfetto-traces` should have no `nidus-device-trace-*`, and `adb shell pidof perfetto` should print nothing.
    - Run it again and pull the cable right after the tap. `dp $id done`, replug, `use` again, and repeat the two checks.

19. **Appearance and text size.** Turn on a dark theme schedule with your own times, and note the font size.
    - `dp $id set appearance dark`, then `light`, then `dp $id set text-size accessibility`. Each should show on the phone.
    - Lock the phone. `dp $id set appearance dark` should say it's locked. `dp $id done` should still put back the schedule, its times and the font size.

20. **Quick taps.** Open an app with a number field, such as a calculator or a timer, and focus the field if it has one.
    - `dp $id taps 4 5 0 1 2 0`, then again with `--gap 30ms`. Every key should land once and in order, and the measured gap should be close to the one asked.
    - On the phone's own keyboard the keys go by label. The output shouldn't say `sent as key presses` while the keyboard shows its keys.
    - Lock the phone during a run of 50 taps. It should stop and say after which tap.

## Checked on a phone

Pixel 7a, Android 17 beta (`lynx_beta`), over USB, 2026-12-18. Passed:

| Step | Result |
|---|---|
| 1 Unauthorized | 0.03 s |
| 2 Reserve | 0.7 s |
| 3 Open | Settings resumes its last page; auto-rotate stayed off |
| 4 Tap and back | passed |
| 5 Scroll | passed |
| 6 Type | passed |
| 7 Hold and swipe | launcher long-press menu; launcher pages |
| 8 Screen off | `see`, `back`, `open`, `scroll`, `hide-keyboard` refused, about 0.1 s |
| 9 Locked | refused, nothing opened behind the lock; worked after unlock, same session |
| 10 Permission prompt | Splito's notifications prompt is the first `system-dialog` line; Don't allow by ref; "The system dialog is gone" |
| 11 Shot, logs, perf | passed |
| 12 Recording | 4.7 s mp4, 134 frames, plays |
| 13 Cable out | `see` says disconnected in 0.1 s; `done` 0.2 s; nothing reserved |
| 14 Cable back | recorder and helper gone from the phone; next reservation deleted the old video; `use` 0.97 s |
| 15 Two devices | lists `Pixel 7a` and `sdk gphone64 arm64`; `android:<serial>` reserves the phone; `see` and `done` work |
| 16 Dev build | skipped |

Verified on that phone:

- The lock check (it needs Android 16's service-registry path).
- UiAutomation and input injection as the shell user.
- `cmd package resolve-activity` plus `am start -n` opens apps.
- A real cable pull ends the helper and the recorder.
- `logcat --uid`, `dumpsys gfxinfo` and `dumpsys meminfo`.
- `screenrecord --time-limit 0`.

## Known issues

- A sideways `swipe` on a list that doesn't scroll sideways clicks the row under it. Android treats a drag that stays inside a full-width row as a click; a finger does the same. When that opens another window of the same app, the output starts with a line that says so. A new screen in the same window (most React Native apps) isn't caught. Ending the swipe with a cancel instead of a lift stops the click, but pagers and the launcher feed then snap back.

## Checked on an emulator

On API 36. The phone paths were run by reaching the emulator over `adb connect 127.0.0.1:5555`, since any serial not starting with `emulator-` is a phone.

- The lock check from a shell-user `app_process`. With the screen off, and again behind a PIN lock, `see`, `back`, `open`, `scroll`, `hide-keyboard` and `install` were refused. `relaunch` was refused while locked. The same session worked after unlocking.
- `record start` and `record stop` with the phone's recording script.
- `adb disconnect` during a recording: `see` says the phone is disconnected, `done` returns, the recorder on the device stops and the helper exits. The next reservation deletes the video left on the device.

## Unverified

- `device trail` on a phone. Reading the serial number over USB and Wi-Fi is covered by unit tests with a stand-in adb only.
- Picking a phone on Wi-Fi without naming it, and listing a phone on USB and Wi-Fi once, are covered by unit tests only.
- Recording with scrcpy after the cable or Wi-Fi drops. Starting, stopping and `done` while recording work on a OnePlus Nord CE with scrcpy 5.1.
- `stop` and `swipe up|down` on a phone, whether the swipe is long enough to refresh there included.
- `set` on a phone. That a dark theme schedule keeps its times is not checked anywhere, and a manufacturer may keep its own dark theme or font setting.
- `tap --frames` on a phone. The meaning of the columns, deadlines and flags, the 120 frame list, the shared clock, the wait for a busy main thread and the wait before the longest frame come from the source of Android 13 and 16.
- `tap --trace` on a phone. That the shell user may trace every source in the config, and that `--background-wait` works as in Android 13's source.
- The lock check on manufacturer builds. If the hidden call fails, everything is refused with "whether the phone is locked could not be checked".
- Always-on display counts as screen off.
- UiAutomation connects and reads trees on manufacturer builds (One UI, HyperOS, ColorOS, Funtouch).
- Input injection works as the shell user on manufacturer builds, and Xiaomi's refusal contains `INJECT_EVENTS` (the Security settings hint depends on that).
- Opening apps with several launcher icons.
- Permission prompt owners `com.lbe.security.miui`, `com.coloros.securitypermission`, `com.oplus.securitypermission` and `com.vivo.permissionmanager` are from memory of those systems. Other manufacturers may use other packages, and a prompt drawn by SystemUI is not marked.
- A foreground window owned by package `android` is treated as a system dialog. Manufacturers may own ordinary screens that way.
- The fallback to `screenrecord`'s own 3 minute limit where a manufacturer refuses `--time-limit 0`, and what `record start` and `record stop` say about it. The full 3 minutes haven't been waited out anywhere.
- `logcat --uid`, `dumpsys gfxinfo`, `dumpsys meminfo` and `/proc/<pid>/stat` for another app on manufacturer builds.
- The default display is the one in use. Foldables, external displays, work profiles and secondary users are untested.
- Tap margins (32 px) and scroll and swipe distances on other densities.
- React Native reports the phone to Metro under a name starting with `ro.product.model` (`react` on a phone is untested).

## Emulator regression check

Passed on `emulator-5554` after the rebase: `open`, verified `tap --expect`, a switch's `off → on` diff, `type`, `scroll`, `back`, `hide-keyboard`, `install` over itself, a permission prompt, `record` (also with the runner SIGKILLed, which keeps the video and frees the emulator), `logs`, `perf`, `done`. `use android` with one emulator and no phone takes 0.2 s, the same as main.

Not rerun: `hold`, `swipe`, `shot`, `react`.
