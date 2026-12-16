package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeDevices(t *testing.T, lines ...string) {
	t.Helper()
	directory := t.TempDir()
	list := filepath.Join(directory, "devices")
	if err := os.WriteFile(list, []byte("List of devices attached\n"+strings.Join(lines, "\n")+"\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n[ \"$1 $2\" = \"devices -l\" ] || exit 1\nexec /bin/cat '" + list + "'\n"
	if err := os.WriteFile(filepath.Join(directory, "adb"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
}

const (
	emulatorLine = "emulator-5554          device product:sdk_gphone64_arm64 model:sdk_gphone64_arm64 device:emu64a transport_id:1"
	pixelLine    = "3A011FDJH000AB         device usb:1-1 product:shiba model:Pixel_8 device:shiba transport_id:2"
	samsungLine  = "R58M123ABC             device usb:1-2 product:dm1q model:SM_S911B device:dm1q transport_id:3"
)

func TestResolveAndroid(t *testing.T) {
	tests := []struct {
		name    string
		target  string
		lines   []string
		device  string
		code    string
		message []string
	}{
		{name: "emulator alone", target: "android", lines: []string{emulatorLine}, device: "android:emulator-5554"},
		{name: "phone alone", target: "android", lines: []string{pixelLine}, device: "android:3A011FDJH000AB"},
		{name: "emulator and phone", target: "android", lines: []string{emulatorLine, pixelLine}, code: "several_devices", message: []string{"android:emulator-5554", "android:3A011FDJH000AB", "# Pixel 8", "# sdk gphone64 arm64"}},
		{name: "two phones", target: "android", lines: []string{pixelLine, samsungLine}, code: "several_devices", message: []string{"# Pixel 8", "# SM S911B"}},
		{name: "nothing", target: "android", code: "no_device"},
		{name: "offline emulator", target: "android", lines: []string{"emulator-5556 offline"}, code: "no_device"},
		{name: "unauthorized", target: "android", lines: []string{"R58M123ABC unauthorized usb:1-2 transport_id:3"}, code: "device_unauthorized", message: []string{"unlock the phone and tap Allow"}},
		{name: "offline phone", target: "android", lines: []string{"R58M123ABC offline usb:1-2"}, code: "device_offline", message: []string{"offline"}},
		{name: "no permissions", target: "android", lines: []string{"R58M123ABC no permissions; see [http://developer.android.com/tools/device.html] usb:1-2"}, code: "device_unavailable", message: []string{"no permissions"}},
		{name: "ready emulator beside an unauthorized phone", target: "android", lines: []string{emulatorLine, "R58M123ABC unauthorized"}, device: "android:emulator-5554"},
		{name: "wireless is not picked", target: "android", lines: []string{emulatorLine, "192.168.1.20:5555 device model:Pixel_8", "adb-3A011-x._adb-tls-connect._tcp device model:Pixel_8"}, device: "android:emulator-5554"},
		{name: "daemon noise", target: "android", lines: []string{"* daemon started successfully", pixelLine}, device: "android:3A011FDJH000AB"},
		{name: "named phone", target: "android:R58M123ABC", lines: []string{pixelLine, samsungLine}, device: "android:R58M123ABC"},
		{name: "named wireless", target: "android:192.168.1.20:5555", lines: []string{"192.168.1.20:5555 device"}, device: "android:192.168.1.20:5555"},
		{name: "named unauthorized", target: "android:R58M123ABC", lines: []string{"R58M123ABC unauthorized usb:1-2"}, code: "device_unauthorized", message: []string{"tap Allow"}},
		{name: "named authorizing", target: "android:R58M123ABC", lines: []string{"R58M123ABC authorizing usb:1-2"}, code: "device_unauthorized"},
		{name: "named offline", target: "android:R58M123ABC", lines: []string{"R58M123ABC offline"}, code: "device_offline"},
		{name: "named recovery", target: "android:R58M123ABC", lines: []string{"R58M123ABC recovery"}, code: "device_unavailable"},
		{name: "named absent", target: "android:R58M123ABC", lines: []string{pixelLine}, code: "no_device", message: []string{"doesn't see R58M123ABC"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fakeDevices(t, test.lines...)
			device, err := resolveTarget(test.target)
			if test.code == "" {
				if err != nil || device != test.device {
					t.Fatalf("got %q, %v", device, err)
				}
				return
			}
			if err == nil || codeOf(err) != test.code {
				t.Fatalf("got %q, %v, want %s", device, err, test.code)
			}
			for _, part := range test.message {
				if !strings.Contains(err.Error(), part) {
					t.Fatalf("%q does not contain %q", err, part)
				}
			}
		})
	}
}

func TestNamedEmulatorDoesNotListDevices(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if device, err := resolveTarget("android:emulator-5554"); err != nil || device != "android:emulator-5554" {
		t.Fatalf("got %q, %v", device, err)
	}
}
