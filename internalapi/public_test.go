package internalapi

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestCasaOSPublicPrefixes(t *testing.T) {
	want := []string{"/v1/sys", "/v1/port", "/v1/file", "/v1/folder", "/v1/batch", "/v1/image", "/v1/samba", "/v1/notify", "/v1/driver", "/v1/cloud", "/v1/recover", "/v1/other", "/v1/zt", "/v1/test", "/v2/casaos", "/doc/v2/casaos", "/v3/file"}
	got := CasaOSPublicPrefixes()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	seen := map[string]bool{}
	for _, p := range got {
		if !strings.HasPrefix(p, "/") || seen[p] {
			t.Fatalf("bad or duplicate prefix %q", p)
		}
		seen[p] = true
	}
	got[0] = "mutated"
	if CasaOSPublicPrefixes()[0] != "/v1/sys" {
		t.Fatal("returned slice is shared")
	}
}

func TestPublicSocketDistinct(t *testing.T) {
	if CasaOSPublicSocket == CasaOSSocket || CasaOSPublicSocket != "casaos-public.sock" || CasaOSPublicTarget != "casaos-unix://public" {
		t.Fatal("bad public constants")
	}
}

func TestPublicUpstreamRegistry(t *testing.T) {
	ups := PublicUpstreams()
	if len(ups) != 5 {
		t.Fatalf("registry too small: %v", ups)
	}
	private := map[string]bool{CasaOSSocket: true, GatewaySocket: true, UserServiceSocket: true, MessageBusSocket: true}
	names, sockets, targets := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, u := range ups {
		if names[u.Name] || sockets[u.Socket] || targets[u.Target] {
			t.Fatalf("duplicate name/socket/target in %+v", u)
		}
		names[u.Name], sockets[u.Socket], targets[u.Target] = true, true, true
		// casaos keeps its historical "casaos-unix://public" target; newer upstreams use their Name.
		if !regexp.MustCompile(`^casaos-unix://[a-z][a-z0-9-]*$`).MatchString(u.Target) || u.Name != "casaos" && u.Target != "casaos-unix://"+u.Name {
			t.Errorf("bad target %q for %q", u.Target, u.Name)
		}
		if private[u.Socket] || u.Socket == "" {
			t.Errorf("%s socket %q is private or empty", u.Name, u.Socket)
		}
		if len(u.Prefixes) == 0 {
			t.Errorf("%s has no prefixes", u.Name)
		}
		for _, p := range u.Prefixes {
			if !strings.HasPrefix(p, "/") {
				t.Errorf("%s prefix %q lacks leading slash", u.Name, p)
			}
		}
	}
	for i, a := range ups {
		for j, b := range ups {
			if i == j {
				continue
			}
			for _, p := range a.Prefixes {
				for _, q := range b.Prefixes {
					if strings.HasPrefix(q, p) {
						t.Errorf("%s prefix %q overlaps %s prefix %q", a.Name, p, b.Name, q)
					}
				}
			}
		}
	}
	// Distinct from the private sockets and a duplicate-free set within one upstream.
	for _, u := range ups {
		seen := map[string]bool{}
		for _, p := range u.Prefixes {
			if seen[p] {
				t.Errorf("%s duplicate prefix %q", u.Name, p)
			}
			seen[p] = true
		}
	}
}

func TestPublicUpstreamValues(t *testing.T) {
	if UserServiceSocket != "user-service.sock" || UserServicePublicSocket != "user-service-public.sock" || UserServicePublicTarget != "casaos-unix://user-service" {
		t.Fatal("bad user-service constants")
	}
	u, ok := PublicUpstreamByTarget(UserServicePublicTarget)
	if !ok || u.Name != "user-service" || u.Socket != UserServicePublicSocket {
		t.Fatalf("got %+v %v", u, ok)
	}
	if !reflect.DeepEqual(u.Prefixes, []string{"/v1/users", "/v2/users", "/doc/v2/users", "/.well-known/jwks.json"}) {
		t.Fatalf("prefixes %v", u.Prefixes)
	}
	c, ok := PublicUpstreamBySocket(CasaOSPublicSocket)
	if !ok || c.Name != "casaos" || c.Target != CasaOSPublicTarget || !reflect.DeepEqual(c.Prefixes, CasaOSPublicPrefixes()) {
		t.Fatalf("got %+v %v", c, ok)
	}
	if _, ok := PublicUpstreamByTarget("casaos-unix://nope"); ok {
		t.Fatal("unknown target found")
	}
	if _, ok := PublicUpstreamBySocket(UserServiceSocket); ok {
		t.Fatal("private socket found in public registry")
	}
}

