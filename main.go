package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	maxRequestBytes  = 1 << 20
	maxResponseBytes = 8 << 20
	readTimeout      = 3 * time.Second
	actionTimeout    = 10 * time.Second
	snapshotTimeout  = 15 * time.Second
	openTimeout      = 60 * time.Second
	settleTimeout    = 10 * time.Second
	settleInterval   = 150 * time.Millisecond
	responseTimeout  = readTimeout + openTimeout + 5*time.Second
	shutdownTimeout  = responseTimeout + 5*time.Second
)

var (
	errBusy       = errors.New("device busy")
	iosUDID       = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	androidSerial = regexp.MustCompile(`^[a-zA-Z0-9\[][a-zA-Z0-9_.:\[\]-]{0,127}$`)
)

type statusView struct {
	Device   string `json:"device"`
	Owner    string `json:"owner"`
	Op       string `json:"op"`
	Busy     bool   `json:"busy"`
	Reserved bool   `json:"reserved"`
}

type runner struct {
	opMu    sync.Mutex
	viewMu  sync.Mutex
	view    statusView
	backend backend
	token   string
	release chan struct{}

	// The operation lock protects the last published snapshot.
	baseline Result
}

func main() {
	var err error
	if len(os.Args) < 2 {
		err = errors.New("usage: device serve|call|status|release --device ios:UDID|android:serial")
	} else {
		switch os.Args[1] {
		case "serve":
			err = serve(os.Args[2:])
		case "call":
			err = client(os.Args[2:], true)
		case "status":
			err = client(os.Args[2:], false)
		case "release":
			err = releaseClient(os.Args[2:])
		default:
			err = errors.New("unknown command")
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if errors.Is(err, errBusy) {
			os.Exit(3)
		}
		os.Exit(1)
	}
}

func normalizeDevice(device string) (string, error) {
	platform, id, _ := strings.Cut(device, ":")
	switch strings.ToLower(platform) {
	case "ios":
		if iosUDID.MatchString(id) {
			return "ios:" + strings.ToUpper(id), nil
		}
	case "android":
		if androidSerial.MatchString(id) {
			// ADB serials are case-sensitive.
			return "android:" + id, nil
		}
	}
	return "", errors.New("device must be ios:UDID or android:serial")
}

func paths(device string) (string, string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	dir = filepath.Join(dir, "nidus-device")
	digest := sha256.Sum256([]byte(device))
	name := fmt.Sprintf("%x", digest[:16])
	return filepath.Join(dir, name+".sock"), filepath.Join(dir, name+".lock"), nil
}

func flock(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errBusy
	}
	return err
}

