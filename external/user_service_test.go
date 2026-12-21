package external

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IceWhaleTech/CasaOS-Common/utils/constants"
	"github.com/orca-zhang/ecache"
)

func resetParseTokenCacheForTest(t *testing.T) {
	t.Helper()
	invalidParseTokenCache = ecache.NewLRUCache(2, 16, time.Minute)
	userServiceRuntimePath = constants.DefaultRuntimePath
	t.Cleanup(func() { userServiceRuntimePath = constants.DefaultRuntimePath })
}

func TestParseTokenDoesNotFallbackForInvalidCachedSentinel(t *testing.T) {
	resetParseTokenCacheForTest(t)

	const token = "invalid-token"
	invalidParseTokenCache.Put(token, tokenCacheSentinelInvalid)

	parsed, err := ParseToken(token)
	if !errors.Is(err, errTokenInvalid) {
		t.Fatalf("expected errTokenInvalid, got %v", err)
	}
	if parsed != nil {
		t.Fatalf("expected nil parsed token, got %+v", parsed)
	}
}

func resetPublicKeyCacheForTest(t *testing.T) {
	t.Helper()
	publicKeyMu.Lock()
	cachedPublicKey, lastUpdate = nil, time.Time{}
	publicKeyMu.Unlock()
	t.Cleanup(func() {
		publicKeyMu.Lock()
		cachedPublicKey, lastUpdate = nil, time.Time{}
		publicKeyMu.Unlock()
	})
}

// rogueTCP is a loopback listener standing in for a process that grabbed the old
// user-service.url port. Tests assert it never sees a connection.
func rogueTCP(t *testing.T) (addr string, conns *atomic.Int32) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	conns = new(atomic.Int32)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			c.Close()
		}
	}()
	t.Cleanup(func() { l.Close() })
	return "http://" + l.Addr().String(), conns
}

func TestGetPublicKeyMissingSocketFailsFastWithoutTCP(t *testing.T) {
	resetPublicKeyCacheForTest(t)
	dir := t.TempDir()
	addr, conns := rogueTCP(t)
	if err := os.WriteFile(filepath.Join(dir, UserServiceAddressFilename), []byte(addr), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if key, err := GetPublicKey(dir); err == nil || key != nil {
		t.Fatalf("expected error, got %v, %v", key, err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("missing socket was not rejected quickly")
	}
	time.Sleep(50 * time.Millisecond)
	if n := conns.Load(); n != 0 {
		t.Fatalf("rogue TCP listener received %d connections", n)
	}
}

func TestParseTokenMissingSocketFailsWithoutTCP(t *testing.T) {
	resetParseTokenCacheForTest(t)
	dir := t.TempDir()
	addr, conns := rogueTCP(t)
	if err := os.WriteFile(filepath.Join(dir, UserServiceAddressFilename), []byte(addr), 0o600); err != nil {
		t.Fatal(err)
	}
	userServiceRuntimePath = dir
	if parsed, err := ParseToken("tok"); err == nil || parsed != nil {
		t.Fatalf("expected error, got %v, %v", parsed, err)
	}
	time.Sleep(50 * time.Millisecond)
	if n := conns.Load(); n != 0 {
		t.Fatalf("rogue TCP listener received %d connections", n)
	}
}
