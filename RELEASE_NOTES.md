# Release notes

## 0.17.0

- Fixed: on the iPhone simulator, every session recorded the simulator's screen to a video file on this Mac, without saying so: about 28 MB a minute in one session, and about 50 while scrolling without pause. Now nothing is recorded unless you ask with `device record`. Android was not affected.
- Why: Xcode's test tool, which device uses to drive the simulator, records the screen by default. It has done so for every version of device since the first, 0.1.0 (16 December 2026).
- What is in the videos: whatever was on the simulator's screen, including anything typed where it could be seen.
- When they stayed: after a clean end the video was deleted once the runner stopped, about 2 minutes after `done`. We saw it stay after a session that used `relaunch`, and after one whose simulator was shut down. There may be other cases. On one Mac 11 GB had built up.
- This update does not delete old videos, because Xcode keeps the ones from your own UI tests in the same folder. To find the folders, with their sizes, run this in zsh or bash:

```sh
for f in ~/Library/Developer/CoreSimulator/Devices/*/data/Containers/Data/InternalDaemon/*/.com.apple.mobile_container_manager.metadata.plist; do
  if [ "$(plutil -extract MCMMetadataIdentifier raw "$f")" = com.apple.testmanagerd ]; then du -sh "${f%/*}/tmp/Attachments" 2>/dev/null; fi
done
```

- To clear one: quit Xcode and end your device sessions, shut that simulator down (`xcrun simctl shutdown <id>`, the id is in the path after `Devices/`), then move that `Attachments` folder to the Trash and empty it. It holds only test videos, pictures and other test attachments, and is made again when needed.
- If a later Xcode changes these settings, the session still works and its log (`xcodebuild.log`) says that the screen may be recorded.
- Tested on the iPhone simulator with Xcode 27.3, in Settings: no file was added during a session, after `done`, after three relaunches, or after the runner was killed. Speed before and after was not measured.

## 0.16.0

- Fixed: on the iPhone simulator, the text given to `type`, passwords included, was written to log files on this Mac. Now it is not. Android was not affected.
- Where it was, in 0.15.0: the session's log files (`xcodebuild.log` and Xcode's test results beside it), deleted about 2 minutes after `done`, or later when another session took over. After a crash they stayed until the next `use`.
- It was also in the simulator's own system log. `done` does not delete that, and this update does not either. The simulator drops old entries by itself, but we did not measure when: entries from the day before were still there. If you typed a real password on a simulator, treat it as saved there.
- If a later Xcode removes what this relies on, `type` refuses password fields and says why. Other fields still work, with a note that this Xcode logs the text.
- Still logged: whenever the screen is read, the simulator's system log gets the text on it, including what is in an ordinary field. A password field shows only dots there, one for each character. An app can also log what is typed into it.
- Tested on the iPhone simulator with Xcode 27.3, in Settings and in Safari. Typing takes about as long as before.

## 0.15.0

- Fixed: on the iPhone simulator, `type` works in text and password fields on web pages in Safari. Before, it timed out after 10 seconds and the session had to be ended.
- On iOS, `type` now checks that the field you named has the keyboard's focus before it changes or types anything. If something covers the field, it says so and types nothing.
- Fixed: on iOS, replacing a field's text sometimes stopped with "only partly cleared". It now tries again, up to 3 times.
- On iOS, when the runner on the simulator stops in the middle of an action, the call says so at once and names the log. Before, it waited 10 seconds and reported a timeout, and so did every call after it. End the session with `done` and reserve again.
- Tested on the iPhone simulator, in Safari and Settings, with a password typed and then shown on the page: it was not in the trail. Web views inside other apps are not tested. Android is unchanged.

## 0.14.0

- New: `device trail` lists the sessions of the last 3 days, `device trail <n>` shows what one did step by step, and `device trail <n> <step>` shows one step with the screens before and after it. All take `--json`.
- It is on for simulators and emulators. To turn it off: `device trail off`. That also stops a running session's trail, and deletes nothing.
- It is off for Android phones. To turn it on for one: `device trail on android:<serial>`.
- Saved for each step: the command, the element and point it touched, how long it took, the result or error, and the screens as text. The owner's name is saved too. No pictures.
- The files are on this computer only, readable only by you, in the `trail` folder of device's state directory. `device trail on` and `device trail off` print where that is.
- A file is deleted 3 days after its last step, or sooner if all of them pass 200 MB. One session saves up to 50 MB. The clean-up runs at the next `use`.
- Never saved: session ids, the text given to `type`, what is in a password field, keyboard keys, a link's query, fragment and login, and what `logs` and `react` print.
- Good to know: text typed into an ordinary field can show on a saved screen, because the screen shows it. A secret in a link's path is saved. An app that shows a password by swapping in a new field can get past the filter.
- Tested on Android 13 and 16 emulators, with a real password screen, and on the iPhone simulator, without typing into a password field there. Not yet tried on a phone.
- Known problem, older than this release: on iOS, `type` into a field on a web page in Safari times out, and the session has to be ended with `done`. 0.15.0 fixes it.

