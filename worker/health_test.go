package worker

import (
	"bufio"
	"io"
	"net"
	"net/http"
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
