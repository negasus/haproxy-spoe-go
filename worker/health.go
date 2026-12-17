package worker

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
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

// serveHealth serves a single HTTP request and closes the connection.
func serveHealth(conn net.Conn, buf *bufio.Reader, h http.Handler) error {
	_ = conn.SetDeadline(time.Now().Add(httpTimeout))

	// Cap the bytes ReadRequest may consume so a probe cannot make us buffer
	// an arbitrarily large request line / header block.
	limited := &io.LimitedReader{R: buf, N: maxHeaderBytes}
	req, err := http.ReadRequest(bufio.NewReader(limited))
	if err != nil {
		if limited.N <= 0 {
			return writeStatus(conn, http.StatusRequestHeaderFieldsTooLarge)
		}
		return nil // malformed probe, nothing worth logging
	}
	defer req.Body.Close()

	rw := &responseWriter{header: http.Header{}, status: http.StatusOK}
	h.ServeHTTP(rw, req)

	resp := &http.Response{
		StatusCode:    rw.status,
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        rw.header,
		Body:          http.NoBody,
		ContentLength: int64(rw.body.Len()),
		Close:         true,
	}
	if req.Method != http.MethodHead {
		resp.Body = nopCloser{bytes.NewReader(rw.body.Bytes())}
	}
	return resp.Write(conn)
}

func writeStatus(conn net.Conn, status int) error {
	resp := &http.Response{
		StatusCode: status,
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     http.Header{},
		Body:       http.NoBody,
		Close:      true,
	}
	return resp.Write(conn)
}

// responseWriter buffers a response with net/http semantics: the first
// WriteHeader call, or the first Write (implicit 200), commits the status;
// later WriteHeader calls are ignored.
type responseWriter struct {
	header      http.Header
	status      int
	wroteHeader bool
	body        bytes.Buffer
}

func (r *responseWriter) Header() http.Header { return r.header }

func (r *responseWriter) WriteHeader(status int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.status = status
}

func (r *responseWriter) Write(p []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	return r.body.Write(p)
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }
