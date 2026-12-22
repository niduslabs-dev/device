package session

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"niduslabs.dev/device/internal/protocol"
)

const keepDevice = "android:emulator-5554"

func lockOf(t *testing.T, device string) string {
	t.Helper()
	_, lockpath, err := paths(device)
	if err != nil {
		t.Fatal(err)
	}
	return lockpath
}

func onlyReserved(t *testing.T) Status {
	t.Helper()
	reserved, err := List()
	if err != nil || len(reserved) != 1 {
		t.Fatalf("list: %+v, %v", reserved, err)
	}
	return reserved[0]
}

func TestUseRefusesAKeepOutsideItsLimits(t *testing.T) {
	useFixture(t, "1m")
	for _, keep := range []time.Duration{-time.Minute, time.Second, defaultIdle, maxKeep + time.Second} {
		if _, _, err := Use(keepDevice, "test", keep); codeOf(err) != "usage" {
			t.Fatalf("%s: %v", keep, err)
		}
	}
	if reserved, err := List(); err != nil || len(reserved) != 0 {
		t.Fatalf("a refused use reserved %+v, %v", reserved, err)
	}
}

func TestKeepIsShownAndOutlastsTheDefault(t *testing.T) {
	useFixture(t, "300ms")
	id, _, err := Use(keepDevice, "driver", 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer Done(id)
	time.Sleep(1200 * time.Millisecond)
	view := onlyReserved(t)
	if view.Keep != "30m" || !strings.Contains(view.Describe(time.Now()), "last acted") || !strings.HasSuffix(view.Describe(time.Now()), "kept for up to 30m with no calls") {
		t.Fatalf("status %+v: %s", view, view.Describe(time.Now()))
	}
	if _, _, err := Use(keepDevice, "other", 0); codeOf(err) != "busy" || !strings.Contains(err.Error(), "up to 30m") {
		t.Fatalf("second caller: %v", err)
	}
	if response, err := Call(id, protocol.Request{Op: "see"}); err != nil || response.Failure != nil {
		t.Fatalf("%+v, %v", response, err)
	}
	if _, err := Done(id); err != nil {
		t.Fatal(err)
	}
	if held, err := lockHeld(lockOf(t, keepDevice)); err != nil || held {
		t.Fatalf("done left the device held: %v, %v", held, err)
	}
}

func TestExpiryNamesTheSessionsOwnLimit(t *testing.T) {
	useFixture(t, "1m")
	id, _, err := useResolved(keepDevice, "driver", 400*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	awaitFree(t, lockOf(t, keepDevice))
	if _, err := Call(id, protocol.Request{Op: "see"}); codeOf(err) != "session_expired" || !strings.Contains(err.Error(), "after 400ms with no calls") {
		t.Fatalf("call after expiry: %v", err)
	}
}

func TestACallRestartsTheKeep(t *testing.T) {
	useFixture(t, "1m")
	id, _, err := useResolved(keepDevice, "driver", 1500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer Done(id)
	for range 4 {
		time.Sleep(600 * time.Millisecond)
		if response, err := Call(id, protocol.Request{Op: "see"}); err != nil || response.Failure != nil {
			t.Fatalf("%+v, %v", response, err)
		}
	}
}

func TestAWarmRunnerTakesTheKeepOfEachSession(t *testing.T) {
	dir := warmFixture(t, "1m")
	useAndPark(t, "first")
	kept, _, err := useResolved(warmDevice, "driver", 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if view := onlyReserved(t); view.Keep != "30m" {
		t.Fatalf("status %+v", view)
	}
	if current, err := readRecord(kept); err != nil || current.Idle != 30*time.Minute {
		t.Fatalf("record %+v, %v", current, err)
	}
	if _, err := Done(kept); err != nil {
		t.Fatal(err)
	}
	plain, _, err := useDevice("plain")
	if err != nil {
		t.Fatal(err)
	}
	if view := onlyReserved(t); view.Keep != "" || strings.Contains(view.Describe(time.Now()), "kept") {
		t.Fatalf("the keep carried over: %+v", view)
	}
	if current, err := readRecord(plain); err != nil || current.Idle != time.Minute {
		t.Fatalf("record %+v, %v", current, err)
	}
	if _, err := Done(plain); err != nil {
		t.Fatal(err)
	}
	short, _, err := useResolved(warmDevice, "short", 300*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	awaitFree(t, lockOf(t, warmDevice))
	if _, err := Call(short, protocol.Request{Op: "see"}); codeOf(err) != "session_expired" || !strings.Contains(err.Error(), "after 300ms") {
		t.Fatalf("a taken over session did not end at its own limit: %v", err)
	}
	if starts(t, dir) != 1 {
		t.Fatalf("%d backends were started", starts(t, dir))
	}
}

func TestAKeepIsNotLostOnAWarmRunnerFromAnotherBuild(t *testing.T) {
	warmFixture(t, "1m")
	useAndPark(t, "first")
	sock, lockpath, _ := paths(warmDevice)
	body := `{"id":"abcd2345","owner":"newer","token":"t","binary":"another build","keep":1800000000000}`
	if status, _, err := send(sock, "POST", "/adopt", "t", []byte(body), adoptTimeout); err != nil || status != 412 {
		t.Fatalf("adopt from another build: %d, %v", status, err)
	}
	awaitFree(t, lockpath)
}

func TestRecordsAndStatusFromOtherVersions(t *testing.T) {
	useFixture(t, "10m")
	path, err := recordPath("abcd2345")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"device":"android:emulator-5554","ended":"expired"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Call("abcd2345", protocol.Request{Op: "see"}); codeOf(err) != "session_expired" || !strings.Contains(err.Error(), "after 10m with no calls") {
		t.Fatalf("a record without a limit: %v", err)
	}
	var view Status
	if err := json.Unmarshal([]byte(`{"device":"ios:A","owner":"old","op":"ready","reserved":true}`), &view); err != nil || view.Keep != "" {
		t.Fatalf("%+v, %v", view, err)
	}
	data, err := json.Marshal(Status{Device: "ios:A", Op: opReady})
	if err != nil || strings.Contains(string(data), "keep") {
		t.Fatalf("a session without --keep sends %s, %v", data, err)
	}
}

func TestLimitText(t *testing.T) {
	for limit, want := range map[time.Duration]string{
		10 * time.Minute: "10m", time.Hour: "1h", 90 * time.Second: "1m30s", 30*time.Minute + 30*time.Second: "30m30s",
	} {
		if got := limitText(limit); got != want {
			t.Errorf("%s: got %s, want %s", limit, got, want)
		}
	}
}
