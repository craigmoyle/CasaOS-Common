//go:build linux

package external

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/IceWhaleTech/CasaOS-Common/internalapi"
)

type shareRequest struct{ method, path, body, contentType string }

// shareServer serves casaos.sock and records every request.
func shareServer(t *testing.T, dir string, h func(w http.ResponseWriter, r *http.Request)) func() []shareRequest {
	t.Helper()
	l, err := internalapi.Listen(dir, internalapi.CasaOSSocket)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var reqs []shareRequest
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, shareRequest{r.Method, r.URL.Path, string(body), r.Header.Get("Content-Type")})
		mu.Unlock()
		h(w, r)
	})}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	return func() []shareRequest { mu.Lock(); defer mu.Unlock(); return append([]shareRequest(nil), reqs...) }
}

func TestDeleteShareByMountPointSuccess(t *testing.T) {
	dir := privateRuntime(t)
	got := shareServer(t, dir, func(w http.ResponseWriter, r *http.Request) {})
	if err := NewShareService(dir).DeleteShareByMountPoint("/media/a b"); err != nil {
		t.Fatal(err)
	}
	want := shareRequest{"POST", "/v1/internal/samba/shares/delete-by-mount", `{"mount_point":"/media/a b"}`, "application/json"}
	if r := got(); len(r) != 1 || r[0] != want {
		t.Fatalf("got %+v, want %+v", r, want)
	}
}

func TestDeleteShareByMountPointErrors(t *testing.T) {
	for _, tc := range []struct {
		status    int
		body      string
		wantInErr []string
	}{
		{400, `{"message":"bad mount"}`, []string{"400", "bad mount"}},
		{500, `{"message":"boom"}`, []string{"500", "boom"}},
		{500, `not json`, []string{"500"}},
		{204, ``, []string{"204"}},
		{302, ``, []string{"302"}},
	} {
		dir := privateRuntime(t)
		got := shareServer(t, dir, func(w http.ResponseWriter, r *http.Request) {
			if tc.status == 302 {
				w.Header().Set("Location", "/elsewhere")
			}
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		})
		err := NewShareService(dir).DeleteShareByMountPoint("/media/a")
		if err == nil {
			t.Fatalf("%d: no error", tc.status)
		}
		for _, w := range tc.wantInErr {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%d: %q lacks %q", tc.status, err, w)
			}
		}
		if n := len(got()); n != 1 {
			t.Errorf("%d: %d requests, want 1 (no retry/redirect)", tc.status, n)
		}
	}
}

func TestDeleteShareByMountPointBoundsResponse(t *testing.T) {
	dir := privateRuntime(t)
	shareServer(t, dir, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		io.WriteString(w, `{"message":"`+strings.Repeat("x", 1<<20)+`"}`)
	})
	err := NewShareService(dir).DeleteShareByMountPoint("/media/a")
	if err == nil || !strings.Contains(err.Error(), "500") || len(err.Error()) > 8192 {
		t.Fatalf("err = %.200v (len %d)", err, len(err.Error()))
	}
}

func TestDeleteShareByMountPointValidationContactsNoServer(t *testing.T) {
	dir := privateRuntime(t)
	got := shareServer(t, dir, func(w http.ResponseWriter, r *http.Request) {})
	svc := NewShareService(dir)
	for _, p := range []string{"", "a", "/", "/a/", "/a/../b", "/a//b", "/a\x00", "/" + strings.Repeat("a", 4096)} {
		if svc.DeleteShareByMountPoint(p) == nil {
			t.Errorf("%q accepted", p)
		}
	}
	if err := svc.DeleteShareByMountPoint("/" + strings.Repeat("a", 4095)); err != nil {
		t.Errorf("4096-byte path rejected: %v", err)
	}
	if n := len(got()); n != 1 {
		t.Fatalf("%d requests, want only the valid one", n)
	}
}

func TestDeleteShareByMountPointNoRetryOnReset(t *testing.T) {
	dir := privateRuntime(t)
	var mu sync.Mutex
	calls := 0
	got := shareServer(t, dir, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 { // first call succeeds, leaving a reused keep-alive connection
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close() // response lost after the request was read
		}
	})
	svc := NewShareService(dir)
	if err := svc.DeleteShareByMountPoint("/media/a"); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteShareByMountPoint("/media/a"); err == nil {
		t.Fatal("reset accepted as success")
	}
	if n := len(got()); n != 2 {
		t.Fatalf("%d requests, want 2 (no retry)", n)
	}
}

func TestDeleteShareByMountPointNoSocket(t *testing.T) {
	if err := NewShareService(privateRuntime(t)).DeleteShareByMountPoint("/media/a"); err == nil {
		t.Fatal("missing socket accepted")
	}
}
