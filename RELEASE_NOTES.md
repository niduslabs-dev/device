# Release notes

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
