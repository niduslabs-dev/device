package react

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

const (
	evaluateTimeout = 8 * time.Second
	maxMessageBytes = 16 << 20

	opContinuation = 0x0
	opText         = 0x1
	opClose        = 0x8
	finalFrame     = 0x80
	maskedFrame    = 0x80
	length16       = 126
	length64       = 127
	maxControl     = 125
)

// evaluate sends one Runtime.evaluate to the debugger socket and returns its string result. The
// socket is always dialled at Metro's own address, whatever host the target list names.
func evaluate(ctx context.Context, address, socket, expression string) (string, error) {
	location, err := url.Parse(socket)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, evaluateTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline.Add(time.Millisecond))

	key := make([]byte, 16)
	rand.Read(key)
	_, err = fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nOrigin: http://%s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n\r\n",
		location.RequestURI(), address, address, base64.StdEncoding.EncodeToString(key))
	if err != nil {
		return "", err
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, nil)
	if err != nil {
		return "", err
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		return "", fmt.Errorf("Metro refused the debugger connection: %s", response.Status)
	}

	message, err := json.Marshal(map[string]any{
		"id": 1, "method": "Runtime.evaluate",
		"params": map[string]any{"expression": expression, "returnByValue": true},
	})
	if err != nil {
		return "", err
	}
	if _, err := conn.Write(frame(opText, message)); err != nil {
		return "", err
	}
	for {
		text, err := readMessage(reader)
		if err != nil {
			return "", fmt.Errorf("the app didn't answer. It may be reloading or paused in a debugger: %w", err)
		}
		var reply struct {
			ID    int `json:"id"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Result struct {
				Result struct {
					Value string `json:"value"`
				} `json:"result"`
				Exception *struct{} `json:"exceptionDetails"`
			} `json:"result"`
		}
		if json.Unmarshal(text, &reply) != nil || reply.ID != 1 {
			continue
		}
		conn.Write(frame(opClose, nil))
		switch {
		case reply.Error != nil:
			return "", errors.New(reply.Error.Message)
		case reply.Result.Exception != nil:
			// The exception's text can quote app values, so it is left out.
			return "", errors.New("the app threw while its tree was being read")
		}
		return reply.Result.Result.Value, nil
	}
}

// frame builds one masked client frame.
func frame(opcode byte, payload []byte) []byte {
	out := []byte{finalFrame | opcode}
	switch size := len(payload); {
	case size <= maxControl:
		out = append(out, maskedFrame|byte(size))
	case size <= 0xffff:
		out = binary.BigEndian.AppendUint16(append(out, maskedFrame|length16), uint16(size))
	default:
		out = binary.BigEndian.AppendUint64(append(out, maskedFrame|length64), uint64(size))
	}
	mask := make([]byte, 4)
	rand.Read(mask)
	out = append(out, mask...)
	for index, b := range payload {
		out = append(out, b^mask[index%len(mask)])
	}
	return out
}

// readMessage returns the next text message from a server, joining fragments and skipping pings and pongs.
func readMessage(reader io.Reader) ([]byte, error) {
	var message []byte
	for {
		var head [2]byte
		if _, err := io.ReadFull(reader, head[:]); err != nil {
			return nil, err
		}
		size := uint64(head[1] &^ maskedFrame)
		switch size {
		case length16:
			var extended uint16
			if err := binary.Read(reader, binary.BigEndian, &extended); err != nil {
				return nil, err
			}
			size = uint64(extended)
		case length64:
			if err := binary.Read(reader, binary.BigEndian, &size); err != nil {
				return nil, err
			}
		}
		if size > maxMessageBytes || size+uint64(len(message)) > maxMessageBytes {
			return nil, errors.New("the answer is too large")
		}
		payload := make([]byte, size)
		if _, err := io.ReadFull(reader, payload); err != nil {
			return nil, err
		}
		switch opcode := head[0] &^ finalFrame; opcode {
		case opClose:
			return nil, errors.New("the connection was closed")
		case opText, opContinuation:
			message = append(message, payload...)
			if head[0]&finalFrame != 0 {
				return message, nil
			}
		}
	}
}
