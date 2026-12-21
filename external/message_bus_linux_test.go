//go:build linux

package external

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IceWhaleTech/CasaOS-Common/internalapi"
)

func TestMessageBusHTTPClientRoundTrip(t *testing.T) {
	dir := privateRuntime(t)
	l, err := internalapi.Listen(dir, internalapi.MessageBusSocket)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/message_bus/redirect" {
			http.Redirect(w, r, "/v2/message_bus/event", http.StatusFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		io.WriteString(w, r.Method+" "+r.URL.Path+" "+string(body))
	})}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })

	c := NewMessageBusHTTPClient(dir)
	resp, err := c.Post(MessageBusServer+"/event/a/b", "application/json", strings.NewReader(`{"k":"v"}`))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if want := `POST /v2/message_bus/event/a/b {"k":"v"}`; string(got) != want {
		t.Fatalf("got %q want %q", got, want)
	}

	resp, err = c.Get(MessageBusServer + "/redirect")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("redirect followed: %d", resp.StatusCode)
	}
}

// count accepts and closes connections on l, returning how many it saw.
func count(t *testing.T, l net.Listener) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			c.Close()
		}
	}()
	t.Cleanup(func() { l.Close() })
	return &n
}

func TestMessageBusNoFallback(t *testing.T) {
	dir := privateRuntime(t)
	tcpL, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tcp := count(t, tcpL)
	if err := os.WriteFile(filepath.Join(dir, "message-bus.url"), []byte("http://"+tcpL.Addr().String()), 0o600); err != nil {
		t.Fatal(err)
	}
	// The legacy world-reachable socket path (removed with os.Remove first: it may be stale).
	const legacy = "/tmp/message-bus.sock"
	if _, err := os.Lstat(legacy); err == nil {
		t.Skip("legacy socket exists on this host")
	}
	unixL, err := net.Listen("unix", legacy)
	if err != nil {
		t.Skipf("cannot listen on %s: %v", legacy, err)
	}
	defer os.Remove(legacy)
	sock := count(t, unixL)

	start := time.Now()
	resp, err := NewMessageBusHTTPClient(dir).Post(MessageBusServer+"/event/a/b", "application/json", strings.NewReader("{}"))
	if err == nil {
		resp.Body.Close()
		t.Fatal("unexpected success without socket")
	}
	if _, err := DialMessageBus(context.Background(), dir); err == nil {
		t.Fatal("unexpected dial success without socket")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("hung")
	}
	time.Sleep(100 * time.Millisecond)
	if tcp.Load() != 0 || sock.Load() != 0 {
		t.Fatalf("rogue listeners got tcp=%d unix=%d connections", tcp.Load(), sock.Load())
	}
}

func TestDialMessageBus(t *testing.T) {
	dir := privateRuntime(t)
	l, err := internalapi.Listen(dir, internalapi.MessageBusSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 4)
				if _, err := io.ReadFull(c, buf); err == nil {
					c.Write(append([]byte("101:"), buf...))
				}
			}()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := DialMessageBus(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 8)
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != "101:ping" {
		t.Fatalf("got %q err %v", got, err)
	}

	t.Run("unsafe parent", func(t *testing.T) {
		if err := os.Chmod(dir, 0o777); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o755)
		if c, err := DialMessageBus(ctx, dir); err == nil {
			c.Close()
			t.Fatal("unsafe dir accepted")
		}
	})
	t.Run("unsafe socket mode", func(t *testing.T) {
		p := filepath.Join(dir, "private", internalapi.MessageBusSocket)
		if err := os.Chmod(p, 0o666); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(p, 0o600)
		if c, err := DialMessageBus(ctx, dir); err == nil {
			c.Close()
			t.Fatal("unsafe mode accepted")
		}
	})
}
