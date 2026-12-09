package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

// LANController manages the lifecycle of the optional LAN-facing Smart TV HTTP listener.
type LANController interface {
	Open() error
	Close() error
	IsOpen() bool
	Addr() string
}

// LANListener binds and closes a TCP listener on demand so the LAN port stays closed
// until the user explicitly opens it for Smart TV pairing.
type LANListener struct {
	lifecycleMu sync.Mutex
	mu          sync.Mutex
	addr        string
	boundAddr   string
	handler     http.Handler
	srv         *http.Server
	ln          net.Listener
	open        bool
}

// NewLANListener creates a closed LANListener targeting addr (e.g. "192.168.1.50:3131").
func NewLANListener(addr string, handler http.Handler) *LANListener {
	return &LANListener{
		addr:    addr,
		handler: handler,
	}
}

// SetHandler sets or updates the HTTP handler used when the listener is opened.
func (l *LANListener) SetHandler(h http.Handler) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.handler = h
}

// Open binds the TCP port and starts serving viewer requests. Calling Open when already open is a no-op.
func (l *LANListener) Open() error {
	l.lifecycleMu.Lock()
	defer l.lifecycleMu.Unlock()

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open {
		return nil
	}
	if l.handler == nil {
		return errors.New("LAN listener handler is not configured")
	}
	ln, err := net.Listen("tcp", l.addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           l.handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	l.ln = ln
	l.boundAddr = ln.Addr().String()
	l.srv = srv
	l.open = true
	go func(s *http.Server, listener net.Listener) {
		_ = s.Serve(listener)
	}(srv, ln)
	return nil
}

// Close stops serving and closes the TCP socket immediately. Calling Close when already closed is a no-op.
func (l *LANListener) Close() error {
	l.lifecycleMu.Lock()
	defer l.lifecycleMu.Unlock()

	l.mu.Lock()
	if !l.open {
		l.mu.Unlock()
		return nil
	}
	srv := l.srv
	ln := l.ln
	l.srv = nil
	l.ln = nil
	l.open = false
	l.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	_ = srv.Close()
	if ln != nil {
		_ = ln.Close()
	}
	return nil
}

// IsOpen reports whether the LAN TCP listener is currently accepting connections.
func (l *LANListener) IsOpen() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.open
}

// Addr returns the bound TCP address (or the configured address if never opened).
func (l *LANListener) Addr() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.boundAddr != "" {
		return l.boundAddr
	}
	return l.addr
}
