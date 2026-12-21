//go:build linux

package external

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IceWhaleTech/CasaOS-Common/internalapi"
	"github.com/IceWhaleTech/CasaOS-Common/model"
)

func privateRuntime(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(home, ".casaos-clients-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestPrivateClients(t *testing.T) {
	dir := privateRuntime(t)
	type request struct{ method, path, body, contentType, accept string }
	requests := make(chan request, 10)
	serve := func(name string) {
		l, err := internalapi.Listen(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			requests <- request{r.Method, r.URL.Path, string(body), r.Header.Get("Content-Type"), r.Header.Get("Accept")}
			switch r.URL.Path {
			case APIGatewayRoutes:
				w.WriteHeader(http.StatusCreated)
			case APIGatewayPort:
				io.WriteString(w, `{"data":8080}`)
			}
		})}
		go s.Serve(l)
		t.Cleanup(func() { s.Close() })
	}
	serve(internalapi.GatewaySocket)
	serve(internalapi.CasaOSSocket)
	gateway, err := NewManagementService(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := gateway.CreateRoute(&model.Route{}); err != nil {
		t.Fatal(err)
	}
	if err := gateway.ChangePort(&model.ChangePortRequest{}); err != nil {
		t.Fatal(err)
	}
	if err, data := gateway.GetPort(); err != nil || data != `{"data":8080}` {
		t.Fatalf("GetPort: %q, %v", data, err)
	}
	if err := NewNotifyService(dir).SendSystemStatusNotify(map[string]interface{}{"ok": true}); err != nil {
		t.Fatal(err)
	}
	if err := NewShareService(dir).DeleteShare("abc"); err != nil {
		t.Fatal(err)
	}
	want := []request{
		{method: "GET", path: "/ping"},
		{method: "POST", path: APIGatewayRoutes, contentType: "application/json"},
		{method: "PUT", path: APIGatewayPort, contentType: "application/json", accept: "application/json"},
		{method: "GET", path: APIGatewayPort},
		{method: "POST", path: APICasaOSNotify + "/system_status", body: `{"ok":true}`, contentType: "application/json"},
		{method: "DELETE", path: APICasaOSShare + "/abc", body: `{}`, contentType: "application/json"},
	}
	for _, expected := range want {
		got := <-requests
		if got.method != expected.method || got.path != expected.path || got.contentType != expected.contentType || got.accept != expected.accept || expected.body != "" && got.body != expected.body {
			t.Errorf("got %+v, want %+v", got, expected)
		}
		if got.contentType == "application/json" && !json.Valid([]byte(got.body)) {
			t.Errorf("invalid JSON %q", got.body)
		}
	}
}

func TestPrivateClientStatusCodes(t *testing.T) {
	dir := privateRuntime(t)
	var status atomic.Int32
	status.Store(http.StatusTeapot)
	for _, name := range []string{internalapi.GatewaySocket, internalapi.CasaOSSocket} {
		listener, err := internalapi.Listen(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/ping" {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(int(status.Load()))
		})}
		go server.Serve(listener)
		t.Cleanup(func() { server.Close() })
	}
	gateway, err := NewManagementService(dir)
	if err != nil {
		t.Fatal(err)
	}
	if gateway.CreateRoute(&model.Route{}) == nil {
		t.Error("CreateRoute accepted failure")
	}
	if gateway.ChangePort(&model.ChangePortRequest{}) == nil {
		t.Error("ChangePort accepted failure")
	}
	if err, _ := gateway.GetPort(); err == nil {
		t.Error("GetPort accepted failure")
	}
	if NewNotifyService(dir).SendNotify("test", nil) == nil {
		t.Error("notify accepted failure")
	}
	if NewShareService(dir).DeleteShare("test") == nil {
		t.Error("share accepted failure")
	}
	status.Store(http.StatusOK)
	if gateway.CreateRoute(&model.Route{}) == nil {
		t.Error("CreateRoute accepted 200 rather than 201")
	}
	status.Store(http.StatusCreated)
	if gateway.ChangePort(&model.ChangePortRequest{}) == nil {
		t.Error("ChangePort accepted 201 rather than 200")
	}
	if NewNotifyService(dir).SendNotify("test", nil) == nil {
		t.Error("notify accepted 201 rather than 200")
	}
	if NewShareService(dir).DeleteShare("test") == nil {
		t.Error("share accepted 201 rather than 200")
	}
}

func TestManagementWaitsForSocketAndReadiness(t *testing.T) {
	dir := privateRuntime(t)
	type result struct {
		service ManagementService
		err     error
	}
	resultCh := make(chan result, 1)
	go func() {
		service, err := NewManagementService(dir)
		resultCh <- result{service, err}
	}()
	select {
	case result := <-resultCh:
		t.Fatalf("returned before socket was available: %v", result.err)
	case <-time.After(200 * time.Millisecond):
	}
	listener, err := internalapi.Listen(dir, internalapi.GatewaySocket)
	if err != nil {
		t.Fatal(err)
	}
	var pings atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ping" || pings.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})}
	go server.Serve(listener)
	defer server.Close()
	select {
	case result := <-resultCh:
		if result.err != nil || result.service == nil || pings.Load() < 2 {
			t.Fatalf("service = %v, error = %v, pings = %d", result.service, result.err, pings.Load())
		}
	case <-time.After(6 * time.Second):
		t.Fatal("gateway did not become ready")
	}
}

func TestManagementReadinessDeadlineIncludesPing(t *testing.T) {
	dir := privateRuntime(t)
	listener, err := internalapi.Listen(dir, internalapi.GatewaySocket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})}
	go server.Serve(listener)
	defer server.Close()
	start := time.Now()
	if _, err := NewManagementService(dir); err == nil {
		t.Fatal("unresponsive gateway accepted")
	}
	if elapsed := time.Since(start); elapsed < 9*time.Second || elapsed > 15*time.Second {
		t.Errorf("management readiness took %v, want about 10 seconds", elapsed)
	}
}

func TestNoAddressFileFallback(t *testing.T) {
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer s.Close()
	dir := privateRuntime(t)
	for _, name := range []string{ManagementURLFilename, CasaOSURLFilename} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s.URL), 0600); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	if _, err := NewManagementService(dir); err == nil {
		t.Error("management fell back")
	}
	if elapsed := time.Since(start); elapsed < 9*time.Second || elapsed > 15*time.Second {
		t.Errorf("management readiness took %v, want about 10 seconds", elapsed)
	}
	if err := NewNotifyService(dir).SendNotify("test", nil); err == nil {
		t.Error("notify fell back")
	}
	if err := NewShareService(dir).DeleteShare("test"); err == nil {
		t.Error("share fell back")
	}
	if hits.Load() != 0 {
		t.Fatal("TCP server contacted")
	}
}
