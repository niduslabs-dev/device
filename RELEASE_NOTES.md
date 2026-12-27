# Release notes

## 0.28.0

**On the iPhone simulator, taps are faster. The more an app has on its screen, the more you gain.**

### Changed

- **iPhone simulator:** `tap` no longer waits while Apple's test tool reads the whole screen once more before each touch. This goes for single taps and for `tap` in a flow.

| | 0.27.1 | 0.28.0 |
| --- | ---: | ---: |
| Tap that changes a label | 0.96 s | 0.92 s |
| Tap that opens a page | 1.18 s | 1.13 s |
| Tap on General in Settings | 1.54 s | 1.41 s |
| A flow with 14 taps in a real app | 34.8 s | 32.2 s |

### Good to know

- `tap` still waits until the app is idle, before and after the touch.
- In landscape, in an app that doesn't fill the screen, or with an Xcode that Device can't do this with, `tap` works as before, at the old speed.
- `hold`, `back`, `type`, scrolls and swipes work as before. So does everything on Android.

### Tested

- iPhone 18 Pro simulator with Xcode 27.3, judged by what test apps recorded: 104 taps on small and large controls near all edges. Each one landed once, on the right control.
- Switches, links in text, a text field and its edit menu, a control that also takes double taps, a button in a scrolling area, a segmented control, a menu, a button in a web view, and a page in Safari.
- A permission dialog, taps with the keyboard up, rows cut off by a list, an app that never stops animating and one that is blocked.
- Landscape both ways, and a screen that turns between a read and the tap, 24 times. Each touch landed at the point it was sent to, or nothing was sent, the same as in 0.27.1.
- Not tested: iPad simulators and other versions of Xcode.

## 0.27.1

**On Android, the text of a password field on a web page is now printed as dots. Before, it was printed in plain text.**

### Fixed

- **Android:** `see`, `type` and every other command printed the real text of a password field on a web page, in a browser or inside an app. That includes `--json`, what changed, and the screen that comes with an error. All of them now print one dot for each character.
- Device now hides this text itself, for every kind of app on Android and iOS. It no longer relies on the system to do it.
- Text inside a password field that repeats the password is hidden too. The field's name and a "Show" button stay.
- When an ordinary field turns into a password field, its old text is no longer printed as what it was before.

### If you typed a real password on a web page on Android

This affects every version from 0.1.0 to 0.27.0. Passwords that were already filled in, for example by a password manager, count too.

1. Look at what was kept of the output: an agent's transcript, a terminal's history, CI logs, files you saved it to.
2. If one of them has the password, change the password. Then delete that output where you can. An agent's transcript may also be stored by the service it runs on.

The sessions that `device trail` keeps on your computer leave password fields out. In our test of 0.27.0 they had none of the passwords.

### Good to know

- An empty field has no dots, and a new length shows that typing worked. If the new text is as long as the old one, the screen reads as unchanged.
- After a "Show" button is tapped, the page shows the password as ordinary text, and so does Device. Don't tap it if the output is kept. `shot` and `record` show it as well.
- A page that repeats a password outside its field, such as "You typed ...", is printed as it is.
- Some pages use an ordinary text field and only draw dots over it. Android doesn't say that this is a password field, so its text is still printed.
- `logs` and `react` have their own rules, and those haven't changed.

### Tested

- Android 16 emulator, with a small test app: password fields on a web page (empty, filled, read-only, disabled, with a "Show" button, and one that becomes a password field while typing), and native and Compose password fields. The made-up passwords were in no output and no saved session, except the ones we showed with a "Show" button.
- The same page on 0.27.0 printed them in plain text.
- iPhone: only automated tests, not on a simulator.
- Not tested: a browser app such as Chrome, React Native apps, keyboard suggestions, Android 13 and real phones.

## 0.27.0

**On Android, `type` now focuses the field first, so search suggestions and anything else an app shows on focus appear.**

### Changed

- **Android:** `type` gives the field the focus and then sets its text. You no longer have to tap a search field first to see its suggestions.
- **Android:** the field you were in before loses the focus, as it does when a person moves on. That can start a check of that field, or save it.
- **Android:** if the app opens its keyboard when the field gets the focus, the printed screen says `keyboard: up`.

### New

- **Android:** the error `not_typed`. The field got the focus, but then it was replaced or became another field, or the app stopped answering. No text was typed. Run `see`, then type again.

### Good to know

- When no field has the focus yet and another text field comes before yours on the screen, `type` sets the text without the focus, as before. Android would otherwise focus that first field for a moment, and a form could say that it is required. If you need what the app shows on focus, tap the field first.
- `type` doesn't open the keyboard by itself. Web pages and Compose apps often open it when a field gets the focus.
- A field that can't take the focus gets its text as before.
- If an app replaces the field a moment after it got the focus, the text goes with the old field. The printed screen shows the new, empty one. Type again.
- The iPhone simulator works as before.

### Tested

- Android 16 emulator, with small test apps: ordinary, password, search and Compose fields, a web page, and fields that move, are replaced, refuse the focus or freeze the app.
- 20 times in a row, two new screens opened after a `type`. None of the 40 had a field with the focus or a keyboard up.
- A real app's search field showed its suggestions without a tap before.
- Android 13 and 16 emulators, in an automated check that runs before every release: the right field gets the focus and the text, and the device is back to normal after each `type`.
- Not tested on a real phone.

## 0.26.0

**A slow action on the iPhone simulator no longer costs you the session.**

### Changed