## 0.13.0

- New: `device use ios|android --as <name> --wait 10m` waits for a taken device and reserves it when it is your turn. It takes up to 1 hour and works with `--keep` and `--json`.
- First come, first served. While someone waits, a `use` without `--wait` is refused with exit status 3, even when the device is free for a moment.
- While waiting, stderr says who holds the device and your place in line, again only when that changes. stdout has only the id.
- `device` lists who is waiting, in order. `--json` has it as `waiting`. A device that is free but waited for is listed too, with `"reserved": false`.
- When the time runs out, the exit status is 3 and the `--json` code is `wait_timeout`. The limit is on the waiting: a start that has begun is finished.
- Ctrl-C and SIGTERM end the wait with exit status 130 and 143, and nothing stays reserved. If the session was just starting, the device can stay reserved for a moment before it frees itself. The message says so.
- A waiter that is killed drops out by itself. If the device goes away, the wait stops and says so.
- If the id can't be printed, `use` now ends the session instead of leaving the device reserved.
- Older versions of `device` don't know the queue and can jump it.
- Tested on the iPhone simulator and on Android 13 and 16 emulators. Not yet tried on a phone.

## 0.12.0

- `tap --frames` says how much of the longest frame was the app being busy before it started on that frame: `The app was busy for 34.0 ms of it before starting.`
- A wait under 2 ms is not printed. `--json` has any known wait as `longest_wait_ms`. When Android doesn't give a usable time, both leave it out.
- Which frames count, the late count and the other numbers are the same as before.
- Tested on Android 13 and 16 emulators. The wait hasn't been compared with a trace, or tried on a phone.

## 0.11.0

- New: `device use ios|android --as <name> --keep 30m`. The session may then go that long without a `device` call before the device is freed. It is for an agent that drives the device with its own touch tool in between. Without it the limit stays 10 minutes.
- `--keep` takes more than 10 minutes and up to 1 hour. It is not a total: every call starts it again. `done` frees the device at once, as before.
- `device` shows it, so others know how long a silent session may hold the device.
- The message for an expired session names that session's own limit.
- `tap --frames` says `display at 90 Hz when read`. Some phones change their rate during an animation, so don't work out a frame's limit from it. The late count uses the deadline Android gave each frame.
- `tap --frames` says that the longest frame counts from when it was due. That includes the wait for a busy app, so it can be longer than in Perfetto. Late frames can include ones held up behind a slow one, which Perfetto often counts apart.
- `--keep` is tested on the iPhone simulator, except for a full wait past 10 minutes, which is tested with shorter times and a stand-in for the device.

## 0.10.1

- Fixed: with the software keyboard up, `scroll` and `swipe` could start on the keyboard and type into the field. They now stay above it, in every direction, with or without a ref.
- When the keyboard leaves too little room, nothing is sent and the output says so. `hide-keyboard` closes it.
- The screen is read just before each of these gestures to find the keyboard. If it can't be read, nothing is sent.
- A floating or split keyboard counts from its highest part, across the whole width.
- On iOS, a `scroll` with the keyboard up can glide on a little after the finger lifts.
- The bug was seen on an Android 13 phone and not reproduced on iOS. The fix is tested on that phone, on Android 13 and 16 emulators and on the iPhone simulator. Floating and split keyboards are untested.

## 0.10.0

- New: `stop [app]` closes the opened app, or the one named, without starting it again. Its data stays. An app that isn't running is not an error: the output says so. On iOS, `open` an app before reading or tapping again.
- New: `swipe up` and `swipe down`, with or without a ref, to pull to refresh or close a sheet. The direction is the finger's: `swipe down` pulls to refresh. `scroll` works as before.
- Without a ref the swipe stays in the middle of the screen. A swipe on a ref is refused when the ref is too close to the edge to swipe from.
- After `swipe down`, an unchanged screen is read for a second before the output says `no change`. New data can still arrive later: use `wait` for it.
- Fixed: a note, such as a swipe having opened a new screen, was left out when only the changes were printed.
- New: `set appearance light|dark` and `set text-size small|normal|large|accessibility`. They change the whole device, for checking an app in dark mode or with large text.
- `done` puts back what was there, including an automatic or scheduled dark theme. So does a session that expires. If a session is killed, the next `use` does it.
- If something can't be put back, `done` or `use` says so, and the next `use` tries again.
- `normal` is the default size. `large` is the largest ordinary size on iOS and 1.3 on Android. `accessibility` is about twice the normal size on both.
- The output says what was set, because colours don't show in a list of elements. Use `shot` to see them.
- On a phone, `set` is refused while it is locked or its screen is off. Putting settings back is not.
- Tested on the iPhone simulator and on Android 13 and 16 emulators. Not yet tested on a phone.

