//go:build linux

package internalapi

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

func runtimeDir(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(home, ".casaos-socket-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestListenLifecycleAndClient(t *testing.T) {
	dir := runtimeDir(t)
	l, err := Listen(dir, GatewaySocket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for path, mode := range map[string]os.FileMode{filepath.Join(dir, "private"): 0700, filepath.Join(dir, "private", GatewaySocket): 0600} {
		info, err := os.Lstat(path)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("%s: %v, %v", path, info, err)
		}
	}
	if other, err := Listen(dir, GatewaySocket); err == nil {
		other.Close()
		t.Fatal("second listener succeeded")
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.URL.Path) })}
	go server.Serve(l)
	client := NewClient(dir, GatewaySocket, time.Second)
	resp, err := client.Get("http://example.test/hello")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "/hello" {
		t.Fatalf("body %q", body)
	}
	server.Close()
	client.CloseIdleConnections()
	l2, err := Listen(dir, GatewaySocket)
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	l2.Close()
}

func TestDebianVarRunSymlink(t *testing.T) {
	target, err := os.Readlink("/var/run")
	if err != nil || target != "/run" {
		t.Skip("requires /var/run -> /run")
	}
	dir, err := os.MkdirTemp("/var/run", "casaos-socket-test-")
	if errors.Is(err, os.ErrPermission) {
		t.Skipf("cannot create runtime directory: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := Listen(dir, GatewaySocket)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
}

func TestRuntimeSymlinks(t *testing.T) {
	dir := runtimeDir(t)
	for _, name := range []string{"var", "run"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Mirror Debian's absolute /var/run -> /run link under a trusted test directory.
	if err := os.Symlink(filepath.Join(dir, "run"), filepath.Join(dir, "var", "run")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../var/run", filepath.Join(dir, "run", "relative")); err != nil {
		t.Fatal(err)
	}
	l, err := Listen(filepath.Join(dir, "run", "relative"), GatewaySocket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })}
	go server.Serve(l)
	defer server.Close()
	client := NewClient(filepath.Join(dir, "var", "run"), GatewaySocket, time.Second)
	defer client.CloseIdleConnections()
	resp, err := client.Get("http://unix/ping")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestRejectUnsafePathsAndEntries(t *testing.T) {
	t.Run("unsafe parent", func(t *testing.T) {
		dir := runtimeDir(t)
		os.Chmod(dir, 0777)
		if l, err := Listen(dir, GatewaySocket); err == nil {
			l.Close()
			t.Fatal("unsafe parent accepted")
		}
	})
	t.Run("untrusted owner", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Skip("requires root to change ownership")
		}
		dir := runtimeDir(t)
		child := filepath.Join(dir, "foreign")
		if err := os.Mkdir(child, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(child, 65534, 65534); err != nil {
			t.Skipf("chown unavailable: %v", err)
		}
		if l, err := Listen(child, GatewaySocket); err == nil {
			l.Close()
			t.Fatal("untrusted owner accepted")
		}
	})
	t.Run("symlink through writable directory", func(t *testing.T) {
		dir := runtimeDir(t)
		unsafe := filepath.Join(dir, "unsafe")
		if err := os.Mkdir(unsafe, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(unsafe, 0777); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../safe", filepath.Join(unsafe, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "safe"), 0700); err != nil {
			t.Fatal(err)
		}
		l, err := Listen(filepath.Join(dir, "safe"), GatewaySocket)
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })}
		go server.Serve(l)
		defer server.Close()
		client := NewClient(filepath.Join(dir, "safe"), GatewaySocket, time.Second)
		resp, err := client.Get("http://unix/ping")
		if err != nil {
			t.Fatalf("safe path: %v", err)
		}
		resp.Body.Close()
		client.CloseIdleConnections()
		if err := os.Symlink("unsafe/link", filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("unsafe/../safe", filepath.Join(dir, "dotdot")); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{filepath.Join(dir, "link"), filepath.Join(dir, "dotdot"), dir + "/unsafe/../safe"} {
			if l, err := Listen(path, "attack.sock"); err == nil {
				l.Close()
				t.Fatalf("unsafe traversal accepted: %s", path)
			}
			client := NewClient(path, GatewaySocket, time.Second)
			if resp, err := client.Get("http://unix/ping"); err == nil {
				resp.Body.Close()
				t.Fatalf("client accepted unsafe traversal: %s", path)
			}
			client.CloseIdleConnections()
		}
	})
	t.Run("untrusted symlink owner", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Skip("requires root to change ownership")
		}
		dir := runtimeDir(t)
		if err := os.Mkdir(filepath.Join(dir, "real"), 0700); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "link")
		if err := os.Symlink("real", link); err != nil {
			t.Fatal(err)
		}
		if err := os.Lchown(link, 65534, 65534); err != nil {
			t.Skipf("lchown unavailable: %v", err)
		}
		if l, err := Listen(link, GatewaySocket); err == nil {
			l.Close()
			t.Fatal("foreign-owned symlink accepted")
		}
	})
	t.Run("symlink loop", func(t *testing.T) {
		dir := runtimeDir(t)
		if err := os.Symlink("loop", filepath.Join(dir, "loop")); err != nil {
			t.Fatal(err)
		}
		if l, err := Listen(filepath.Join(dir, "loop"), GatewaySocket); err == nil {
			l.Close()
			t.Fatal("symlink loop accepted")
		}
	})
	t.Run("private symlink", func(t *testing.T) {
		dir := runtimeDir(t)
		os.Mkdir(filepath.Join(dir, "real"), 0700)
		os.Symlink("real", filepath.Join(dir, "private"))
		if l, err := Listen(dir, GatewaySocket); err == nil {
			l.Close()
			t.Fatal("symlink accepted")
		}
	})
	t.Run("socket symlink", func(t *testing.T) {
		dir := runtimeDir(t)
		os.Mkdir(filepath.Join(dir, "private"), 0700)
		target := filepath.Join(dir, "target")
		os.WriteFile(target, []byte("safe"), 0600)
		os.Symlink(target, filepath.Join(dir, "private", GatewaySocket))
		if l, err := Listen(dir, GatewaySocket); err == nil {
			l.Close()
			t.Fatal("symlink accepted")
		}
		b, _ := os.ReadFile(target)
		if string(b) != "safe" {
			t.Fatal("target changed")
		}
	})
	t.Run("lock symlink", func(t *testing.T) {
		dir := runtimeDir(t)
		os.Mkdir(filepath.Join(dir, "private"), 0700)
		target := filepath.Join(dir, "target")
		os.WriteFile(target, []byte("safe"), 0600)
		os.Symlink(target, filepath.Join(dir, "private", GatewaySocket+".lock"))
		if l, err := Listen(dir, GatewaySocket); err == nil {
			l.Close()
			t.Fatal("symlink lock accepted")
		}
		b, _ := os.ReadFile(target)
		if string(b) != "safe" {
			t.Fatal("target changed")
		}
	})
	t.Run("private mode", func(t *testing.T) {
		dir := runtimeDir(t)
		os.Mkdir(filepath.Join(dir, "private"), 0755)
		if l, err := Listen(dir, GatewaySocket); err == nil {
			l.Close()
			t.Fatal("unsafe private mode accepted")
		}
	})
	t.Run("invalid name", func(t *testing.T) {
		if l, err := Listen(runtimeDir(t), "../escape"); err == nil {
			l.Close()
			t.Fatal("invalid name accepted")
		}
	})
}