- **iOS:** a tap in an app that never stops animating now returns in 3 to 5 seconds. Before, it gave up after 10 seconds and the session could not be used any more.
- **iOS:** when an action gets no answer in time, the session goes on. Run `see`. It first waits up to 15 seconds for the late answer and says how the action ended.
- If no answer comes, `see` starts Device's own runner on the simulator again. That takes about 3 more seconds. The session, its id, your place on the device, changed settings and a running recording stay, and the app is not started again. A line above the screen says that this happened.
- An action is still never sent twice, and nothing new is sent while an earlier one could still land.
- If a recovery took so long that a slow command, such as `open`, might not finish in time, that command is refused with nothing sent. Run it again.

### Fixed

- **iOS:** the message after such a timeout said to run `see`, which then always failed. `see` now works. Only if the runner can't be started again are you told to use `done` and reserve again.
- **iOS:** `done` after an action that got no answer takes about 3 seconds instead of 30 or more, and the next session doesn't have to wait for the cleanup.
- **iOS:** `open` of an app that animates from its first screen now returns that screen. Before, it could fail without showing it.
- **iOS:** the keyboard comes back in the next session if a session was cut off while `hide-keyboard` was on.

### Good to know

- The cause: Apple's test tool waits until an app is idle, for up to a minute. An animation that never ends, or an app that is busy, keeps it waiting although the tap landed at once. Device now limits each of these waits to 3 seconds.
- When the app itself hangs, its screen can't be read. A tap then says that it was sent but that the new screen could not be read. If the app stays that way, `see` says so and suggests `relaunch`.

### Tested

- iPhone 18 Pro simulator, with a small test app that keeps its own list of taps. No tap was ever done twice.
  - A tap that starts an endless animation: 5 of 5 returned the new screen in 3.7 seconds. A second tap while it runs: 5 of 5 in 2.7. A Save button in a sheet with the keyboard up: 5 of 5 in 4.5.
  - An app that hangs for 12 seconds after a tap: 5 of 5 times the next `see` returned the screen. When it hangs for 60 seconds, the first two `see` failed and said why, and the third worked, 5 of 5.
  - `open` of an app that animates from the start: 5 of 5 in 6.4 seconds. 0.24.0 failed 2 of 2, after 18 seconds.
- With the new limit switched off, so that the runner really hangs: 5 of 5 late answers were matched, and 5 of 5 restarts gave the session back, in about 18.5 seconds with the wait. `done` took 3 seconds, 6 of 6.
- A changed setting and a recording went on over a restart. A hidden keyboard was back in the next session.
- Normal taps take as long as before, 20 each: 0.96 seconds against 0.94, and 1.17 against 1.17 for one that opens a page.
- With a stand-in runner only: a connection that closes, a restart that fails, and a second command in the meantime.
- Not tested: the app where this was first seen, other Xcode versions, and a restart while a system dialog is up. Nothing changed on Android.

## 0.25.0

**A flow can now pick one of several controls with the same label by the text next to it.**

### New

- `--beside` in a flow, for `tap`, `hold` and `type`. If two boxes are both labelled "0", name the person next to the one you want:

  ```
  type "0" "250" --beside "Vikram"
  tap "Edit" --beside "Rent"
  ```

- It takes the exact text of something in the same row as the control. When `see` prints a text in brackets after the label, such as `"0"  ("Vikram")`, that text works.
- It goes together with `--contains` on `tap` and `hold`.
- It is checked even when only one control has the label. So a flow never types into Jatin's box because Vikram's has gone from the list.

### Changed

- When a step in a flow stops because several controls have its label, the message now shows the texts beside each one, so you can copy one into `--beside`.

### Fixed

- **Android:** the text in brackets after a label could come from the screen behind an open sheet. It now comes from the control's own row on the sheet.

### Good to know

- Exactly one control may fit. Otherwise nothing is sent, and the message lists what is there.
- Capital letters count, and part of the text isn't enough.
- A text above or below the control doesn't count, only one in its row.
- If two people are side by side in one row, a name fits both controls and the flow stops. If one of the two controls is gone, its name still fits the other one, so don't rely on `--beside` there.
- It doesn't work for keys of the keyboard or buttons of system dialogs.
- Outside a flow, use the control's ref. `taps` and `wait` don't take `--beside`.
- A session started by an older version refuses a flow that uses it, with nothing sent. Run `done` and `use` again.

### Tested

- iPhone 18 Pro simulator and Android emulator, with a small test app that has three rows with the same labels and logs what was really touched. 14 runs on iPhone and 21 on Android, 3 of the iPhone ones and 10 of the Android ones with the final version. Every tap, hold and text reached the right row.
- After Vikram's row was taken away, typing next to "Vikram" sent nothing in every run.
- The two boxes for exact amounts in a real app's split sheet, once on each. Nothing was saved.
- Not tested on a real phone.

## 0.24.0

**Apps start faster on the iPhone simulator, and you can restart an app straight on the screen a link opens.**

### New

- `relaunch` takes a link. It stops the app you opened in this session and starts it with the link, in one call:

  ```
  device <id> relaunch myapp://friends
  ```

- Before, this took `relaunch` and then `open`, and the app could load twice.
- It works in a flow and with `--json` too. With a bundle id or package name, `relaunch` works as before.

### Changed

- **iOS:** `open` and `relaunch` of an app that wasn't running return about 2 to 3 seconds sooner. The first screen has to hold still for 0.6 seconds, as on Android, instead of 3.
- Expo's development launcher, the page where you pick a server, now counts as loading while an app starts. If it is still there after 10 seconds it is printed, with a line that says what it is.
- When another app is in front after a start, the output now says so. On iOS it no longer says that nothing was sent.

### Fixed

