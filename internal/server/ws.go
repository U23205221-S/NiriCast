package server

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	wsGUID          = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	maxWSFrameBytes = 256 * 1024
	wsWriteTimeout  = 5 * time.Second
)

// WSConn is a minimal RFC 6455 WebSocket connection over the Go standard library.
type WSConn struct {
	conn        net.Conn
	rw          *bufio.ReadWriter
	wmu         sync.Mutex
	pmu         sync.Mutex
	pongHandler func()
}

// SetPongHandler registers a callback invoked when a Pong (or Ping) control frame is received.
func (c *WSConn) SetPongHandler(fn func()) {
	c.pmu.Lock()
	c.pongHandler = fn
	c.pmu.Unlock()
}

// SetReadDeadline sets the read deadline on the underlying network connection.
func (c *WSConn) SetReadDeadline(t time.Time) error {
	return c.conn.SetReadDeadline(t)
}

// WritePing sends a WebSocket Ping control frame.
func (c *WSConn) WritePing(payload []byte) error {
	return c.writeFrame(0x9, payload)
}

func (c *WSConn) invokePongHandler() {
	c.pmu.Lock()
	fn := c.pongHandler
	c.pmu.Unlock()
	if fn != nil {
		fn()
	}
}

// UpgradeWS upgrades an HTTP request to an RFC 6455 WebSocket connection.
func UpgradeWS(w http.ResponseWriter, r *http.Request) (*WSConn, error) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return nil, errors.New("missing websocket upgrade header")
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if key == "" {
		return nil, errors.New("missing Sec-WebSocket-Key")
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("response writer does not support hijacking")
	}

	conn, rw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}

	sum := sha1.Sum([]byte(key + wsGUID))
	accept := base64.StdEncoding.EncodeToString(sum[:])

	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"

	if _, err := rw.WriteString(resp); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := rw.Flush(); err != nil {
		_ = conn.Close()
		return nil, err
	}

	return &WSConn{conn: conn, rw: rw}, nil
}

// ReadText reads the next text frame from the WebSocket connection.
func (c *WSConn) ReadText() ([]byte, error) {
	for {
		hdr := make([]byte, 2)
		if _, err := io.ReadFull(c.rw, hdr); err != nil {
			return nil, err
		}
		opcode := hdr[0] & 0x0f
		masked := (hdr[1] & 0x80) != 0
		if !masked {
			return nil, errors.New("unmasked client websocket frame")
		}
		length := uint64(hdr[1] & 0x7f)

		switch length {
		case 126:
			ext := make([]byte, 2)
			if _, err := io.ReadFull(c.rw, ext); err != nil {
				return nil, err
			}
			length = uint64(binary.BigEndian.Uint16(ext))
		case 127:
			ext := make([]byte, 8)
			if _, err := io.ReadFull(c.rw, ext); err != nil {
				return nil, err
			}
			length = binary.BigEndian.Uint64(ext)
		}

		if length > maxWSFrameBytes {
			return nil, errors.New("websocket frame too large")
		}

		var maskKey [4]byte
		if masked {
			if _, err := io.ReadFull(c.rw, maskKey[:]); err != nil {
				return nil, err
			}
		}

		payload := make([]byte, length)
		if _, err := io.ReadFull(c.rw, payload); err != nil {
			return nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= maskKey[i%4]
			}
		}

		switch opcode {
		case 0x1: // Text frame
			return payload, nil
		case 0x8: // Close
			return nil, io.EOF
		case 0x9: // Ping -> reply Pong
			c.invokePongHandler()
			_ = c.writeFrame(0xA, payload)
		case 0xA: // Pong
			c.invokePongHandler()
		}
	}
}

// WriteJSON marshals and sends a text frame over the WebSocket.
func (c *WSConn) WriteText(data []byte) error {
	return c.writeFrame(0x1, data)
}

func (c *WSConn) writeFrame(opcode byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()

	_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	var hdr []byte
	hdr = append(hdr, 0x80|opcode)
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 65535:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 127,
			byte(uint64(n)>>56), byte(uint64(n)>>48), byte(uint64(n)>>40), byte(uint64(n)>>32),
			byte(uint64(n)>>24), byte(uint64(n)>>16), byte(uint64(n)>>8), byte(uint64(n)),
		)
	}

	if _, err := c.rw.Write(hdr); err != nil {
		return err
	}
	if _, err := c.rw.Write(payload); err != nil {
		return err
	}
	return c.rw.Flush()
}

// Close closes the underlying network connection.
func (c *WSConn) Close() error {
	return c.conn.Close()
}
