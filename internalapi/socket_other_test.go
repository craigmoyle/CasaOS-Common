//go:build !linux

package internalapi

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestUnsupportedFailsClosed(t *testing.T) {
	if listener, err := Listen(t.TempDir(), GatewaySocket); err == nil {
		listener.Close()
		t.Fatal("listener succeeded on unsupported platform")
	}
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer server.Close()
	if _, err := NewClient(t.TempDir(), GatewaySocket, time.Second).Get(server.URL); err == nil {
		t.Fatal("client succeeded on unsupported platform")
	}
	if hits.Load() != 0 {
		t.Fatal("client contacted TCP server")
	}
}

func TestPublicTransportFailsClosed(t *testing.T) {
	if _, err := (&http.Client{Transport: NewPublicTransport(t.TempDir())}).Get("http://unix/"); err == nil {
		t.Fatal("public transport succeeded on unsupported platform")
	}
}