- **Android:** `open` with a link that makes a running app reload returned an empty screen after about 2 seconds, and nothing said so. It now waits for the app's own screen, for up to 15 seconds.
- An empty screen is never returned without a line that says the app may still be loading. After `open` with an app's name that takes 3 seconds. For an app that draws everything itself, such as a game, it takes 1.5 seconds when the screen was already empty.
- A new screen with only text on it still comes back after 1.5 seconds, now with that line too.
- When a link leaves the screen of a running app as it was, the output now says so. On the iPhone simulator an app can keep its old screen for some seconds before it reloads, so that screen may be from before the reload. Wait for a label of the new screen, or use `relaunch` with the link. In a flow this is on the link's own line.
- That line is missing if the old screen changed by itself in the meantime, or if another app was in front before the link.

### Good to know

- Use `relaunch <link>` when the app has to start fresh. When it can keep running, `open <link>` is faster.
- `relaunch <link>` needs an app opened in this session, and a link that this app opens. Otherwise nothing is sent and the app keeps running.
- **iOS:** if two installed apps open the same kind of link, it is refused, as with `open`.
- An app that shows a screen with buttons for longer than 0.6 seconds and then replaces it, such as a sign-in screen while it checks who you are, can now be printed too early on iOS. Use `wait` for a label of the screen you need.
- A session started by an older version refuses `relaunch` with a link, and a flow that has one, with nothing sent. Run `done` and `use` again.
- As with `open`, `device trail` saves a link without its query.

### Tested

- iPhone 18 Pro simulator, a development build of a real app made with Expo: 15 restarts with this version and 15 with the last one. The typical time went from 10.2 to 7.5 seconds. Every screen returned was the real one, compared with the screen 5 seconds later.
- The same with Settings, 10 each: from 6.5 to 4.2 seconds.
- On a busy Mac the launcher stayed for longer than usual. The last version returned it 4 times in 15 without saying so. A test build that waited 5 seconds returned it twice, with the line that says what it is, so this version waits 10. That longer wait was not tried again on a Mac that busy.
- `relaunch <link>` 10 times on each platform, against `relaunch` and then `open`. iPhone: 8.0 seconds against 8.9, always the right screen. Android emulator: 10.0 against 13.4. It returned the right screen 9 times, and once nothing readable after 15 seconds, with the line that the app may still be loading.
- With no app opened and with links of another app, on both: nothing was sent and the app stayed open. In a flow, on both.
- With a stand-in app only: a launcher that stays, a first screen that is soon replaced, a system dialog during the start, another app in front, and a session from an older version.
- `open` with a link that reloads the same app while it runs, 10 times on each:
  - Android: 10 of 10 returned the app's own screen, in 7.4 to 9 seconds. The version before returned an empty screen 5 of 5 times. In an earlier run on a busy Mac, 5 of 10 reloads took longer than 15 seconds and came back with the line about loading.
  - iPhone: `open` returned the old screen each time, and 9 of 10 had the new line. The tenth had a list that changed by itself.
  - `open` of Settings while it was running takes as long as before on both. A link into a running app takes about 0.2 seconds longer on the iPhone.
  - Games, a reload that never finishes and a system dialog in the middle were tested with a stand-in app only.
- Not tested on a real phone.

## 0.23.0

**A flow can now tap a row by part of its label, so it still works when an amount in the label changes.**

### New

- In a flow, `tap` and `hold` take `--contains`, for the one control with this text in its label:

  ```
  tap "Krrish" --contains
  ```

- It compares like `wait --contains`: capital letters matter, and any run of spaces counts as one space.
- `--expect` still works with it, and still takes a whole label.

### Good to know

- Only one control may match. With two or more the step keeps looking for up to 10 seconds, then stops with nothing sent and names up to three of them. Use more of the label then.
- An exact match gets no preference. If there is a "Krrish" and a "Krrish Shah", `tap "Krrish" --contains` stops, and `tap "Krrish"` taps the first.
- A button inside a row that repeats part of the row's text is a second match, so it stops the flow too.
- A row that the app hasn't drawn yet, such as one far down a list, can't be counted.
- It looks at labels only, not at values. It leaves out password fields, the keyboard and its suggestions.
- It doesn't answer system dialogs. Use the whole label of the button for those.
- `type` and `taps` don't take it. Outside a flow `tap` and `hold` take a ref, so it doesn't work there.
- A session started by an older version refuses a flow that uses it, with nothing sent. Run `done` and `use` again.

### Tested

- With a stand-in app in the automated tests: one match, two, a list that is still filling, the text on the screen before, a keyboard suggestion, a row cut off by its list, a system dialog.
- One real check in a real app (add, edit and delete an expense), where a row is found without the amount in its label: 3 runs each on an iPhone 18 Pro simulator and an Android emulator, all passed.
- A small app with several buttons that have the text, on both: the flow stopped and nothing was tapped, going by the app's own log.
- `hold --contains`, password fields and system dialogs were tested with the stand-in app only.
- Not tested on a real phone.

## 0.22.0

**A whole check of your app can now run in one call: write the steps in a file and use `run`.**

### New

- `device <id> run <file>` runs a text file with one command on each line, written as on the command line but without `device <id>`:

  ```
  # Add an expense
  open myapp://home
  tap "Add expense"
  taps 4 5 0
  type "Description" "Dinner"
  tap "Save"
  wait "₹450.00"
  shot expense.png
  ```

