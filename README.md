<div align="center">

  <a href="https://niduslabs.dev/device"><img src="docs/icon.png" width="112" alt="Device icon" /></a>

  <h1>Device</h1>

  <p><b>Give your coding agent a phone.</b></p>

  <p>One small CLI that lets it read, tap, type and scroll in the iOS Simulator and Android emulator.</p>

  <p>
    <a href="https://niduslabs.dev/device"><b>Website</b></a>
    &nbsp;·&nbsp;
    <a href="https://niduslabs.dev/device/docs"><b>Docs</b></a>
    &nbsp;·&nbsp;
    <a href="https://github.com/niduslabs-dev/device/releases"><b>Releases</b></a>
  </p>

  <img src="docs/img/session.svg" width="760" alt="A terminal session. device use ios reserves the simulator and prints a short id. open prints the Settings screen, one element per line. tap with --expect opens Home Screen & App Library. A tap on a switch prints only what changed, a second tap puts it back, and done releases the simulator." />

</div>

## Install

```sh
brew install niduslabs-dev/tap/device
```

Then teach your agent to use it:

```sh
npx skills add niduslabs-dev/skills -g -s device
```

It runs on macOS, and on Linux for Android. Android phones over USB or Wi-Fi work experimentally: [docs/android-phones.md](docs/android-phones.md). [Other ways to install](https://niduslabs.dev/device/docs#install)

## Use

```sh
id=$(device use ios --as "my agent")    # reserve it, get a session id
device $id open com.apple.Preferences   # open an app, print its screen
device $id tap e7 --expect About        # tap a ref, wait for the next screen
device $id done                         # release it
```

- **The screen as text.** One line per element, each with a ref to tap.
- **Only what changed.** After a tap, a short list of changes instead of the whole screen.
- **One agent at a time.** Each device is reserved, so agents don't step on each other.

Every command, error and limit is in the [docs](https://niduslabs.dev/device/docs).

## Build from source

With Go 1.24 or newer. On a Mac with Xcode, run `./internal/ios/build-runner.sh` first.

```sh
go build -o device ./cmd/device
```

Working on the code: [AGENTS.md](AGENTS.md). License: [GPL-3.0](LICENSE).