func TestAppManagementUpstream(t *testing.T) {
	if AppManagementPublicSocket != "app-management-public.sock" || AppManagementPublicTarget != "casaos-unix://app-management" {
		t.Fatal("bad app-management constants")
	}
	u, ok := PublicUpstreamByTarget(AppManagementPublicTarget)
	if !ok || u.Name != "app-management" || u.Socket != AppManagementPublicSocket {
		t.Fatalf("got %+v %v", u, ok)
	}
	want := []string{"/v1/apps", "/v1/container", "/v1/app-categories", "/v1doc/v1/app_management", "/v2/app_management", "/doc/v2/app_management"}
	if !reflect.DeepEqual(u.Prefixes, want) {
		t.Fatalf("prefixes %v", u.Prefixes)
	}
	if s, ok := PublicUpstreamBySocket(AppManagementPublicSocket); !ok || s.Target != AppManagementPublicTarget {
		t.Fatalf("by socket: %+v %v", s, ok)
	}
}

func TestMessageBusUpstream(t *testing.T) {
	if MessageBusSocket != "message-bus.sock" || MessageBusPublicSocket != "message-bus-public.sock" || MessageBusPublicTarget != "casaos-unix://message-bus" {
		t.Fatal("bad message-bus constants")
	}
	u, ok := PublicUpstreamByTarget(MessageBusPublicTarget)
	if !ok || u.Name != "message-bus" || u.Socket != MessageBusPublicSocket {
		t.Fatalf("got %+v %v", u, ok)
	}
	if !reflect.DeepEqual(u.Prefixes, []string{"/v2/message_bus", "/doc/v2/message_bus"}) {
		t.Fatalf("prefixes %v", u.Prefixes)
	}
	if _, ok := PublicUpstreamBySocket(MessageBusSocket); ok {
		t.Fatal("private message-bus socket found in public registry")
	}
}

func TestLocalStorageUpstream(t *testing.T) {
	if LocalStoragePublicSocket != "local-storage-public.sock" || LocalStoragePublicTarget != "casaos-unix://local-storage" {
		t.Fatal("bad local-storage constants")
	}
	u, ok := PublicUpstreamByTarget(LocalStoragePublicTarget)
	if !ok || u.Name != "local-storage" || u.Socket != LocalStoragePublicSocket {
		t.Fatalf("got %+v %v", u, ok)
	}
	want := []string{"/v1/usb", "/v1/disks", "/v1/storage", "/v2/local_storage", "/doc/v2/local_storage"}
	if !reflect.DeepEqual(u.Prefixes, want) {
		t.Fatalf("prefixes %v", u.Prefixes)
	}
	if s, ok := PublicUpstreamBySocket(LocalStoragePublicSocket); !ok || s.Target != LocalStoragePublicTarget {
		t.Fatalf("by socket: %+v %v", s, ok)
	}
}

func TestPublicUpstreamsDeepCopy(t *testing.T) {
	ups := PublicUpstreams()
	ups[0].Prefixes[0], ups[0].Name = "mutated", "mutated"
	ups[1].Prefixes = append(ups[1].Prefixes[:0], "/x")
	u, _ := PublicUpstreamByTarget(CasaOSPublicTarget)
	u.Prefixes[0] = "mutated"
	again := PublicUpstreams()
	if again[0].Name != "casaos" || again[0].Prefixes[0] != "/v1/sys" || again[1].Prefixes[0] != "/v1/users" {
		t.Fatalf("registry mutated: %+v", again)
	}
	if CasaOSPublicPrefixes()[0] != "/v1/sys" {
		t.Fatal("casaos prefixes mutated")
	}
	ups[2].Prefixes[0] = "mutated"
	if PublicUpstreams()[2].Prefixes[0] != "/v1/apps" {
		t.Fatal("app-management prefixes mutated")
	}
	ups[4].Prefixes[0] = "mutated"
	if PublicUpstreams()[4].Prefixes[0] != "/v1/usb" {
		t.Fatal("local-storage prefixes mutated")
	}
}