- `run -` reads the steps from standard input.
- A flow can use `open`, `relaunch`, `stop`, `tap`, `taps`, `hold`, `type`, `scroll`, `swipe`, `back`, `home`, `hide-keyboard`, `wait`, `shot` and `set`.
- In a flow `tap`, `hold` and `type` take the exact label of a control, not a ref, because refs change between runs.
- The whole file is checked first. Every mistake is listed with its line number, and then nothing is sent.
- A step waits up to 10 seconds for its control and taps it as soon as it is there, still and not covered. Most steps need no `wait` between them.
- It stops at the first step that fails and prints the line, the reason and the screen. When all works it prints the time of each step and the last screen.
- Ctrl-C and `done` stop a flow before its next step, never in the middle of one.

### Also in this version

This version includes 0.19.0 to 0.21.0, which were not published on their own. All the details: https://github.com/niduslabs-dev/device/blob/main/RELEASE_NOTES.md

- **Idle sessions give way:** while someone waits with `use --wait`, a session with no call for 2 minutes ends, even with a longer `--keep`. Run `done` before long pauses.
- **Fixed on iOS:** a tap on a row partly scrolled out of its list could hit the button above or below the list. Now it goes to the part that shows, or nothing is sent.
- **`wait` can check more:** `--gone`, `--contains` and `--value`.
- **Refs stay the same while you type** on iOS, and the software keyboard takes one line in the output.

### Good to know

- **After an action that takes time, wait for something that only the new screen has.** If a slow app shows a spinner over the old form, a flow can't tell that the form is the old one. When the form and the next screen share a label, such as the amount or a Save button, the next step could then use the form's.
- When the last screen had the label too, a step first waits until the app has reacted and the screen has settled. That takes about a second, and up to 5 when nothing changed on the screen, as after a tap on a field that already has the focus.
- After typing, the keyboard can suggest a word that is also the label of a control. On Android that stops the flow, so put `hide-keyboard` before the tap.
- Two controls with the same label stop a flow, because it can't know which one you mean.
- A system dialog stops a flow, unless a step taps one of its buttons by name.
- A flow has no variables, loops or conditions. It takes up to 200 steps and 10 minutes.
- `device trail` shows each step of a flow with its line. As always, typed text is not saved.
- A session started by an older version refuses `run` with nothing sent. Run `done` and `use` again.

### Tested

- One small app with several screens, on an iPhone 18 Pro simulator and an Android emulator, 20 runs each: every tap landed on the right control, going by the app's own log. It has the same button at the same place on two screens in a row, a slow screen, a sheet, a keypad and a button that slides in late.
- One real check in a real app (add, edit and delete an expense, 28 to 31 steps), 5 runs each, all passed. On the iPhone it takes 35 seconds, where an agent took 57. On Android it takes 32 seconds, where an agent took 110, about 40 of them on something else that was in the way.
- An earlier version of the Android check stopped once, because a field came up without its keyboard. Nothing was sent, and a tap on the field first solved it.
- Stopping a flow by ending its caller, on both: nothing was tapped after the step under way.
- System dialogs in a flow were tested with a stand-in app only, not on a device.
- Not tested on a real phone.

## 0.21.0

Not published on its own. It came out as part of 0.22.0.

**Refs stay the same while you type, and the software keyboard takes one line instead of forty.**

### Changed

- **iOS:** the keyboard's keys are no longer printed one by one. You get one line, such as `keyboard: letters`, `keyboard: capitals`, `keyboard: numbers` or `keyboard: symbols`, and the keys that act: return, done, next and delete.
- **Android:** a screen with the keyboard up says `keyboard: up`.
- When only the keyboard came up or went, the output says so: `keyboard: letters`, `keyboard: up` or `keyboard: closed`. On Android it used to say `no change`.
- `taps` still finds every key by its label, and `--json` still lists every element. There a key has `"key": "plain"` or `"key": "action"`, and `keyboard` says what the keyboard shows. `unchanged` no longer counts keys.

### Fixed

- **iOS:** typing in a field, or a keyboard that came up, closed or changed its keys, could give the whole screen new refs. The next `tap` was then refused as stale. Now the app's own elements keep their refs and you get only what changed.
- **iOS:** rows under the keyboard were printed as gone and new when its keys changed.
- A button beside a text field could lose its ref when the field's placeholder went away as you typed.

### Good to know

- A ref still changes when it isn't certain that it is the same element. That goes for buttons with the same name that the keyboard moved, for one that moved on its own while something else came or went, and for a search whose results replace most of the screen.
- **Android:** when an open keyboard only changes its keys, such as from letters to numbers, the output still says `no change`.
- With a session that an older version started, the keys print as before until you run `done` and `use` again.
- **iOS:** in an app with a native table (`UITableView`), the whole screen can still get new refs when the table scrolls by itself as the keyboard comes up.

### Tested

- iPhone simulator with iOS 27.3, on a small test app with fields, buttons and a list that reuses its rows:
  - Buttons were tapped with refs from before typing, on the letters, capitals and numbers keyboards. Each tap hit its own button.
  - Refs of list rows were tapped after the keyboard came up, after it closed and after scrolling. Each hit its own row or was refused.
- Settings' search on the same simulator: the keyboard is one line, and closing it keeps every ref.
- Android emulator, on the same kind of app: old refs of buttons and list rows hit their own control or were refused. In Settings' search, closing the keyboard keeps every ref.
- Not tested: a real Android phone, iPad, and keyboards in other languages.

## 0.20.0

Not published on its own. It came out as part of 0.22.0.

**`wait` can now wait for something to go away, for a part of a text, or for an exact value.**

### New

