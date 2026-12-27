#!/usr/bin/env bash
# A short run of the built binary against a booted emulator-5554 on Linux:
#   emulator-e2e.sh path/to/device
set -euo pipefail
device=$1
serial=emulator-5554
work=$(mktemp -d)
id=
waiter=

# The setting that shows the software keyboard next to a hardware one, while the check changes it.
hard_keyboard=
restore_hard_keyboard() {
    case "$hard_keyboard" in
    "") ;;
    null) adb -s "$serial" shell settings delete secure show_ime_with_hard_keyboard >/dev/null ;;
    *) adb -s "$serial" shell settings put secure show_ime_with_hard_keyboard "$hard_keyboard" ;;
    esac
    hard_keyboard=
}

# Whether the trail was on or off, while the check needs it on or changes it.
trail_was=

# What a failed run needs to be explained: the step, what is in front, what was sent and what the
# system did with its screens.
explain() {
    printf '::error::the step "%s" ended with exit code %s\n' "$step" "$1"
    echo "::group::The device and the session at the failure"
    in_front || true
    if [ -n "$id" ]; then
        local number
        number=$("$device" trail --json | jq -er '.sessions[0].number') && "$device" trail "$number" | tail -n 25 || true
    fi
    adb -s "$serial" logcat -d -v time -b events | grep -E 'wm_(create|finish|restart|new_intent|on_top|set_resumed|relaunch|task_moved)|am_(crash|anr|kill|proc_died|low_memory)' | tail -n 40 || true
    echo "::endgroup::"
}

finish() {
    local code=$?
    [ "$code" -eq 0 ] || explain "$code" || true
    restore_hard_keyboard || true
    [ -z "$waiter" ] || kill "$waiter" 2>/dev/null || true
    [ -z "$id" ] || timeout 60 "$device" "$id" done >/dev/null 2>&1 || true
    [ -z "$trail_was" ] || "$device" trail "$trail_was" >/dev/null 2>&1 || true
    rm -rf "$work"
}
trap finish EXIT

# Only the displays: the full dump can also hold the windows from an app's last freeze.
in_front() { adb -s "$serial" shell dumpsys window displays | grep -E 'mCurrentFocus|mFocusedApp'; }
night_mode() { adb -s "$serial" shell cmd uimode night | tr -d '\r' | sed -n 's/^Night mode: //p'; }
# No font scale means 1.0, and Android can write that itself.
font_scale() { adb -s "$serial" shell settings get system font_scale | tr -d '\r' | sed 's/^null$/1.0/'; }
# settings_are <night mode> <font scale> <when>
settings_are() {
    [ "$(night_mode)" = "$1" ] && [ "$(font_scale)" = "$2" ] || fail "$3: night mode $(night_mode) and font scale $(font_scale), want $1 and $2"
}

