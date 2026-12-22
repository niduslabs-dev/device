package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeDevices(t *testing.T, lines ...string) {
	t.Helper()
	fakeADB(t, nil, lines...)
}

// fakeADB puts an adb on PATH that lists lines and answers `-s <serial> shell getprop ro.serialno`
// from serialNumbers. It returns a file that logs every serial asked for its serial number.
func fakeADB(t *testing.T, serialNumbers map[string]string, lines ...string) string {
	t.Helper()
	directory := t.TempDir()
	list := filepath.Join(directory, "devices")
	if err := os.WriteFile(list, []byte("List of devices attached\n"+strings.Join(lines, "\n")+"\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	asked := filepath.Join(directory, "asked")
	script := "#!/bin/sh\nif [ \"$1 $2\" = \"devices -l\" ]; then exec /bin/cat '" + list + "'; fi\n" +
		"[ \"$1 $3 $4 $5\" = \"-s shell getprop ro.serialno\" ] || exit 1\necho \"$2\" >> '" + asked + "'\ncase \"$2\" in\n"
	for serial, number := range serialNumbers {
		script += "'" + serial + "') echo '" + number + "' ;;\n"
	}
	script += "*) echo 'error: device not found' >&2; exit 1 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(directory, "adb"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	return asked
}

const (
	emulatorLine = "emulator-5554          device product:sdk_gphone64_arm64 model:sdk_gphone64_arm64 device:emu64a transport_id:1"
	pixelLine    = "3A011FDJH000AB         device usb:1-1 product:shiba model:Pixel_8 device:shiba transport_id:2"
	samsungLine  = "R58M123ABC             device usb:1-2 product:dm1q model:SM_S911B device:dm1q transport_id:3"
	lynxUSBLine  = "41281JEHN05920         device usb:1-1 product:lynx_beta model:Pixel_7a device:lynx transport_id:4"
	lynxMDNSLine = "adb-41281JEHN05920-mKCWg6._adb-tls-connect._tcp device product:lynx_beta model:Pixel_7a device:lynx transport_id:5"
	lynxIPLine   = "192.168.88.7:40395     device product:lynx_beta model:Pixel_7a device:lynx transport_id:6"
	lynxMDNS     = "adb-41281JEHN05920-mKCWg6._adb-tls-connect._tcp"
)

func TestResolveAndroidWiFi(t *testing.T) {
	lynx := map[string]string{"192.168.88.7:40395": "41281JEHN05920"}
	tests := []struct {
		name    string
		lines   []string
		device  string
		code    string
		message []string
		absent  []string
		asked   string
	}{
		{name: "Wi-Fi only, mDNS", lines: []string{lynxMDNSLine}, device: "android:" + lynxMDNS},
		{name: "Wi-Fi only, ip:port", lines: []string{lynxIPLine}, device: "android:192.168.88.7:40395"},
		{name: "USB and mDNS, same phone", lines: []string{lynxMDNSLine, lynxUSBLine}, device: "android:41281JEHN05920"},
		{name: "USB and ip:port, same phone", lines: []string{lynxIPLine, lynxUSBLine}, device: "android:41281JEHN05920", asked: "192.168.88.7:40395\n"},
		{name: "USB, mDNS and ip:port, same phone", lines: []string{lynxIPLine, lynxMDNSLine, lynxUSBLine}, device: "android:41281JEHN05920", asked: "192.168.88.7:40395\n"},
		{name: "mDNS and ip:port, same phone", lines: []string{lynxIPLine, lynxMDNSLine}, device: "android:" + lynxMDNS, asked: "192.168.88.7:40395\n"},
		{name: "Wi-Fi phone and emulator", lines: []string{emulatorLine, lynxMDNSLine}, code: "several_devices", message: []string{"android:emulator-5554", "android:" + lynxMDNS + " --as <name>  # Pixel 7a (Wi-Fi)"}},
		{name: "ip:port phone and emulator", lines: []string{emulatorLine, lynxIPLine}, code: "several_devices", message: []string{"android:emulator-5554", "android:192.168.88.7:40395 --as <name>  # Pixel 7a (Wi-Fi)"}},
		{name: "two phones, one on Wi-Fi", lines: []string{pixelLine, lynxIPLine}, code: "several_devices", message: []string{"android:3A011FDJH000AB --as <name>  # Pixel 8\n", "android:192.168.88.7:40395 --as <name>  # Pixel 7a (Wi-Fi)"}, asked: "192.168.88.7:40395\n"},
		{name: "unreadable serial number is listed", lines: []string{pixelLine, "10.0.0.5:5555 device model:Pixel_6"}, code: "several_devices", message: []string{"# Pixel 8", "# Pixel 6 (Wi-Fi)"}, asked: "10.0.0.5:5555\n"},
		{name: "loopback emulator listed once", lines: []string{emulatorLine, "127.0.0.1:5555 device product:sdk_gphone64_arm64 model:sdk_gphone64_arm64"}, device: "android:emulator-5554"},
		{name: "emulator only asks nothing", lines: []string{emulatorLine}, device: "android:emulator-5554"},
		{name: "offline Wi-Fi phone", lines: []string{"192.168.88.7:40395 offline"}, code: "device_offline", message: []string{"over Wi-Fi", "Wireless debugging"}, absent: []string{"cable"}},
		{name: "offline Wi-Fi beside USB", lines: []string{"adb-41281JEHN05920-mKCWg6._adb-tls-connect._tcp offline", lynxUSBLine}, device: "android:41281JEHN05920"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			asked := fakeADB(t, lynx, test.lines...)
			device, err := resolveTarget(context.Background(), "android")
			if test.code == "" {
				if err != nil || device != test.device {
					t.Fatalf("got %q, %v", device, err)
				}
			} else {
				if err == nil || codeOf(err) != test.code {
					t.Fatalf("got %q, %v, want %s", device, err, test.code)
				}
				for _, part := range test.message {
					if !strings.Contains(err.Error(), part) {
						t.Fatalf("%q does not contain %q", err, part)
					}
				}
				for _, part := range test.absent {
					if strings.Contains(err.Error(), part) {
						t.Fatalf("%q contains %q", err, part)
					}
				}
				if strings.Count(err.Error(), "device use") != strings.Count(err.Error(), "\n") {
					t.Fatalf("a device is listed twice or a line is not a device: %q", err)
				}
			}
			log, _ := os.ReadFile(asked)
			if string(log) != test.asked {
				t.Fatalf("asked for serial numbers of %q, want %q", log, test.asked)
			}
		})
	}
}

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
			device, err := resolveTarget(context.Background(), test.target)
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
	if device, err := resolveTarget(context.Background(), "android:emulator-5554"); err != nil || device != "android:emulator-5554" {
		t.Fatalf("got %q, %v", device, err)
	}
}
