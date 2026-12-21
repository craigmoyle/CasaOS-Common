//go:build linux

package external

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IceWhaleTech/CasaOS-Common/internalapi"
	"github.com/IceWhaleTech/CasaOS-Common/utils/jwt"
)

func serveUserService(t *testing.T, dir string, h http.Handler) {
	t.Helper()
	l, err := internalapi.Listen(dir, internalapi.UserServiceSocket)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: h}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
}

func decodeBig(t *testing.T, v string) *big.Int {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil {
		t.Fatal(err)
	}
	return new(big.Int).SetBytes(b)
}

func jwksFor(t *testing.T) []byte {
	t.Helper()
	_, pub, err := jwt.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	b, err := jwt.GenerateJwksJSON(pub)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func jwksHandler(body []byte, requests *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+jwt.JWKSPath {
			http.NotFound(w, r)
			return
		}
		if requests != nil {
			requests.Add(1)
		}
		w.Write(body)
	})
}

func TestGetPublicKeyOverSocketIgnoresStaleAddressFile(t *testing.T) {
	resetPublicKeyCacheForTest(t)
	dir := privateRuntime(t)
	addr, conns := rogueTCP(t)
	if err := os.WriteFile(filepath.Join(dir, UserServiceAddressFilename), []byte(addr), 0o600); err != nil {
		t.Fatal(err)
	}
	serveUserService(t, dir, jwksHandler(jwksFor(t), nil))
	key, err := GetPublicKey(dir)
	if err != nil || key == nil {
		t.Fatalf("GetPublicKey: %v, %v", key, err)
	}
	if n := conns.Load(); n != 0 {
		t.Fatalf("rogue TCP listener received %d connections", n)
	}
}

func TestGetPublicKeyMissingSocketFailsFastLinux(t *testing.T) {
	resetPublicKeyCacheForTest(t)
	dir := privateRuntime(t)
	addr, conns := rogueTCP(t)
	if err := os.WriteFile(filepath.Join(dir, UserServiceAddressFilename), []byte(addr), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := GetPublicKey(dir); err == nil {
		t.Fatal("expected error")
	}
	if time.Since(start) > 2*time.Second || conns.Load() != 0 {
		t.Fatalf("slow (%s) or TCP used (%d)", time.Since(start), conns.Load())
	}
}

func TestGetPublicKeyRejectsBadResponses(t *testing.T) {
	good := jwksFor(t)
	var padded bytes.Buffer
	padded.Write(good)
	padded.Write(bytes.Repeat([]byte(" "), maxJWKSBytes))
	cases := map[string]http.Handler{
		"oversized":  jwksHandler(padded.Bytes(), nil),
		"malformed":  jwksHandler([]byte("{not json"), nil),
		"no keys":    jwksHandler([]byte(`{"keys":[]}`), nil),
		"bad x":      jwksHandler([]byte(`{"keys":[{"kty":"EC","x":"!!","y":"AA"}]}`), nil),
		"bad y":      jwksHandler([]byte(`{"keys":[{"kty":"EC","x":"AA","y":"!!"}]}`), nil),
		"status 500": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "x", 500) }),
		"status 404": http.NotFoundHandler(),
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			resetPublicKeyCacheForTest(t)
			dir := privateRuntime(t)
			serveUserService(t, dir, h)
			if key, err := GetPublicKey(dir); err == nil || key != nil {
				t.Fatalf("expected rejection, got %v, %v", key, err)
			}
		})
	}
}

func TestGetPublicKeyUsesFirstKeyAndCaches(t *testing.T) {
	resetPublicKeyCacheForTest(t)
	dir := privateRuntime(t)
	var first, second jwt.JWKS
	if err := json.Unmarshal(jwksFor(t), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(jwksFor(t), &second); err != nil {
		t.Fatal(err)
	}
	both, _ := json.Marshal(jwt.JWKS{Keys: append(first.Keys, second.Keys...)})
	var requests atomic.Int32
	serveUserService(t, dir, jwksHandler(both, &requests))
	k1, err := GetPublicKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	if k1.X.Cmp(decodeBig(t, first.Keys[0].X)) != 0 {
		t.Fatal("first key not used")
	}
	k2, err := GetPublicKey(dir)
	if err != nil || k2 != k1 {
		t.Fatalf("cache miss: %v", err)
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("expected 1 request, got %d", n)
	}
}

func TestGetPublicKeyConcurrentCache(t *testing.T) {
	resetPublicKeyCacheForTest(t)
	dir := privateRuntime(t)
	serveUserService(t, dir, jwksHandler(jwksFor(t), nil))
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if key, err := GetPublicKey(dir); err != nil || key == nil {
				t.Errorf("GetPublicKey: %v, %v", key, err)
			}
		}()
	}
	wg.Wait()
}

func TestGetPublicKeyTimesOutWithoutBlockingCache(t *testing.T) {
	resetPublicKeyCacheForTest(t)
	old := jwksFetchTimeout
	jwksFetchTimeout = 200 * time.Millisecond
	defer func() { jwksFetchTimeout = old }()
	release := make(chan struct{})
	dir := privateRuntime(t)
	serveUserService(t, dir, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer close(release)

	// Three concurrent fetches must all fail together, not one after another.
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			done := make(chan error, 1)
			go func() { _, err := GetPublicKey(dir); done <- err }()
			select {
			case err := <-done:
				if err == nil {
					t.Error("expected timeout error")
				}
			case <-time.After(3 * time.Second):
				t.Error("GetPublicKey hung on a stalled user service")
			}
		}()
	}
	wg.Wait()
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("fetches were serialized or unbounded: %s", elapsed)
	}
}

func parseTokenHandler(username string, requests *atomic.Int32, status int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/users/parse-token" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		requests.Add(1)
		if status != http.StatusOK {
			http.Error(w, "x", status)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"success": 1, "data": map[string]any{
			"valid": true, "expires_at": time.Now().Add(time.Hour).Unix(), "username": username, "role": "admin", "user_id": 1,
		}})
	})
}

func TestParseTokenOverPrivateSocketIgnoresRogueTCP(t *testing.T) {
	resetParseTokenCacheForTest(t)
	dir := privateRuntime(t)
	userServiceRuntimePath = dir
	addr, conns := rogueTCP(t)
	if err := os.WriteFile(filepath.Join(dir, UserServiceAddressFilename), []byte(addr), 0o600); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	serveUserService(t, dir, parseTokenHandler("real", &requests, http.StatusOK))
	for i := 0; i < 2; i++ { // successful results are never cached
		parsed, err := ParseToken("good-token")
		if err != nil || parsed == nil || parsed.Username != "real" {
			t.Fatalf("ParseToken: %+v, %v", parsed, err)
		}
	}
	if requests.Load() != 2 || conns.Load() != 0 {
		t.Fatalf("requests=%d rogue=%d", requests.Load(), conns.Load())
	}
}

func TestParseTokenCachesUnauthorizedResponse(t *testing.T) {
	resetParseTokenCacheForTest(t)
	dir := privateRuntime(t)
	userServiceRuntimePath = dir
	var requests atomic.Int32
	serveUserService(t, dir, parseTokenHandler("", &requests, http.StatusUnauthorized))
	for i := 0; i < 2; i++ {
		parsed, err := ParseToken("deleted-user-token")
		if parsed != nil || err == nil {
			t.Fatalf("expected failure, got %+v, %v", parsed, err)
		}
		if i == 1 && err != errTokenInvalid {
			t.Fatalf("expected cached errTokenInvalid, got %v", err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("expected 1 request, got %d", requests.Load())
	}
}
