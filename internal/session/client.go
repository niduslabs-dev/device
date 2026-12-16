package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"
)

const maxResponseBytes = 8 << 20

// Call sends one JSON request from in to the device's runner and writes the response to out.
func Call(rawDevice, token string, in io.Reader, out io.Writer) error {
	_, sock, _, err := locate(rawDevice)
	if err != nil {
		return err
	}
	body, err := io.ReadAll(io.LimitReader(in, maxRequestBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxRequestBytes {
		return errors.New("request exceeds size limit")
	}
	status, data, err := send(sock, "POST", "/call", token, body, responseTimeout)
	if err != nil {
		if unreachable(err) {
			return err
		}
		return fmt.Errorf("call outcome unknown: %w", err)
	}
	return report(out, status, data)
}

// Status writes who holds the device. It needs no token.
func Status(rawDevice string, out io.Writer) error {
	device, sock, lockpath, err := locate(rawDevice)
	if err != nil {
		return err
	}
	status, data, err := send(sock, "GET", "/status", "", nil, readTimeout)
	if unreachable(err) {
		view, err := statusWithoutSocket(device, lockpath)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(view)
	}
	if err != nil {
		return err
	}
	return report(out, status, data)
}

// Release asks the device's runner to finish its active call and exit.
func Release(rawDevice, token string, out io.Writer) error {
	_, sock, _, err := locate(rawDevice)
	if err != nil {
		return err
	}
	status, data, err := send(sock, "POST", "/release", token, nil, readTimeout)
	if err != nil {
		return err
	}
	return report(out, status, data)
}

func locate(rawDevice string) (device, sock, lockpath string, err error) {
	if device, err = normalizeDevice(rawDevice); err != nil {
		return
	}
	sock, lockpath, err = paths(device)
	return
}

// unreachable reports that no runner accepted the connection, so nothing was sent.
func unreachable(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)
}

func send(sock, method, path, token string, body []byte, timeout time.Duration) (int, []byte, error) {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: readTimeout}).DialContext(ctx, "unix", sock)
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequest(method, "http://unix"+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if method == "POST" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Transport: transport, Timeout: timeout}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	return resp.StatusCode, data, err
}

func report(out io.Writer, status int, data []byte) error {
	if len(data) > maxResponseBytes || !json.Valid(data) {
		return errors.New("runner response is invalid or too large")
	}
	if _, err := out.Write(data); err != nil {
		return err
	}
	if status == http.StatusConflict {
		return ErrBusy
	}
	if status >= http.StatusBadRequest {
		return fmt.Errorf("runner returned %d %s", status, http.StatusText(status))
	}
	return nil
}
