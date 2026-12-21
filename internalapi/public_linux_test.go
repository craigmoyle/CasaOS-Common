//go:build linux

package internalapi

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPublicTransportRoundTrip(t *testing.T) {
	dir := runtimeDir(t)
	l, err := Listen(dir, CasaOSPublicSocket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.URL.Path) })}
	go server.Serve(l)
	defer server.Close()
	tr := NewPublicTransport(dir)
	defer tr.CloseIdleConnections()
	if tr.Proxy != nil {
		t.Fatal("transport must not use proxy env")
	}
	resp, err := (&http.Client{Transport: tr}).Get("http://example.test/v1/sys/ping")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "/v1/sys/ping" {
		t.Fatalf("body %q", body)
	}
}

func TestPublicTransportOnlyNamedSocket(t *testing.T) {
	dir := runtimeDir(t)
	// Only the privileged socket exists: the public transport must not reach it.
	l, err := Listen(dir, CasaOSSocket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "private") })}
	go server.Serve(l)
	defer server.Close()
	tr := NewPublicTransport(dir)
	if resp, err := (&http.Client{Transport: tr, Timeout: 2 * time.Second}).Get("http://unix/"); err == nil {
		resp.Body.Close()
		t.Fatal("public transport reached privileged socket")
	}
}

func TestPublicTransportMissingSocketNoTCPFallback(t *testing.T) {
	tcp := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("TCP contacted") }))
	defer tcp.Close()
	t.Setenv("HTTP_PROXY", tcp.URL)
	t.Setenv("http_proxy", tcp.URL)
	dir := runtimeDir(t)
	start := time.Now()
	resp, err := (&http.Client{Transport: NewPublicTransport(dir)}).Get(tcp.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("unexpected success")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("hung")
	}
}

func TestPublicTransportRejectsUntrusted(t *testing.T) {
	t.Run("unsafe parent", func(t *testing.T) {
		dir := runtimeDir(t)
		l, err := Listen(dir, CasaOSPublicSocket)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		go http.Serve(l, http.NotFoundHandler())
		os.Chmod(dir, 0777)
		if resp, err := (&http.Client{Transport: NewPublicTransport(dir)}).Get("http://unix/"); err == nil {
			resp.Body.Close()
			t.Fatal("unsafe dir accepted")
		}
	})
	t.Run("unsafe socket mode", func(t *testing.T) {
		dir := runtimeDir(t)
		l, err := Listen(dir, CasaOSPublicSocket)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		go http.Serve(l, http.NotFoundHandler())
		if err := os.Chmod(filepath.Join(dir, "private", CasaOSPublicSocket), 0666); err != nil {
			t.Fatal(err)
		}
		if resp, err := (&http.Client{Transport: NewPublicTransport(dir)}).Get("http://unix/"); err == nil {
			resp.Body.Close()
			t.Fatal("unsafe mode accepted")
		}
	})
}

func TestPublicTransportUpgradeThroughReverseProxy(t *testing.T) {
	dir := runtimeDir(t)
	l, err := Listen(dir, CasaOSPublicSocket)
	if err != nil {
		t.Fatal(err)
	}
	backend := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/long" {
			for i := 0; i < 1000; i++ {
				io.WriteString(w, strings.Repeat("x", 1000))
			}
			return
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
		rw.Flush()
		line, _ := rw.ReadString('\n')
		rw.WriteString("echo:" + line)
		rw.Flush()
	})}
	go backend.Serve(l)
	defer backend.Close()

	rp := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "unix"})
	rp.Transport = NewPublicTransport(dir)
	front := httptest.NewServer(rp)
	defer front.Close()

	conn, err := net.Dial("tcp", front.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	br := bufio.NewReader(conn)
	conn.Write([]byte("GET /ws HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n"))
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 101 {
		t.Fatalf("upgrade: %v %v", resp, err)
	}
	conn.Write([]byte("hello\n"))
	line, err := br.ReadString('\n')
	if err != nil || line != "echo:hello\n" {
		t.Fatalf("echo %q %v", line, err)
	}

	resp2, err := http.Get(front.URL + "/long")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	n := 0
	buf := make([]byte, 4096)
	for {
		m, err := resp2.Body.Read(buf)
		n += m
		if err != nil {
			break
		}
	}
	if n != 1000*1000 {
		t.Fatalf("long body %d", n)
	}
}

func TestPublicTransportForUserService(t *testing.T) {
	dir := runtimeDir(t)
	serve := func(name, body string) {
		l, err := Listen(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) })}
		go server.Serve(l)
		t.Cleanup(func() { server.Close() })
	}
	serve(UserServicePublicSocket, "public")
	serve(UserServiceSocket, "private")
	serve(CasaOSPublicSocket, "casaos")
	u, _ := PublicUpstreamByTarget(UserServicePublicTarget)
	tr := NewPublicTransportFor(dir, u)
	defer tr.CloseIdleConnections()
	resp, err := (&http.Client{Transport: tr}).Get("http://example.test/v2/users/x")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "public" {
		t.Fatalf("body %q", body)
	}
}
