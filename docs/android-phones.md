# Android phones: what to check before merging

Phone support is on the `android-phones` branch. It was written without a phone: unit tests with a fake adb pass, the emulator checks below pass, and nothing has run on hardware.

## Build it

```sh
git fetch origin
git worktree add ../device-phone-test origin/android-phones
cd ../device-phone-test
go build -o /tmp/device-phone ./cmd/device
alias dp=/tmp/device-phone
```

## Setting a phone up

1. On the phone, open Settings > About phone and tap Build number seven times.
2. In Developer options, turn on USB debugging.
3. On Xiaomi, Redmi and POCO, also turn on "USB debugging (Security settings)". Without it the phone refuses taps and typing from adb.
4. Plug the phone in with a data cable, unlock it and tap Allow on the "Allow USB debugging?" prompt.
5. Run `device use android --as <name>`. With an emulator running too, or more than one phone, it lists them and you pick one with `android:<serial>`. A phone on wireless debugging is only used when named by its serial.

Using one:

- It's your real phone: a session can open any app and tap anything in it. There is no allowlist.
- While the screen is off or locked, reads and actions say so and nothing is sent. Turn on "Stay awake" in Developer options for longer sessions.
- If the cable comes out, an action that was under way is `outcome_unknown`. Plug it in, run `done` and reserve again.
- Other accessibility services, such as TalkBack, are paused until `done`.
- `react` needs the phone to reach Metro: `adb -s <serial> reverse tcp:8081 tcp:8081`.

## On the phone, in order

Set the phone up as in [Setting a phone up](#setting-a-phone-up). Close any emulator for steps 1 to 14.

1. **Unauthorized.** In Developer options tap "Revoke USB debugging authorisations", replug, don't tap Allow. `dp use android --as test` should say to unlock the phone and tap Allow.
2. **Reserve.** Tap Allow (tick "Always allow"). Note whether auto-rotate is on. `id=$(dp use android --as test)` should print an id within a few seconds.
3. **Open.** `dp $id open com.android.settings` should print Settings' rows. Auto-rotate must be as it was.
4. **Tap and back.** `dp $id tap <ref of a row>`, then `dp $id back`. Each should print the new screen.
5. **Scroll.** `dp $id scroll down`, then `dp $id scroll up`.
6. **Type.** Tap Settings' search, `dp $id see`, then `dp $id type <field ref> wifi`. The field should read `wifi`.
7. **Hold and swipe.** `dp $id hold <ref>` on something with a long-press menu. `dp $id swipe left` on a pager or the launcher.
8. **Screen off.** Press the power button. `dp $id see` and `dp $id back` should both say the screen is off. Nothing should happen on the phone.
9. **Locked.** Wake it, stay on the lock screen. `dp $id see`, `dp $id back` and `dp $id open com.android.settings` should say it's locked. No app should open behind the lock. Unlock and `dp $id see` should work again in the same session.
10. **Permission prompt.** In any app, trigger a camera or location prompt. `dp $id see` should start with a `system-dialog` line. Tap Deny by ref.
11. **Shot, logs, perf.** `dp $id shot`, `dp $id logs`, `dp $id perf`.
12. **Recording.** `dp $id record start`, scroll, `dp $id record stop`. The mp4 should play.
13. **Cable out.** `dp $id record start`, then pull the cable. `dp $id see` should say the phone is disconnected. `dp $id done` should return, and `dp` should show nothing reserved.
14. **Cable back.** Replug. `adb shell 'ps -A | grep -E "screenrecord|nidus"'` should show nothing (if it does, note it, then continue). `id=$(dp use android --as test)` should work, and `adb shell ls /data/local/tmp` should have no `nidus-device-record-*.mp4`. `dp $id done`.
15. **Two devices.** Start the emulator too. `dp use android --as test` should list both with model names. `dp use android:<phone serial> --as test` should reserve the phone.
16. **A dev build, if handy.** `adb -s <serial> reverse tcp:8081 tcp:8081`, open the app, `dp $id react`.

## Checked on an emulator

On API 36. The phone paths were run by reaching the emulator over `adb connect 127.0.0.1:5555`, since any serial not starting with `emulator-` is a phone.

- The lock check works from a shell-user `app_process` (`Display.getState()` and `IWindowManager.isKeyguardLocked()`). With the screen off, and again behind a PIN lock, `see`, `back`, `open`, `scroll`, `hide-keyboard` and `install` were refused. `relaunch` was refused while locked. The same session worked after unlocking.
- `record start` and `record stop` with the phone's recording script.
- `adb disconnect` during a recording: `see` says the phone is disconnected, `done` returns, the recorder on the device stops (so `trap '' HUP` does its job over TCP) and the helper exits. The next reservation deletes the video left on the device.

## Unverified without hardware

- The lock check on manufacturer builds. If the hidden call fails, everything is refused with "whether the phone is locked could not be checked".
- Always-on display counts as screen off.
- UiAutomation connects and reads trees on manufacturer builds (One UI, HyperOS, ColorOS, Funtouch).
- Input injection works as the shell user on manufacturer builds, and Xiaomi's refusal contains `INJECT_EVENTS` (the Security settings hint depends on that).
- `cmd package resolve-activity` plus `am start -n` opens apps the way the launcher does, including apps with several launcher icons.
- Permission prompt owners `com.lbe.security.miui`, `com.coloros.securitypermission`, `com.oplus.securitypermission` and `com.vivo.permissionmanager` are from memory of those systems. Other manufacturers may use other packages, and a prompt drawn by SystemUI is not marked.
- A foreground window owned by package `android` is treated as a system dialog. Manufacturers may own ordinary screens that way.
- The fallback to `screenrecord`'s default 3 minute limit where a manufacturer refuses `--time-limit 0`.
- A real cable pull. After one, adb should end the helper's and the recorder's `adb shell` as promptly as it does after `adb disconnect` (the Mac-side lock is held until it does).
- `logcat --uid`, `dumpsys gfxinfo`, `dumpsys meminfo` and `/proc/<pid>/stat` for another app are readable by the shell user on manufacturer builds.
- The default display is the one in use. Foldables, external displays, work profiles and secondary users are untested.
- Tap margins (32 px) and scroll and swipe distances suit phone densities and gesture navigation.
- `adb devices -l` on macOS prints `model:` for USB phones, and USB serials never contain `:` or `._adb`.
- React Native reports the phone to Metro under a name starting with `ro.product.model`.

## Emulator regression check

Passed on `emulator-5554` after the rebase: `open`, verified `tap --expect`, a switch's `off → on` diff, `type`, `scroll`, `back`, `hide-keyboard`, `install` over itself, a permission prompt, `record` (also with the runner SIGKILLed, which keeps the video and frees the emulator), `logs`, `perf`, `done`. `use android` with one emulator and no phone takes 0.2 s, the same as main.

Not rerun: `hold`, `swipe`, `shot`, `react`.