func serve(args []string) (err error) {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	rawDevice := f.String("device", "", "ios:UDID or android:serial")
	owner := f.String("owner", "", "visible owner")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	device, err := normalizeDevice(*rawDevice)
	if err != nil {
		return err
	}
	token := os.Getenv("NIDUS_DEVICE_TOKEN")
	if token == "" || strings.TrimSpace(*owner) == "" {
		return errors.New("--owner and NIDUS_DEVICE_TOKEN required")
	}

	sock, lockpath, err := paths(device)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(sock), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(lockpath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := flock(lock); err != nil {
		return err
	}
	ownerRecord := lockpath + ".owner"
	view := statusView{Device: device, Owner: *owner, Op: "starting", Reserved: true}
	previousOwner, err := os.ReadFile(ownerRecord)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeOwner(ownerRecord, view); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var b backend
	platform, id, _ := strings.Cut(device, ":")
	if platform == "ios" {
		b, err = newIOS(id, lock)
	} else {
		b, err = newAndroid(id, lock)
	}
	if err != nil {
		if previousOwner != nil {
			return errors.Join(err, writeOwnerRecord(ownerRecord, previousOwner))
		}
		view.Op = "unavailable"
		return errors.Join(err, writeOwner(ownerRecord, view))
	}
	defer func() { err = errors.Join(err, closeReservation(b, ownerRecord)) }()
	if ctx.Err() != nil {
		return nil
	}

	if err := os.Remove(sock); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	defer ln.Close()
	if err := os.Chmod(sock, 0600); err != nil {
		return err
	}
	view.Op = "ready"
	if err := writeOwner(ownerRecord, view); err != nil {
		return err
	}
	r := &runner{backend: b, token: token, view: view, release: make(chan struct{})}
	return r.serve(ctx, ln, ownerRecord)
}

func (r *runner) serve(ctx context.Context, ln net.Listener, ownerRecord string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", r.status)
	mux.HandleFunc("POST /call", r.call)
	mux.HandleFunc("POST /release", r.releaseHandler)
	server := &http.Server{
		Handler: mux, ReadHeaderTimeout: readTimeout, ReadTimeout: readTimeout,
		WriteTimeout: responseTimeout, IdleTimeout: readTimeout,
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(ln) }()
	var serveErr error
	serverStopped := false
	select {
	case <-ctx.Done():
	case <-r.release:
	case serveErr = <-served:
		serverStopped = true
	}
	view := r.beginRelease()
	recordErr := writeOwner(ownerRecord, view)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	shutdownErr := server.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		shutdownErr = errors.Join(shutdownErr, server.Close())
	}
	if !serverStopped {
		serveErr = <-served
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	// A forced connection close can return before the active operation stops.
	r.opMu.Lock()
	r.opMu.Unlock()
	return errors.Join(serveErr, recordErr, shutdownErr)
}

func closeReservation(b backend, ownerRecord string) error {
	if err := b.Close(); err != nil {
		return err
	}
	if err := os.Remove(ownerRecord); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func writeOwner(path string, view statusView) error {
	data, err := json.Marshal(view)
	if err != nil {
		return err
	}
	return writeOwnerRecord(path, data)
}

func writeOwnerRecord(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (r *runner) releaseHandler(w http.ResponseWriter, q *http.Request) {
	if subtle.ConstantTimeCompare([]byte(q.Header.Get("Authorization")), []byte("Bearer "+r.token)) != 1 {
		writeJSON(w, http.StatusUnauthorized, failure{"unauthorized", "invalid NIDUS_DEVICE_TOKEN"})
		return
	}
	r.beginRelease()
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "accepted"})
}

func (r *runner) beginRelease() statusView {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	if r.view.Op != "releasing" {
		r.view.Op = "releasing"
		close(r.release)
	}
	return r.view
}

func (r *runner) status(w http.ResponseWriter, _ *http.Request) {
	r.viewMu.Lock()
	view := r.view
	r.viewMu.Unlock()
	writeJSON(w, http.StatusOK, view)
}

func (r *runner) startOperation(op string) bool {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	if r.view.Op == "releasing" || !r.opMu.TryLock() {
		return false
	}
	r.view.Op, r.view.Busy = op, true
	return true
}

func (r *runner) finishOperation() {
	r.viewMu.Lock()
	defer r.viewMu.Unlock()
	if r.view.Op != "releasing" {
		r.view.Op = "ready"
	}
	r.view.Busy = false
	r.opMu.Unlock()
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

type failure struct {
	Code  string `json:"code"`
	Error string `json:"error"`
}

func (r *runner) call(w http.ResponseWriter, q *http.Request) {
	if subtle.ConstantTimeCompare([]byte(q.Header.Get("Authorization")), []byte("Bearer "+r.token)) != 1 {
		writeJSON(w, http.StatusUnauthorized, failure{"unauthorized", "invalid NIDUS_DEVICE_TOKEN"})
		return
	}
	req, err := decodeRequest(http.MaxBytesReader(w, q.Body, maxRequestBytes))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, failure{"invalid_request", err.Error()})
		return
	}
	if !r.startOperation(req.Op) {
		writeJSON(w, http.StatusConflict, failure{"busy", errBusy.Error()})
		return
	}
	defer r.finishOperation()
	result, failed := r.execute(q.Context(), req)
	if failed != nil {
		writeJSON(w, http.StatusUnprocessableEntity, failed)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func statusWithoutSocket(device, lockpath string) (statusView, error) {
	view := statusView{Device: device, Op: "unreserved"}
	data, err := os.ReadFile(lockpath + ".owner")
	if errors.Is(err, os.ErrNotExist) {
		return view, nil
	}
	if err != nil {
		return view, err
	}
	if err := json.Unmarshal(data, &view); err != nil {
		return statusView{}, err
	}
	if view.Op == "ready" {
		view.Op = "unavailable"
	}
	view.Busy = false
	return view, nil
}

func client(args []string, auth bool) error {
	f := flag.NewFlagSet("client", flag.ContinueOnError)
	rawDevice := f.String("device", "", "ios:UDID or android:serial")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	device, err := normalizeDevice(*rawDevice)
	if err != nil {
		return err
	}
	sock, lockpath, err := paths(device)
	if err != nil {
		return err
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: readTimeout}).DialContext(ctx, "unix", sock)
		},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	c := http.Client{Transport: tr, Timeout: readTimeout}
	method, path := "GET", "/status"
	var body io.Reader
	if auth {
		c.Timeout = responseTimeout
		method, path = "POST", "/call"
		data, err := io.ReadAll(io.LimitReader(os.Stdin, maxRequestBytes+1))
		if err != nil {
			return err
		}
		if len(data) > maxRequestBytes {
			return errors.New("request exceeds size limit")
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, "http://unix"+path, body)
	if err != nil {
		return err
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+os.Getenv("NIDUS_DEVICE_TOKEN"))
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		missing := errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)
		if !auth && missing {
			view, err := statusWithoutSocket(device, lockpath)
			if err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(view)
		}
		if auth && !missing {
			return fmt.Errorf("call outcome unknown: %w", err)
		}
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		if auth {
			return fmt.Errorf("call outcome unknown: %w", err)
		}
		return err
	}
	if len(data) > maxResponseBytes || !json.Valid(data) {
		return errors.New("runner response is invalid or too large")
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	if resp.StatusCode == http.StatusConflict {
		return errBusy
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("runner returned %s", resp.Status)
	}
	return nil
}

func releaseClient(args []string) error {
	f := flag.NewFlagSet("release", flag.ContinueOnError)
	rawDevice := f.String("device", "", "ios:UDID or android:serial")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	device, err := normalizeDevice(*rawDevice)
	if err != nil {
		return err
	}
	sock, _, err := paths(device)
	if err != nil {
		return err
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: readTimeout}).DialContext(ctx, "unix", sock)
	}, DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequest("POST", "http://unix/release", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+os.Getenv("NIDUS_DEVICE_TOKEN"))
	resp, err := (&http.Client{Transport: tr, Timeout: readTimeout}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return err
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	if resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("runner returned %s", resp.Status)
	}
	return nil
}