func TestStaleAndLiveSocket(t *testing.T) {
	dir := runtimeDir(t)
	private := filepath.Join(dir, "private")
	os.Mkdir(private, 0700)
	path := filepath.Join(private, GatewaySocket)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	if other, err := Listen(dir, GatewaySocket); err == nil {
		other.Close()
		t.Fatal("live socket replaced")
	}
	l.Close()
	l2, err := Listen(dir, GatewaySocket)
	if err != nil {
		t.Fatalf("stale socket: %v", err)
	}
	l2.Close()
}

func TestCloseDoesNotDeleteReplacement(t *testing.T) {
	dir := runtimeDir(t)
	l, err := Listen(dir, GatewaySocket)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "private", GatewaySocket)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	l.Close()
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "replacement" {
		t.Fatalf("replacement lost: %q, %v", b, err)
	}
}

func TestConcurrentListen(t *testing.T) {
	dir := runtimeDir(t)
	const n = 12
	start := make(chan struct{})
	results := make(chan net.Listener, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; l, _ := Listen(dir, GatewaySocket); results <- l }()
	}
	close(start)
	wg.Wait()
	close(results)
	var listeners []net.Listener
	for l := range results {
		if l != nil {
			listeners = append(listeners, l)
		}
	}
	for _, l := range listeners {
		defer l.Close()
	}
	if len(listeners) != 1 {
		t.Fatalf("got %d listeners, want one", len(listeners))
	}
}

func TestClientTimeout(t *testing.T) {
	dir := runtimeDir(t)
	l, err := Listen(dir, CasaOSSocket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })}
	go server.Serve(l)
	defer server.Close()
	client := NewClient(dir, CasaOSSocket, 50*time.Millisecond)
	start := time.Now()
	_, err = client.Get("http://unix/wait")
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("timeout: %v", err)
	}
}

func TestUnauthorizedPeer(t *testing.T) {
	if path := os.Getenv("CASAOS_TEST_UNAUTHORIZED_SOCKET"); path != "" {
		conn, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var b [1]byte
		if _, err := conn.Read(b[:]); err != io.EOF {
			t.Fatalf("expected rejection, got %v", err)
		}
		return
	}
	if os.Geteuid() != 0 {
		t.Skip("requires root to create a different-UID peer")
	}
	dir, err := os.MkdirTemp("/tmp", "casaos-peer-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "peer.sock")
	raw, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if err := os.Chmod(path, 0777); err != nil {
		t.Fatal(err)
	}
	listener := &privateListener{listener: raw}
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := listener.Accept()
		if err == nil {
			accepted <- c
		}
	}()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(dir, "test")
	if err := os.WriteFile(child, binary, 0755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, child, "-test.run=^TestUnauthorizedPeer$")
	cmd.Env = append(os.Environ(), "CASAOS_TEST_UNAUTHORIZED_SOCKET="+path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
	if output, err := cmd.CombinedOutput(); err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			t.Skipf("cannot run different-UID peer: %v", err)
		}
		t.Fatalf("unauthorized peer: %v: %s", err, output)
	}
	good, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer good.Close()
	select {
	case conn := <-accepted:
		conn.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("authorized peer not accepted")
	}
}

func TestClientNoFallbackAndCancellation(t *testing.T) {
	dir := runtimeDir(t)
	client := NewClient(dir, GatewaySocket, time.Second)
	if _, err := client.Get("http://127.0.0.1:1/"); err == nil {
		t.Fatal("unexpected success")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/", nil)
	if _, err := client.Do(req); err == nil {
		t.Fatal("canceled request succeeded")
	}
}