step=start
step() { step=$1; printf '\n==> %s  (%ss)\n' "$1" "$SECONDS"; }
fail() { printf '::error::%s\n' "$1"; exit 1; }
# d <command> runs it in the session. A failure is also printed on stderr, because most callers
# capture the output. Only the command's name is, since the rest can hold typed text.
d() {
    local code=0 text
    text=$(timeout 90 "$device" "$id" "$@") || code=$?
    [ -z "$text" ] || printf '%s\n' "$text"
    [ "$code" -eq 0 ] || printf 'device %s exited with %s: %s\n' "$1" "$code" "$text" >&2
    return "$code"
}
# ref <jq filter on an element> prints the ref of the first element on screen that matches.
ref() { d see --json | jq -er "[.elements[] | select($1)][0].ref"; }
has() { grep -qiE -- "$1" <<< "$2" || fail "expected /$1/ in:
$2"; }

step "use ios says it needs a Mac"
if out=$("$device" use ios --as ci 2>&1); then fail "use ios succeeded on Linux"; fi
[ "$(wc -l <<< "$out")" -eq 1 ] || fail "use ios printed more than one line: $out"
has "need a Mac" "$out"

step "use"
trail_was=$("$device" trail --json | jq -er 'if .on then "on" else "off" end')
"$device" trail on
id=$(timeout 90 "$device" use android --as ci)
status=$("$device")
has "$serial is taken by \"ci\"" "$status"
if out=$("$device" use android --as second 2>&1); then fail "a second session got the device"; else code=$?; fi
[ "$code" -eq 3 ] || fail "a taken device exited with $code, not 3: $out"

step "open Settings"
# A cold emulator can have no active window for a while after the app is started.
out=$(d open com.android.settings) || out=$(d wait "Network & internet" --timeout 60)
echo "$out"

step "verified tap"
adb -s "$serial" shell am force-stop com.android.settings
adb -s "$serial" shell am start -W -a android.settings.SETTINGS >/dev/null
d wait "Network & internet" --timeout 30 >/dev/null
row=$(ref '.label == "Network & internet"')
out=$(d tap "$row" --expect "Airplane mode")
echo "$out"
has "Airplane mode" "$out"

step "see and diff"
adb -s "$serial" shell am start -W -a android.settings.DATE_SETTINGS >/dev/null
out=$(d see)
echo "$out"
switch=$(ref '(.value == "on" or .value == "off") and .role == "switch"')
out=$(d tap "$switch")
echo "$out"
has "(on → off|off → on)" "$out"
has "unchanged" "$out"

step "quick taps"
out=$(d taps "$switch:x4" --gap 300ms --json)
echo "$out"
# After a late tap the next ones catch up, but stay two thirds of the gap apart. No tap comes before its
# time, so four taps take at least three gaps and the longest one is at least what was asked.
jq -e '.taps | .taps == 4 and (has("stopped_after") | not) and .measured_gap_ms >= 195 and .longest_gap_ms >= 295' <<< "$out" >/dev/null || fail "the switch did not get four taps 300 ms apart: $(jq -c '[.taps, .note]' <<< "$out")"

step "type"
# On a slow emulator the search screen can close again while it loads, and its field moves until
# it has loaded. type replaces the field's text, so it is safe to try again.
typed=
for _ in $(seq 20); do
    if field=$(ref '.role == "text-field" or .role == "search-field"'); then
        if d type "$field" "battery" >/dev/null; then
            sleep 2
            if grep -qF '= "battery"' <<< "$(d see)"; then
                typed=1
                break
            fi
        fi
    else
        adb -s "$serial" shell am start -W -a android.settings.APP_SEARCH_SETTINGS >/dev/null
    fi
    sleep 2
done
[ -n "$typed" ] || fail "could not type in the search field: $(d see)"
out=$(d see)
echo "$out"
has '= "battery"' "$out"

step "the focus after type"
touch_mode() { adb -s "$serial" shell dumpsys window | grep -q 'mInTouchMode=true'; }
"$(dirname "$0")/../fixtures/focus/build.sh" "$work/focus" >/dev/null
d install "$work/focus/focus.apk" >/dev/null
form=dev.niduslabs.focusform
# A new screen after each type: out of touch mode, Android would give its first field the focus by itself.
for run in 1 2 3; do
    d relaunch "$form" >/dev/null
    out=$(d see)
    has '"Focus: none"' "$out"
    d type "$(ref '.label == "First"')" "a$run" >/dev/null
    has '"Focus: First"' "$(d see)"
    d type "$(ref '.label == "Second"')" "b$run" >/dev/null
    out=$(d see)
    has '"Focus: Second"' "$out"
    has '= "b'"$run"'"' "$out"
    touch_mode || fail "the device is not in touch mode after type"
done
# Focusing Second here would give First the focus for a moment, so it only gets its text.
d relaunch "$form" >/dev/null
d type "$(ref '.label == "Second"')" "alone" >/dev/null
out=$(d see)
echo "$out"
has '= "alone"' "$out"
has '"No problem"' "$out"
d stop "$form" >/dev/null
adb -s "$serial" uninstall "$form" >/dev/null

step "scroll and swipe with the keyboard up"
hard_keyboard=$(adb -s "$serial" shell settings get secure show_ime_with_hard_keyboard | tr -d '\r')
adb -s "$serial" shell settings put secure show_ime_with_hard_keyboard 1
field_filter='.role == "text-field" or .role == "search-field"'
field_text() { d see --json | jq -er "[.elements[] | select($field_filter)][0].value"; }
keyboard_up() {
    local state
    state=$(adb -s "$serial" shell dumpsys input_method) && grep -q 'mInputShown=true' <<< "$state"
}
# Each gesture gets its own search, because one can close the keyboard, and the search screen can
# close by itself on a slow emulator. A check without the keyboard proves nothing.
search_with_keyboard() {
    adb -s "$serial" shell am start -W -a android.settings.APP_SEARCH_SETTINGS >/dev/null
    sleep 2
    for _ in $(seq 10); do
        if ! field=$(ref "$field_filter"); then
            adb -s "$serial" shell am start -W -a android.settings.APP_SEARCH_SETTINGS >/dev/null
        elif d type "$field" "ho" >/dev/null && field=$(ref "$field_filter") && d tap "$field" >/dev/null; then
            sleep 2
            if keyboard_up && [ "$(field_text)" = "ho" ]; then return; fi
        fi
        sleep 1
    done
    fail "the software keyboard did not come up before $1, so it was not checked: $(d see)"
}
# Android ends the search app about twice in the first minutes after a boot, when the app turns its own
# parts on or off, and the screen under it comes to the front. Only the system's own record of that,
# for the process that was there before the command, excuses a lost search screen.
search_app=com.google.android.settings.intelligence
search_pid() { adb -s "$serial" shell pidof "$search_app" | tr -d '\r' || true; }
# ended_by_android <process id>
ended_by_android() {
    local events
    [ -n "$1" ] || return 1
    events=$(adb -s "$serial" logcat -d -b events) || return 1
    grep -qE "am_kill *: \[[0-9]+,$1,$search_app,-?[0-9]+,change $search_app\]" <<< "$events"
}
# over_keyboard <command> runs it with the keyboard up over a search and sets out to its output. It
# starts over only when Android ended the search app meanwhile, so each command is really checked.
over_keyboard() {
    local command=$1 pid problem text
    for _ in 1 2 3; do
        search_with_keyboard "$command"
        pid=$(search_pid)
        problem=
        # shellcheck disable=SC2086
        if ! out=$(d $command 2>&1); then
            problem="$command with the keyboard up: $out"
        elif [ "$command" = hide-keyboard ]; then
            # It looks for the keyboard the way gestures do, so this shows that they could see it.
            if grep -q "No keyboard is up" <<< "$out"; then problem="device did not see the keyboard that was up"; fi
        # Read at once: only the text matters, and the screen may close later.
        elif ! text=$(field_text); then
            problem="the search field is gone after $command, which printed: $out"
        elif [ "$text" != "ho" ]; then
            fail "$command changed the field's text from \"ho\" to \"$text\""
        fi
        if [ -z "$problem" ]; then
            echo "$command: checked with the keyboard up"
            return
        fi
        ended_by_android "$pid" || fail "$problem"
        echo "$command: Android ended the search app meanwhile, so it is checked again"
    done
    fail "Android ended the search app three times during $command, so it was not checked"
}
for command in "scroll down" "scroll up" "swipe up" "swipe down" hide-keyboard; do
    over_keyboard "$command"
done
restore_hard_keyboard
out=$(d see)

step "back"
before=$out
for _ in 1 2 3; do
    out=$(d back)
    out=$(d see)
    [ "$out" != "$before" ] && break
done
echo "$out"
[ "$out" != "$before" ] || fail "back changed nothing"

step "screenshot"
shot=$(d shot "$work/shot.png")
[ "$(head -c 4 "$shot" | tail -c 3)" = PNG ] || fail "$shot is not a PNG"

step "swipe up and down"
d open com.android.settings >/dev/null
adb -s "$serial" shell am force-stop com.android.settings
adb -s "$serial" shell am start -W -a android.settings.SETTINGS >/dev/null
d wait "Network & internet" --timeout 30 >/dev/null
top=$(d see)
row=$(ref '.label == "Network & internet"')
out=$(d swipe up)
echo "$out"
[ "$(d see)" != "$top" ] || fail "swipe up did not move the list"
# One swipe down covers less than a fling up, so it can take a few to get back.
for _ in 1 2 3 4 5; do
    d swipe down >/dev/null
    if row=$(ref '.label == "Network & internet"'); then break; fi
done
[ -n "$row" ] || fail "swipe down did not bring the top of the list back"
d swipe down "$row" >/dev/null
has "com.android.settings" "$(in_front)"
if grep -q "NotificationShade" <<< "$(in_front)"; then fail "a swipe down opened the notification shade"; fi

step "stop"
row=$(ref '.label == "Network & internet"')
out=$(d stop)
echo "$out"
has "^Stopped com.android.settings$" "$out"
if out=$(d tap "$row" 2>&1); then fail "a ref from before stop was tapped"; fi
has "nothing was sent" "$out"
for _ in 1 2 3 4 5; do
    front=$(in_front)
    grep -q "com.android.settings" <<< "$front" || break
    sleep 1
done
if grep -q "com.android.settings" <<< "$front"; then fail "Settings is still in front: $front"; fi
# Android may have started the app's process again in the background.
has "^(Stopped com.android.settings|com.android.settings was not running)$" "$(d stop com.android.settings)"

step "logs and perf"
d open com.android.settings >/dev/null
d logs --last 5m >/dev/null
out=$(d perf)
echo "$out"
has "memory +[0-9]+ MB" "$out"

step "tap with frame times"
adb -s "$serial" shell am force-stop com.android.settings
adb -s "$serial" shell am start -W -a android.settings.SETTINGS >/dev/null
d wait "Network & internet" --timeout 30 >/dev/null
row=$(ref '.label == "Network & internet"')
out=$(d tap "$row" --frames --expect "Airplane mode" --json)
jq .frames <<< "$out"
jq -e '.frames | (has("unavailable") | not) and .refresh_hz > 0 and .drawn + (.marked // 0) > 0 and .late <= .drawn and (.drawn == 0 or (.no_deadline // 0) < .drawn)' <<< "$out" >/dev/null || fail "no frame times after the tap"
# A wait is reported only when Android's list has one, so it may be missing.
jq -e '.frames | (has("longest_wait_ms") | not) or (.longest_wait_ms > 0 and .longest_wait_ms <= .longest_ms)' <<< "$out" >/dev/null || fail "the longest frame's wait does not fit in the frame"
jq -e '[.elements[] | select(.label == "Airplane mode")] | length > 0' <<< "$out" >/dev/null || fail "the screen did not follow the frame times"
d back >/dev/null
row=$(ref '.label == "Network & internet"')
out=$(d tap "$row" --frames)
echo "$out"
has "^frames +[0-9]+ drawn by com.android.settings|started and finished no countable frame" "$out"

step "tap with a trace"
d back >/dev/null
row=$(ref '.label == "Network & internet"')
out=$(d tap "$row" --trace "$work/tap.pftrace" --frames)
echo "$out"
has "^trace +$work/tap.pftrace" "$out"
has "^frames +[0-9]+ drawn by com.android.settings|started and finished no countable frame" "$out"
ls -l "$work/tap.pftrace"
grep -qa "com.android.settings" "$work/tap.pftrace" || fail "the trace does not name the app"
left=$(adb -s "$serial" shell 'ls /data/misc/perfetto-traces; ps -A -o ARGS' | grep nidus-device-trace || true)
[ -z "$left" ] || fail "left on the device: $left"

step "record"
out=$(d record start)
echo "$out"
if [ "$(adb -s "$serial" shell getprop ro.build.version.sdk | tr -d '\r')" -eq 33 ]; then
    has "stops by itself after 3 minutes" "$out"
fi
d scroll down >/dev/null
sleep 2
d scroll up >/dev/null
video=$(d record stop "$work/video.mp4" 2>"$work/note")
if grep -q "by itself" "$work/note"; then fail "the recording ended early: $(cat "$work/note")"; fi
[ -s "$video" ] || fail "no video at $video"

step "a password field"
# The screen to choose a new lock password. Nothing is set unless its Next button is tapped.
secret=trailSecret42
typed=
for _ in $(seq 10); do
    adb -s "$serial" shell am force-stop com.android.settings
    adb -s "$serial" shell am start -W -a android.app.action.SET_NEW_PASSWORD >/dev/null
    sleep 2
    # With a fingerprint sensor the row names that first, such as "Pixel Imprint + Password".
    if row=$(ref '.label | test("^(.+ \\+ )?Password$")') && d tap "$row" >/dev/null; then
        sleep 2
        if field=$(ref "$field_filter") && d type "$field" "$secret" >/dev/null; then
            typed=1
            break
        fi
    fi
done
[ -n "$typed" ] || fail "could not type in a password field: $(d see)"
d see
adb -s "$serial" shell am force-stop com.android.settings
has "verified successfully" "$(adb -s "$serial" shell locksettings verify 2>&1)"

step "appearance and text size"
first_night=$(night_mode)
first_font=$(font_scale)
adb -s "$serial" shell cmd uimode night auto >/dev/null
adb -s "$serial" shell settings put system font_scale 1.15
settings_are auto 1.15 "before set"
d open com.android.settings >/dev/null
out=$(d set appearance dark)
echo "$out"
has "^Appearance is dark" "$out"
settings_are yes 1.15 "after set appearance dark"
out=$(d set appearance light)
has "^Appearance is light" "$out"
settings_are no 1.15 "after set appearance light"
out=$(d set text-size accessibility)
echo "$out"
has "^Text size is accessibility" "$out"
settings_are no 2.0 "after set text-size"

step "done"
d done
settings_are auto 1.15 "after done"
ended=$id
id=
has "No devices are reserved" "$("$device")"
if out=$("$device" "$ended" see 2>&1); then fail "a call worked after done"; fi

step "a killed runner frees the device"
adb -s "$serial" shell cmd uimode night custom_schedule >/dev/null
adb -s "$serial" shell settings delete system font_scale >/dev/null
settings_are custom_schedule 1.0 "before set"
id=$(timeout 90 "$device" use android --as doomed)
d see >/dev/null
d set appearance dark >/dev/null
d set text-size large >/dev/null
settings_are yes 1.3 "before the kill"
pids=()
for proc in /proc/[0-9]*; do
    args=()
    mapfile -d '' -t args 2>/dev/null < "$proc/cmdline" || continue
    if [ "${#args[@]}" -eq 2 ] && [ "${args[0]}" = "$device" ] && [ "${args[1]}" = __run ]; then
        pids+=("${proc#/proc/}")
    fi
done
[ "${#pids[@]}" -eq 1 ] || fail "expected one runner, found ${#pids[@]}"
kill -KILL "${pids[0]}"
killed=$SECONDS
id=
id=$(timeout 90 "$device" use android --as survivor)
echo "reserved again after $((SECONDS - killed))s"
settings_are custom_schedule 1.0 "after the next use"
has "$serial is taken by \"survivor\"" "$("$device")"
d see >/dev/null

step "a second session waits for its turn"
timeout 120 "$device" use android --as waiter --wait 90s >"$work/waiter" 2>"$work/waiting" &
waiter=$!
for _ in $(seq 20); do
    grep -q 'Waiting: "waiter"' <<< "$("$device")" && break
    sleep 0.5
done
has "taken by \"survivor\".*Waiting: \"waiter\"" "$("$device")"
d done
id=
wait "$waiter" || fail "the waiter did not get the device: $(cat "$work/waiting")"
waiter=
id=$(cat "$work/waiter")
cat "$work/waiting"
has "$serial is taken by \"waiter\"" "$("$device")"
d see >/dev/null
d done
id=
has "No devices are reserved" "$("$device")"

step "the trail of the first session"
"$device" trail
number=$("$device" trail --json | jq -er '[.sessions[] | select(.owner == "ci")][0].number')
has "^$number  android:$serial  \"ci\" .* steps  done" "$("$device" trail)"
"$device" trail "$number" >"$work/trail"
"$device" trail "$number" --json >"$work/trail.json"
head -n 40 "$work/trail"
grep -qE "tap e[0-9]+ --expect 'Airplane mode'  .*\"Network & internet\" at [0-9]+,[0-9]+" "$work/trail" || fail "the tap on Network & internet is not in the trail"
jq -e '[.saved[] | select(.op == "type" and .characters == ("battery" | length))] | length > 0' "$work/trail.json" >/dev/null || fail "the trail has no step that typed 7 characters"
# When typing was tried again, the field's own text on the screen before it is the word.
jq -e '[.saved[] | select(.op == "type") | del(.element)] | tostring | contains("battery") | not' "$work/trail.json" >/dev/null || fail "a type step has the typed word"
jq -e '[.saved[] | select(.op == "type")][-1] | .element.left_out == true and (.element | has("value") | not) and (has("characters") | not)' "$work/trail.json" >/dev/null || fail "the password field was not left out: $(jq -c '[.saved[] | select(.op == "type")][-1]' "$work/trail.json")"
if grep -qF "$secret" "$work/trail" "$work/trail.json"; then fail "the typed password is in the trail"; fi
tap_step=$(jq -er '[.saved[] | select(.op == "tap" and .element.label == "Network & internet")][0].n' "$work/trail.json")
out=$("$device" trail "$number" "$tap_step")
echo "$out"
has "^Sent to the device: yes, at [0-9]+,[0-9]+" "$out"
has '"Airplane mode"' "$out"

step "trail off and on"
saved_sessions() { "$device" trail --json | jq -er '.sessions | length'; }
one_session() {
    id=$(timeout 90 "$device" use android --as "$1")
    d see >/dev/null
    d done
    id=
}
before=$(saved_sessions)
has "^The trail is off" "$("$device" trail off)"
one_session unsaved
[ "$(saved_sessions)" = "$before" ] || fail "a session was saved while the trail was off"
has "^The trail is on" "$("$device" trail on)"
one_session saved
[ "$(saved_sessions)" = "$((before + 1))" ] || fail "a session was not saved after the trail was turned on"
has '"saved"' "$("$device" trail)"

adb -s "$serial" shell cmd uimode night "$first_night" >/dev/null
adb -s "$serial" shell settings put system font_scale "$first_font"

step "passed"