- `wait "Loading" --gone` waits until nothing on screen has this label.
- `wait "570" --contains` waits for a label or value with this text in it.
- `wait "Expense amount" --value "₹570"` waits until the element with this label has exactly this value. A switch is `on` or `off`.
- `--gone` and `--contains` work together. `--value` works with neither. `--timeout` works with all of them.

### Changed

- When `--value` runs out of time, the message says what was there instead: `"Expense amount" is "₹450", not "₹570", after 10s.` The screen is printed below it, as before.

### Good to know

- `--gone` passes at once if the label was never there. Check the spelling, and wait for what should appear when you can.
- An empty screen, a screen that can't be read, a system dialog or another app in front never counts as gone.
- Upper and lower case matter. A no-break space, common in amounts, counts as a space.
- The value of a password field is never compared. `--value` on one fails with `password_field`, and `--contains` skips it.
- `--contains` and `--value` don't look at the software keyboard.
- A session that was started before the update refuses the new options. Run `done` and reserve again.
- `--expect` on `tap` and `taps` works as before.

### Known problem

- **Android:** many switches have no label of their own, such as most in Settings. `see` prints them with an id and the row's name at the end. `--value` can't find those by the row's name and says that it has no value.

### Tested

- iPhone simulator and Android 16 emulator, in Settings: `--gone`, `--contains` and `--value` on a screen where they were already true, and a timeout of each. A switch was turned over and back, and `--value` told `on` from `off`.
- `--gone` while the screen changed by itself. On iOS, Settings was stopped and started again: not counted as gone while it was stopped. On Android, another Settings page opened (counted), and the home screen came in front (not counted).
- Not tested on a device: password fields, no-break spaces, system dialogs, a session from an older version, and Android phones. Unit tests cover all but the phones.

## 0.19.1

Not published on its own. It came out as part of 0.22.0.

**On the iPhone simulator, a tap on a row that is partly scrolled out of its list no longer hits the button above or below the list.**

### Fixed

- **iOS:** a tap, `hold`, `taps`, `type` or `swipe` on a ref goes to the part that shows inside its list. This holds for scroll views, tables, collection views and web views, also one inside another.
- **iOS:** if too little of it shows, nothing is sent. The message says that its list cuts it off, and which way to scroll.
- **iOS:** a table can report rows far down the list as if they were at its top. A tap on such a ref hit another control. Now nothing is sent, and the message says to scroll.
- **iOS:** a table's header that stays at the top while rows scroll under it can be tapped. A row under it is no longer taken for the one on top.

### Good to know

- `see` prints the same lines as before, with rows that are off screen. A row that is scrolled part of the way out keeps its ref.
- With `--json`, the frame of a cut row is now the part that shows. A row that is hidden whole keeps the frame it had.
- What an app draws outside its scroll view on purpose is refused too, with the same message. Scroll it into the list first.
- Android already gave only the part that shows, so nothing changed there.

### Tested

- iPhone simulator, on a small test app: a table, a collection view, a SwiftUI list, plain and nested scroll views, a scroll view that draws outside itself, and a table between a navigation bar and a toolbar. Of 372 taps on rows at the lists' edges and on the buttons beside them, 278 hit their own control and 94 were refused. None hit another control. Before the fix, 22 of 172 did.
- iPhone simulator, once each: `hold`, `taps` and `swipe` on a cut row.
- Six Settings screens on the iPhone simulator print the same lines as in 0.19.0, and reading them takes as long.
- Android emulator: 230 such taps in a list view, scroll views and a web page. 229 hit their own control and 1 was refused.
- Not tested: `type` into a cut field, web pages and React Native apps on iOS, Compose lists on Android, and phones.

## 0.19.0

Not published on its own. It came out as part of 0.22.0.

**A session that sits idle no longer blocks the others. When someone waits for its device, it goes to them after 2 minutes with no calls.**

### Changed

- While someone waits with `use --wait`, a session with no call for 2 minutes ends, even with a longer `--keep`. With nobody waiting, nothing changes: 10 minutes, or what `--keep` says.
- If the session was idle already when someone starts to wait, it has at least 30 seconds from then. After the computer wakes from sleep, it has 30 seconds too.
- A call in progress is never cut off. The 2 minutes start when it ends.
- A running `record` counts as activity for its first 3 minutes.
- The session ends as it does after 10 idle minutes: settings are put back, a recording is ended, and the next in line gets the device.
- While others wait, each call prints a line on stderr: `1 waiting for this device. With no call for 2m it goes to them.` The normal output and `--json` stay as they were.
- The next call after that fails with `session_expired`, as for any expired session. The message says that someone was waiting, and how to queue again.
- `device` says when the ones waiting get the device. `device --json` has it as `keepWaited`.

### What to do differently

- Run `done` when you stop using a device. `--keep` no longer holds it through a long pause while others wait.
- If you lost the device, queue for it again: `device use <device> --as <name> --wait 10m`. Then open your app again, because someone else may have used the device.
- For a recording of over 3 minutes, make a call now and then, such as `see`, if others may be waiting.

### Good to know

- Sessions started by a version before 0.19.0 hold on as before, until they end. An update doesn't change a running session.
- Someone who waits with an older version, from 0.13.0 on, counts too.
- If the session's own limit comes first, that one still applies.

### Tested

- Automated tests with stand-in devices: two in line, calls at the moment a session ends, a call that takes longer than the limit, someone who stops waiting during the 30 seconds, recordings, and iPhone sessions that reuse a runner.
- Android 16 emulator, once: a session with `--keep 30m`, dark mode on and a recording running went quiet while two others waited. After 3 minutes of recording and 2 minutes with no calls, the next in line got the emulator. Dark mode was put back, the recording was saved, and the old session's next call said why it had ended.
- Not tested: on the iPhone simulator or a phone, and with a computer that really went to sleep. The tests only set the clock.

