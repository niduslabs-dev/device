package react

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"niduslabs.dev/device/internal/protocol"
)

func TestRedactString(t *testing.T) {
	opaque := strings.Repeat("a1B2", 12)
	for in, want := range map[string]string{
		"Dinner at 8":                            "Dinner at 8",
		"123e4567-e89b-12d3-a456-426614174000":   "123e4567-e89b-12d3-a456-426614174000",
		"averyveryverylongwordwithoutanydigitsx": "averyveryverylongwordwithoutanydigitsx",
		opaque:                                   "[redacted]",
		opaque + "…":                             "[redacted]…",
		"key is " + opaque + " ok":               "key is [redacted] ok",
		"Bearer abc123":                          "Bearer [redacted]",
		"eyJhbGciOi.eyJzdWIi.sig":                "[redacted]",
		"https://x.test/a?token=abc&page=2":      "https://x.test/a?token=[redacted]&page=2",
	} {
		if got := redactString(in); got != want {
			t.Errorf("redactString(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRedactComponent(t *testing.T) {
	for _, test := range []struct{ in, want string }{
		{`{"props":{"title":"Home","accessToken":"abc","password":"hunter2","hasToken":true}}`,
			`{"props":{"title":"Home","accessToken":"[redacted]","password":"[redacted]","hasToken":true}}`},
		{`{"props":{"headers":{"Authorization":"x","Cookie":"y","Accept":"json"}}}`,
			`{"props":{"headers":{"Authorization":"[redacted]","Cookie":"[redacted]","Accept":"json"}}}`},
		{`{"state":[{"session":{"clientSecret":{"a":1}}},[["set-cookie","s=1"],["accept","json"]]]}`,
			`{"state":[{"session":{"clientSecret":"[redacted]"}},[["set-cookie","[redacted]"],["accept","json"]]]}`},
		{`{"props":{"secureTextEntry":true,"value":"hunter2"},"state":["hunter2"]}`,
			`{"props":{"secureTextEntry":true,"value":"[redacted]"},"state":["[redacted]"]}`},
	} {
		var got, want protocol.Component
		if json.Unmarshal([]byte(test.in), &got) != nil || json.Unmarshal([]byte(test.want), &want) != nil {
			t.Fatal("bad fixture")
		}
		redactComponent(&got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s\n got %#v\nwant %#v", test.in, got, want)
		}
	}
}

func TestPick(t *testing.T) {
	page := func(app, device, id string) target {
		p := target{AppID: app, DeviceName: device, Description: "React Native Bridgeless", Socket: "ws://x/" + id}
		p.ReactNative.Device = id
		return p
	}
	targets := []target{page("a", "iPhone 18 Pro", "1"), page("a", "pixel - 16 - API 36", "2"), page("b", "iPhone 18 Pro", "3")}
	for _, test := range []struct{ app, device, socket, err string }{
		{"a", "iPhone 18 Pro", "ws://x/1", ""},
		{"a", "pixel", "ws://x/2", ""},
		{"a", "iPhone 18", "", "not from this device"},
		{"c", "pixel", "", "not connected to Metro"},
	} {
		got, err := pick(targets, test.app, test.device)
		if test.err == "" && (err != nil || got.Socket != test.socket) || test.err != "" && (err == nil || !strings.Contains(err.Error(), test.err)) {
			t.Errorf("pick(%s, %s) = %s, %v", test.app, test.device, got.Socket, err)
		}
	}
	if _, err := pick(append(targets, page("a", "iPhone 18 Pro", "4")), "a", "iPhone 18 Pro"); err == nil {
		t.Error("two devices with one name were not refused")
	}
}

// metro serves a target list and a debugger socket that answers one evaluate with value, in two fragments after a ping.
func metro(t *testing.T, value string) int {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/list" {
			fmt.Fprint(w, `[{"appId":"app","description":"React Native Bridgeless","deviceName":"phone","webSocketDebuggerUrl":"ws://elsewhere/inspector/debug?page=1"}]`)
			return
		}
		conn, buffered, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		fmt.Fprint(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		sent, err := clientMessage(buffered.Reader)
		if err != nil || !bytes.Contains(sent, []byte(`"method":"Runtime.evaluate"`)) {
			t.Errorf("sent %q, %v", sent, err)
			return
		}
		reply, _ := json.Marshal(map[string]any{"id": 1, "result": map[string]any{"result": map[string]any{"value": value}}})
		serve := func(first byte, payload []byte) {
			head := binary.BigEndian.AppendUint16([]byte{first, length16}, uint16(len(payload)))
			conn.Write(append(head, payload...))
		}
		serve(finalFrame|0x9, nil)
		serve(opText, reply[:10])
		serve(finalFrame|opContinuation, reply[10:])
	}))
	t.Cleanup(server.Close)
	_, port, _ := net.SplitHostPort(server.Listener.Addr().String())
	number, _ := strconv.Atoi(port)
	return number
}

func clientMessage(reader *bufio.Reader) ([]byte, error) {
	head, err := reader.Peek(2)
	if err != nil {
		return nil, err
	}
	size, offset := int(head[1]&^maskedFrame), 2
	switch size {
	case length16:
		offset = 4
	case length64:
		offset = 10
	}
	head, err = reader.Peek(offset)
	if err != nil {
		return nil, err
	}
	if size == length16 {
		size = int(binary.BigEndian.Uint16(head[2:]))
	} else if size == length64 {
		size = int(binary.BigEndian.Uint64(head[2:]))
	}
	frame := make([]byte, offset+4+size)
	for read := 0; read < len(frame); {
		n, err := reader.Read(frame[read:])
		if err != nil {
			return nil, err
		}
		read += n
	}
	payload := frame[offset+4:]
	for index := range payload {
		payload[index] ^= frame[offset+index%4]
	}
	return payload, nil
}

func TestRead(t *testing.T) {
	port := metro(t, `{"components":[{"depth":0,"name":"Home","props":{"token":"abc"},"state":[3]}],"omitted":2}`)
	result, err := Read(context.Background(), port, "app", "phone", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Components) != 1 || result.Omitted != 2 || result.Components[0].Props["token"] != redacted {
		t.Fatalf("%#v", result)
	}
}

func TestReadErrors(t *testing.T) {
	for value, want := range map[string]string{`{"error":"release"}`: "release build", `{"error":"no-hook"}`: "no React DevTools hook"} {
		if _, err := Read(context.Background(), metro(t, value), "app", "phone", ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", value, err)
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if _, err := Read(context.Background(), port, "app", "phone", ""); err == nil || !strings.Contains(err.Error(), "no Metro") {
		t.Errorf("closed port: %v", err)
	}
}
