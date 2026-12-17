package worker

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/negasus/haproxy-spoe-go/client"
	"github.com/negasus/haproxy-spoe-go/logger"
	"github.com/negasus/haproxy-spoe-go/request"
)

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("OK"))
})

func TestHealth_HTTPRequest(t *testing.T) {
	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		HandleWithHealth(server, func(*request.Request) {}, logger.NewNop(), okHandler)
		close(done)
	}()

	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	go func() { _, _ = client.Write([]byte("GET /health HTTP/1.1\r\nHost: x\r\n\r\n")) }()

	resp, err := http.ReadResponse(bufio.NewReader(client), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "OK" {
		t.Fatalf("unexpected response: %d %q", resp.StatusCode, body)
	}
	<-done
}

func probe(t *testing.T, h http.Handler, raw string) *http.Response {
	t.Helper()
	c, s := net.Pipe()
	go HandleWithHealth(s, func(*request.Request) {}, logger.NewNop(), h)
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	go func() { _, _ = c.Write([]byte(raw)) }()
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return resp
}

func TestHealth_HeaderTooLarge(t *testing.T) {
	called := false
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
	raw := "GET /health HTTP/1.1\r\nHost: x\r\nX-Big: " + strings.Repeat("a", 2*maxHeaderBytes) + "\r\n\r\n"
	resp := probe(t, h, raw)
	if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Fatalf("status = %d, want 431", resp.StatusCode)
	}
	if called {
		t.Fatal("handler must not run for oversized headers")
	}
}

func TestHealth_FirstStatusWins(t *testing.T) {
	// Write commits an implicit 200; a later WriteHeader(503) is ignored.
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("body"))
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	resp := probe(t, h, "GET /health HTTP/1.1\r\nHost: x\r\n\r\n")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	// An explicit first WriteHeader wins over a later one.
	h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.WriteHeader(http.StatusOK)
	})
	resp = probe(t, h, "GET /health HTTP/1.1\r\nHost: x\r\n\r\n")
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
}

func TestHealth_SPOPStillWorks(t *testing.T) {
	clientConn, server := net.Pipe()
	spoe := client.NewClient(clientConn)
	go HandleWithHealth(server, func(*request.Request) {}, logger.NewNop(), okHandler)

	if err := spoe.Init(); err != nil {
		t.Fatalf("init: %v", err)
	}
	if err := spoe.Notify(); err != nil {
		t.Fatalf("notify: %v", err)
	}
	if err := spoe.Stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	clientConn.Close()
}

func TestHealth_TCPCheckNoError(t *testing.T) {
	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		HandleWithHealth(server, func(*request.Request) {}, logger.NewNop(), okHandler)
		close(done)
	}()
	_ = client.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not return")
	}
}