## 0.18.2

**On the iPhone simulator, a text field goes by its own label, not by its placeholder.**

### Changed

- **iOS:** a text field, password field, search field or multi-line field prints its accessibility label. Only a field without one goes by its placeholder. Android already works this way.
- **iOS:** a field with both now goes by its label, so `--expect` or `wait` on its placeholder no longer matches. Use the name that `see` prints.

### Fixed

- **iOS:** a field with a label and no placeholder printed no name.

### Good to know

- An empty field still prints no value. Its placeholder is never shown as its text.
- **iOS:** a multi-line field in a React Native app adds its placeholder to its label while it is empty: `"Notes Add a note"`, then `"Notes"` once it has text. It keeps its ref.

### Tested

- iPhone simulator with iOS 27.3, on a small test app: 14 fields with a label, a placeholder, both or neither, empty and filled. They were plain, password, search and multi-line fields. With the keyboard up, each kept its ref as text was typed.
- A typed password showed only as dots.
- Settings' search field prints the same as before.
- Not tested: a real React Native app (the test app has a copy of its multi-line field), and iOS versions other than 27.
- Android: not run again on a device.

## 0.18.1

**On the iPhone simulator, the keyboard comes back after `hide-keyboard`, amounts show in `see`, and `taps` keeps the gap you ask for.**

### Changed

- **iOS:** `see` prints the value of an app's own controls, such as an amount: `other "Expense amount" = "₹45"`. Before, it printed values only for fields and switches. A value that is masked, or that is or may be from a password field, is left out.
- **iOS:** `taps --gap` is rounded up to whole frames of 1/60 second, so 60 ms comes out at about 67 ms. Before, some taps came sooner than asked. The output still shows the gap you typed.

### Fixed

- **iOS:** after `hide-keyboard`, the keyboard could stay away for every other field until `done`. Now it stays away only while the same field keeps the focus, and comes back for another field, on the same screen or a new one.

### Good to know

- The limit of 10 seconds for one `taps` call counts the rounded gap, on both platforms. A few long runs that just fitted before are now refused. Use a shorter `--gap` or two calls.

### Known problem

- **iOS:** some apps hide a text field from accessibility and show its text on another element. When the focus moves from one such field to another without a tap on it, and the first one stays on the screen, the keyboard can still stay away. The same happens, even with a tap, when the other element has no text to show because the field is empty. Run `open <app>` to get it back.

### Tested

- iPhone simulator with iOS 27.3, on a small test app:
  - The keyboard after `hide-keyboard`: 15 cases, 5 times each, all right. They cover the same field, another field, a new page, a page over the old one, and fields hidden from accessibility.
  - Gaps by the app's own clock, 3 runs of 10 taps each: 50 ms at 40 ms, 67 ms at 60 ms, 83 ms at 80 ms, 100 ms at 100 ms and 33 ms at 30 ms. Every tap landed once and in order.
  - `see` printed an amount's value, and no value for masked or PIN fields. Settings' first screen printed no new values.
  - `type` still replaces text, and the keyboard still comes up after `done` and a new `use`.
- Not tested: Splito itself, and iOS versions other than 27.
- Android: only the 10 second limit changed. Not run again on a device.

## 0.18.0

**Tap several controls quickly in one call with `device <id> taps`.**

### New

- `taps` sends a run of taps with no read in between, for keypads and steppers:

  ```sh
  device <id> taps 4 5 0 + 1 2 0
  device <id> taps Delete:x5              # tap it 5 times
  device <id> taps 4 5 0 Delete:800ms 7   # hold it for 800 ms
  ```

- Targets are refs or exact labels. Capitals matter.
- `--gap` sets the time from the start of one tap to the start of the next: 30 to 300 ms, 100 ms by default.
- `--expect <label>` waits for that label after the last tap.
- Every target is checked first. If one is wrong, nothing is sent.
- The screen is printed once, at the end, with the gap that was really measured.

### Fixed

- **Android:** `see` right after an app opens no longer prints controls at the wrong places. It waits for the opening animation.

### Good to know

- One call sends at most 50 taps and takes at most 10 seconds. That counts one gap after each hold, on both platforms. A hold is 100 ms to 10 seconds.
- **iOS:** `taps` works only in portrait. In landscape it sends nothing and says so. Use `tap` there.
- **iOS:** a 30 ms gap comes out at about 33 ms. The tap after a hold comes at once.
- **iOS:** a run can't be stopped once it is sent. If the keypad closes partway, the remaining taps press whatever is there, and a note says so.
- **Android:** the tap after a hold comes one gap after the finger lifts.
- **Android:** if the keys move, change or go away, the run stops and says after which tap. The last taps sent may have landed on what replaced the keys.
- **Android:** the software keyboard's keys work by label, also mixed with an app's own buttons. `see` doesn't list them. A key that opens another page, such as `Symbol keyboard` in Gboard, ends the run. Tap the keys of the new page in the next call. Shift can be repeated.
- **Android:** if the keyboard is up but hides its keys, as Gboard can on an emulator, they are sent as key presses. A line says "sent as key presses, not touches". This works for single characters and Delete, without holds. To get the full keyboard, turn off **Use stylus to write in text fields** in Gboard's settings, under **Write in text fields**.
- **Android:** a keyboard that closes partway can take one or two wrong taps at a 30 ms gap before the run stops.

### Tested

