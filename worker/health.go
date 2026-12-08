package worker

import (
	"bufio"
	"bytes"
	"net"
	"net/http"
	"time"
)

const (
	// sniffTimeout bounds the wait for the first bytes of a connection.
	sniffTimeout = 5 * time.Second
	// httpTimeout bounds reading the HTTP request and writing the response.
	httpTimeout = 5 * time.Second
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

	req, err := http.ReadRequest(buf)
	if err != nil {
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

type responseWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *responseWriter) Header() http.Header         { return r.header }
func (r *responseWriter) WriteHeader(status int)      { r.status = status }
func (r *responseWriter) Write(p []byte) (int, error) { return r.body.Write(p) }

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }
