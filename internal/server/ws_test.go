package server_test

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/U23205221-S/NiriCast/internal/server"
)

func dialRawWS(t *testing.T, baseURL string) (net.Conn, *bufio.Reader) {
	t.Helper()
	addr := strings.TrimPrefix(baseURL, "http://")
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial tcp: %v", err)
	}
	keyBytes := make([]byte, 16)
	_, _ = rand.Read(keyBytes)
	key := base64.StdEncoding.EncodeToString(keyBytes)
	req := "GET /ws HTTP/1.1\r\n" +
		"Host: " + addr + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + key + "\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		_ = conn.Close()
		t.Fatalf("write handshake: %v", err)
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101") {
		_ = conn.Close()
		t.Fatalf("unexpected handshake response: %q (err=%v)", statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = conn.Close()
			t.Fatalf("read handshake header: %v", err)
		}
		if line == "\r\n" {
			break
		}
	}
	return conn, br
}

func readServerFrame(t *testing.T, br *bufio.Reader) (byte, []byte, error) {
	t.Helper()
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(br, hdr); err != nil {
		return 0, nil, err
	}
	opcode := hdr[0] & 0x0f
	n := uint64(hdr[1] & 0x7f)
	switch n {
	case 126:
		ext := make([]byte, 2)
		if _, err := io.ReadFull(br, ext); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(ext))
	case 127:
		ext := make([]byte, 8)
		if _, err := io.ReadFull(br, ext); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(ext)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(br, payload); err != nil {
		return 0, nil, err
	}
	return opcode, payload, nil
}

func writeMaskedClientFrame(conn net.Conn, opcode byte, payload []byte) error {
	mask := [4]byte{0x12, 0x34, 0x56, 0x78}
	hdr := []byte{0x80 | opcode, 0x80 | byte(len(payload))}
	masked := make([]byte, len(payload))
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	buf := append(hdr, mask[:]...)
	buf = append(buf, masked...)
	_, err := conn.Write(buf)
	return err
}

func TestWSKeepalive(t *testing.T) {
	t.Run("disconnects silent peer when pong timeout expires", func(t *testing.T) {
		srv := server.New(server.Options{
			WSPingInterval: 25 * time.Millisecond,
			WSPongTimeout:  70 * time.Millisecond,
		})
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()

		conn, br := dialRawWS(t, ts.URL)
		defer conn.Close()

		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		sawPing := false
		var termErr error
		for {
			op, _, err := readServerFrame(t, br)
			if err != nil {
				termErr = err
				break
			}
			if op == 0x9 {
				sawPing = true
			}
		}
		var ne net.Error
		if errors.As(termErr, &ne) && ne.Timeout() {
			t.Fatalf("client read timed out before server closed silent peer: %v", termErr)
		}
		if !sawPing {
			t.Fatal("expected server to send at least one WebSocket Ping frame before closing")
		}
	})

	t.Run("keeps peer connected while it replies with Pong frames", func(t *testing.T) {
		srv := server.New(server.Options{
			WSPingInterval: 20 * time.Millisecond,
			WSPongTimeout:  70 * time.Millisecond,
		})
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()

		conn, br := dialRawWS(t, ts.URL)
		defer conn.Close()

		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		pongsSent := 0
		for pongsSent < 4 {
			op, payload, err := readServerFrame(t, br)
			if err != nil {
				t.Fatalf("connection closed prematurely after %d pongs: %v", pongsSent, err)
			}
			if op == 0x9 {
				if err := writeMaskedClientFrame(conn, 0xA, payload); err != nil {
					t.Fatalf("write pong: %v", err)
				}
				pongsSent++
			}
		}
	})
}