- iPhone simulator: gaps of 99 to 101 ms at 100 ms, and 32 to 34 ms at 30 ms. Every key landed once and in order, with up to 50 taps in one run.
- Android 16 emulator with Gboard: gaps of 100 to 103 ms at 100 ms, and 29 to 34 ms at 30 ms. Every key landed once and in order, on an app's keypad, on Gboard's decimal, PIN and letter keyboards, and as key presses.
- Not tested: keyboards other than Gboard.
- Not run on a real phone.

## 0.17.0

**iPhone sessions no longer record the simulator's screen.**

### Fixed

- Every iPhone session recorded the screen to a video on your Mac, without saying so. Now nothing is recorded unless you run `device record`.
- It came from Xcode's test tool, which records by default. Every version since 0.1.0 did this. Android was not affected.

### Clear old videos

Most were deleted by themselves about 2 minutes after `done`. Some stayed, for example after a `relaunch` or when the simulator was shut down. They show whatever was on the screen, and they add up: one Mac had 11 GB.

1. Find the folders and their sizes:

   ```sh
   for f in ~/Library/Developer/CoreSimulator/Devices/*/data/Containers/Data/InternalDaemon/*/.com.apple.mobile_container_manager.metadata.plist; do
     if [ "$(plutil -extract MCMMetadataIdentifier raw "$f")" = com.apple.testmanagerd ]; then du -sh "${f%/*}/tmp/Attachments" 2>/dev/null; fi
   done
   ```

2. Quit Xcode, end your sessions, and shut that simulator down: `xcrun simctl shutdown <id>`. The id is in the path after `Devices/`.
3. Move the `Attachments` folder to the Trash.

This update leaves them alone, because videos from your own UI tests are in the same folder.

### Good to know

- Speed is the same as before.
- If a later Xcode changes these settings, sessions still work, and `xcodebuild.log` says that the screen may be recorded.

### Tested

iPhone simulator with Xcode 27.3. No video was added during a session, after `done`, after three relaunches, or after the runner was killed. The steps for clearing old videos have not been tried from start to finish.

## 0.16.0

**On the iPhone simulator, what you `type` no longer ends up in log files.**

### Fixed

- Text given to `type`, passwords included, was written to logs on your Mac. Now it isn't. Android was not affected.

### If you typed a real password on a simulator

Treat it as saved on your Mac, and change it. Older versions wrote it to two places:

- **The session's log files.** They were deleted about 2 minutes after `done`, or later if another session took over. After a crash they stayed until the next `use`.
- **The simulator's own system log.** Neither `done` nor this update deletes that. Entries from the day before were still there.

### Still logged

- Each time the screen is read, the simulator's system log gets the text on it, including what is in an ordinary field. A password field shows only dots, one for each character.
- An app can log what is typed into it.

### Good to know

- If a later Xcode removes what this relies on, `type` refuses password fields and says why. Other fields still work, with a note that the text is logged.
- Typing takes about as long as before.

### Tested

iPhone simulator with Xcode 27.3, in Settings and Safari.

## 0.15.0

**`type` works on web pages in Safari on the iPhone simulator.**

### Fixed

- `type` works in text and password fields in Safari. Before, it timed out after 10 seconds and the session had to be ended.
- Replacing a field's text no longer stops with "only partly cleared". It tries again, up to 3 times.
- When the runner on the simulator stops during an action, you are told at once, with the log's path. Before, that took 10 seconds and looked like a timeout. Run `done` and reserve again.

### Changed

- On iOS, `type` first checks that the field you named has the keyboard's focus. If something covers it, nothing is typed and the output says so.

### Tested

iPhone simulator, in Safari and Settings. Web views inside other apps are not tested. Android is unchanged.

## 0.14.0

**Look back at what a session did with `device trail`.**

### New

- `device trail` lists the sessions of the last 3 days.
- `device trail <n>` shows one step by step: the command, what it touched, how long it took and what changed.
- `device trail <n> <step>` shows one step with the screens before and after it.

All take `--json`.

### When it saves

- **Simulators and emulators:** on. `device trail off` turns it off, also for running sessions, and deletes nothing.
- **Android phones:** off. `device trail on android:<serial>` turns it on for one phone.

### What it saves

- **Saved:** each command, the element and point it touched, its result, the screens as text, and the name given to `--as`. No pictures.
- **Never saved:** session ids, text given to `type`, password fields, keyboard keys, what `logs` and `react` print, and a link's query, fragment and login.
- **Where:** on your computer only, readable only by you. `device trail on` prints the folder.
- **How long:** 3 days, or less if all files together pass 200 MB. One session saves up to 50 MB. The clean-up runs at the next `use`.

### Good to know

- Text typed into an ordinary field can show on a saved screen.
- A secret in a link's path is saved.
- An app that swaps in a new field to show a password can get past the filter.

### Known problem

- On iOS, `type` on a web page in Safari times out. 0.15.0 fixes it.

### Tested

Android 13 and 16 emulators, with a real password screen, and the iPhone simulator. Not tried on a phone.

## 0.13.0

**Wait in line for a taken device with `--wait`.**

### New

- `device use ios --as "name" --wait 10m` waits for its turn, then reserves the device and prints the id. Up to 1 hour. Works with `--keep` and `--json`.
- First come, first served. While someone waits, a `use` without `--wait` is refused.
- `device` lists who is waiting, in order.

### For scripts

- While waiting, stderr says who holds the device and your place in line. stdout has only the id.
- **Time ran out:** exit status 3, code `wait_timeout`. The limit is on the waiting: a start that has begun is finished.
- **Stopped with Ctrl-C or SIGTERM:** exit status 130 or 143, and nothing stays reserved. If the session was just starting, the device can take a moment to free itself. The message says so.
- `--json` has the line as `waiting`. A free device that is waited for is listed with `"reserved": false`.

