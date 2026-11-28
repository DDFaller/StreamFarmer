package twitch

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestPubSubHandshakeCannotReconnectAfterClose(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err == nil {
			conn.Close()
		}
	}))
	defer server.Close()
	old := websocket.DefaultDialer
	websocket.DefaultDialer = &websocket.Dialer{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, HandshakeTimeout: time.Second,
		NetDialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		}}
	defer func() { websocket.DefaultDialer = old }()
	client := NewPubSubClient("token", make(chan FarmerEvent, 1))
	done := make(chan error, 1)
	go func() { done <- client.connectOnce() }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("handshake did not start")
	}
	client.Close()
	close(release)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("handshake revived a stopped client")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("close did not end connection attempt")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.conn != nil {
		t.Fatal("closed client retained a new socket")
	}
}

func TestIRCReadLoopCanStopDuringDisconnect(t *testing.T) {
	client := NewIRCClient("token", "alice", nil)
	local, remote := net.Pipe()
	defer remote.Close()
	client.conn = local
	client.writer = bufio.NewWriter(local)
	go io.Copy(io.Discard, remote)
	done := make(chan string, 1)
	go func() { done <- client.readLoop() }()
	client.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("IRC read loop survived account shutdown")
	}
	if err := client.send("PING"); err == nil {
		t.Fatal("stopped IRC client sent another message")
	}
}