## 0.9.1

There is no 0.9.0 release.

- New on Android: `tap <ref> --frames` shows how long the opened app took to draw after the tap. It prints the frames drawn, the longest one and when it came, and how many were late: they missed the deadline Android gave them, which is how Android counts janky frames.
- Nothing is read from the screen for 1.8 seconds after the tap, so reading doesn't slow the app down. With `--expect`, the label is checked after that.
- The output says when frames were left out or lost, and when the times couldn't be read. A freeze before the first frame or between two frames is not counted as a slow frame.
- `perf` keeps its own counts.
- New on Android: `tap <ref> --trace <file>` saves a [Perfetto](https://ui.perfetto.dev) trace of the tap and the 1.8 seconds after it. Add `--frames` to get the frame times too.
- The tap is sent only once the device is tracing. If the trace can't start, nothing is sent. If it can't be saved, the tap's result still prints with the reason.
- The trace is deleted from the device afterwards, also when the session is killed.
- Fixed: `record` failed on an Android 13 emulator. A recording there stops by itself after 3 minutes, and `record start` says so.
- When a recording ended before `record stop`, `record stop` says so and still prints the video's path. It used to say nothing, or to fail when scrcpy was recording.
- Fixed: when scrcpy hadn't started recording after 15 seconds, `record start` said it had.
- Tested on an emulator only. Not yet tested on a phone, or on a display faster than 60 Hz.

## 0.8.0

- Android phones from Android 13. It was 14. Phones are still experimental. Android 13 is tested on an emulator only, where `record` fails. 0.9.1 fixes that.
- `record` works on phones that block Android's own screen recorder, through [scrcpy](https://github.com/Genymobile/scrcpy) 2.5 or newer. Install it yourself: `brew install scrcpy`. Not yet tested on a phone.
- When scrcpy is needed but missing or too old, `record start` says so.

## 0.7.0

- New, experimental: Android phones, over USB or wireless debugging. Reads and actions are refused while the phone's screen is off or it's locked. Setup and what was tested: https://github.com/niduslabs-dev/device/blob/main/docs/android-phones.md
- `device use android` picks a phone on wireless debugging too. The same phone on USB and Wi-Fi is listed once.
- New: `home` presses Home and prints the home screen. On iOS, `tap`, `hold` and `type` there are refused. Use `open` to start an app.
- When a `swipe` or `scroll` on Android opens a new screen, the output says so. A list that doesn't scroll sideways treats a swipe as a tap.
- A phone that's disconnected, locked or has its screen off says why once, in plain words.

## 0.6.0

- The selected one of several rows, chips or segments says `selected`, not only tabs. Choosing another prints both changes, where it used to print `no change`.
- `--json` elements have `"selected": true`. A tab's `value` is still `"selected"`.
- The docs are at https://niduslabs.dev/device/docs

## 0.5.0

- New: Device runs on Linux, for Android emulators.
- Downloads are per architecture: macOS and Linux, each on arm64 and amd64.
- Install with Homebrew, `brew install niduslabs-dev/tap/device`, or with `curl -fsSL https://niduslabs.dev/device/install | sh`.
- 0.4.0 and older can't `device update` to this release. Reinstall with one of the commands above.

## 0.4.0

- New: `hide-keyboard` puts the software keyboard away. On iOS it closes the field's edit menu too.
- New: `install` installs an app on the reserved device.
- On iOS the runner stays warm for 2 minutes after `done`, so the next `use ios` is near instant.
- `open` and `relaunch` wait for the app's own screen before printing it.
- Taps on a permission dialog land on the right button while it is still sliding in.
- An Android recording is kept when its session is killed.
- Tabs print as tabs, with the open one marked as selected.
- iOS switches print once.
- Fewer refs change when something beside an element changes.

## 0.3.0

- After an action on the same screen, only the changed rows are printed, or `no change` when nothing changed. `see` prints everything.
- Refs stay the same while the element does.
- Switches, checkboxes and radio buttons show `on` or `off`, on Android too.

## 0.2.0

- `react [filter]` prints a dev build's React components with their props and state.
- System dialogs, such as permission prompts, are shown and their buttons can be tapped.
- Rows that would print the same line are told apart by the text beside them.
- New: `relaunch`, `hold` to long-press, and `swipe left|right`.
- New: `logs` for the opened app, `record start|stop` for video, and `perf` for CPU, memory and janky frames.
- Fixed a race where an action could print the screen from before it.

## 0.1.1

- The new-version line shows up on connections that take more than a second to reach GitHub.

## 0.1.0

The first release.

- Reserve an iOS simulator or Android emulator for one agent at a time.
- Read the screen as text, tap, type, scroll, go back, wait for a label and take screenshots.
- `device update` installs a new release.