### Fixed

- If `use` can't print the id, it ends the session instead of leaving the device reserved.

### Good to know

- A waiter that is killed drops out by itself. If the device goes away, the wait stops and says so.
- Versions before 0.13.0 don't see the line and can skip it.

### Tested

iPhone simulator, and Android 13 and 16 emulators. Not tried on a phone.

## 0.12.0

**`tap --frames` tells you whether a slow frame was waiting or drawing.**

### New

- For the longest frame, it says how long the app was busy before it started: `The app was busy for 34.0 ms of it before starting.`

### Good to know

- A wait under 2 ms is not printed. `--json` has every known wait as `longest_wait_ms`.
- When Android gives no usable time, the wait is left out.
- All other numbers are counted as before.

### Tested

Android 13 and 16 emulators. Not compared with a trace, and not tried on a phone.

## 0.11.0

**Keep a device longer without calling it, with `--keep`.**

### New

- `device use ios --as "name" --keep 30m` keeps the session that long without a `device` call. It takes more than 10 minutes, up to 1 hour. Without it the limit stays 10 minutes.
- It is for agents that use their own touch tool in between. Every call starts the time again, and `done` frees the device at once.
- `device` shows it, so others know how long a silent session may hold the device.

### Changed

- `tap --frames` says `display at 90 Hz when read`. Some phones change their rate during an animation, so don't work out a frame's limit from it.
- `tap --frames` says that the longest frame counts from when it was due. That includes the wait for a busy app.
- An expired session names its own limit.

### Good to know

- Frame numbers can differ from Perfetto's. Perfetto leaves out that wait, and often counts frames held up behind a slow one apart.

### Tested

iPhone simulator. A real wait past 10 minutes was not tried, only shorter ones with a stand-in for the device.

## 0.10.1

**`scroll` and `swipe` no longer type into the keyboard.**

### Fixed

- With the software keyboard up, `scroll` and `swipe` could start on the keyboard and type into the field. They now stay above it, in every direction, with or without a ref.

### Good to know

- If the keyboard leaves too little room, nothing is sent and the output says so. `hide-keyboard` closes it.
- The screen is read just before each of these gestures. If it can't be read, nothing is sent.
- A floating or split keyboard counts from its highest part, across the whole width.
- On iOS, a `scroll` with the keyboard up can glide on a little.

### Tested

The Android 13 phone that had the problem, Android 13 and 16 emulators, and the iPhone simulator, where the problem was never seen. Floating and split keyboards are not tested.

## 0.10.0

**Close apps, pull to refresh, and check dark mode and large text.**

### New

- **`stop [app]`** closes the opened app, or the one named, and keeps its data. On iOS, `open` an app before reading or tapping again.
- **`swipe up` and `swipe down`**, with or without a ref. The direction is the finger's, so `swipe down` pulls to refresh or closes a sheet.
- **`set appearance light|dark`** switches the whole device.
- **`set text-size small|normal|large|accessibility`** does too. `normal` is the default, `large` is the largest ordinary size on iOS and 1.3 on Android, and `accessibility` is about twice the default.

### Settings are put back

- `done` restores what was there, including a scheduled dark theme. So does a session that expires. After a killed session, the next `use` does it.
- If something can't be put back, you are told, and the next `use` tries again.

### Fixed

- A note, such as a swipe having opened a new screen, was left out when only the changes were printed.

### Good to know

- Colours don't show in the output. Use `shot` to see them.
- After `swipe down`, an unchanged screen is read for a second before the output says `no change`. For slower data, use `wait`.
- A swipe is refused when its ref is too close to the edge.
- On a phone, `set` is refused while it is locked or its screen is off. Putting settings back is not.

### Tested

iPhone simulator, and Android 13 and 16 emulators. Not tried on a phone.

## 0.9.1

**Measure how smooth a tap is on Android.** There is no 0.9.0 release.

### New

- **`tap <ref> --frames`** shows the frames drawn after a tap: how many, how many were late, and the longest one with when it came. A frame is late when it missed the deadline Android gave it.
- **`tap <ref> --trace <file>`** saves a [Perfetto](https://ui.perfetto.dev) trace of the tap. It works together with `--frames`.

### Fixed

- `record` failed on an Android 13 emulator. A recording there stops by itself after 3 minutes, and `record start` says so.
- `record stop` says when a recording had already ended, and still prints the video's path.
- `record start` said that scrcpy was recording when it hadn't started after 15 seconds.

### Good to know

- Nothing reads the screen for 1.8 seconds after the tap, so the app isn't slowed down. `--expect` is checked after that.
- The output says when frames were left out or lost. A freeze between two frames is not counted as a slow frame.
- If a trace can't start, no tap is sent. If it can't be saved, the tap's result still prints. The trace is deleted from the device afterwards.
- `perf` keeps its own counts.

### Tested

Emulators at release. Later also a OnePlus with Android 13, whose display changes between 60 and 90 Hz.

## 0.8.0

**Android phones from Android 13, and recording on phones that block it.**

### New

- Android phones work from Android 13. Before, it was 14. Phones are still experimental.
- `record` works on phones that block Android's own screen recorder, through [scrcpy](https://github.com/Genymobile/scrcpy) 2.5 or newer. Install it yourself: `brew install scrcpy`.
- If scrcpy is needed but missing or too old, `record start` says so.

### Known problem

- `record` fails on an Android 13 emulator. 0.9.1 fixes it.

### Tested

Android 13 and 16 emulators at release. Later also a OnePlus with Android 13, recording included.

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
