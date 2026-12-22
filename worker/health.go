package worker

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	// sniffTimeout bounds the wait for the first bytes of a connection.
	sniffTimeout = 5 * time.Second
	// httpTimeout bounds reading the HTTP request and writing the response.
	httpTimeout = 5 * time.Second
	// maxHeaderBytes bounds the request line and headers read from a probe.
	maxHeaderBytes = 16 << 10
)

var httpMethodPrefixes = [][]byte{
	[]byte("GET "), []byte("HEAD"), []byte("POST"), []byte("PUT "),
	[]byte("DELE"), []byte("OPTI"), []byte("PATC"), []byte("CONN"), []byte("TRAC"),
}

// sniffHTTP peeks the first 4 bytes without consuming them. An SPOP frame starts with
// a 4 bytes length, and an HTTP method read as a length is far above any valid frame size.
func sniffHTTP(conn net.Conn, buf *bufio.Reader) (bool, error) {
	_ = conn.SetReadDeadline(time.Now().Add(sniffTimeout))
	head, err := buf.Peek(4)
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		return false, err
	}
	for _, m := range httpMethodPrefixes {
		if bytes.Equal(head, m) {
			return true, nil
		}
	}
	return false, nil
}

// serveHealth serves the connection with a net/http.Server limited to a single
// connection and a single request, so response semantics (HEAD, informational
// responses, header snapshot, request body, 431) are those of net/http.
func serveHealth(conn net.Conn, buf *bufio.Reader, h http.Handler) error {
	l := newSingleConnListener(&bufferedConn{Conn: conn, r: buf})

	srv := &http.Server{
		Handler:           h,
		MaxHeaderBytes:    maxHeaderBytes,
		ReadHeaderTimeout: httpTimeout,
		ReadTimeout:       httpTimeout,
		WriteTimeout:      httpTimeout,
		ErrorLog:          log.New(io.Discard, "", 0), // malformed probes are not worth logging
	}
	srv.SetKeepAlivesEnabled(false) // one request per connection

	if err := srv.Serve(l); err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}

// bufferedConn reads through r so the bytes peeked by sniffHTTP are not lost.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// singleConnListener hands out one connection, then blocks in Accept until that
// connection is closed, which makes http.Server.Serve return.
type singleConnListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func newSingleConnListener(c net.Conn) *singleConnListener {
	l := &singleConnListener{conns: make(chan net.Conn, 1), done: make(chan struct{})}
	l.conns <- &notifyConn{Conn: c, closed: l.shutdown}
	return l
}

func (l *singleConnListener) shutdown() { l.once.Do(func() { close(l.done) }) }

func (l *singleConnListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *singleConnListener) Close() error   { l.shutdown(); return nil }
func (l *singleConnListener) Addr() net.Addr { return healthAddr{} }

// notifyConn signals the listener when the server is done with the connection.
// It deliberately does not close the underlying connection: the worker owns it
// and closes it once, so no spurious "close connection" error is logged.
type notifyConn struct {
	net.Conn
	closed func()
}

func (c *notifyConn) Close() error { c.closed(); return nil }

type healthAddr struct{}

func (healthAddr) Network() string { return "health" }
func (healthAddr) String() string  { return "health" }
