package internalapi

import "net/http"

const (
	// CasaOSPublicSocket serves CasaOS's public (JWT-authenticated) router. It is
	// separate from the privileged CasaOSSocket and must never be mistaken for it.
	CasaOSPublicSocket = "casaos-public.sock"
	// CasaOSPublicTarget is the sentinel gateway route target for CasaOSPublicSocket.
	// It is only valid as this exact string; never parse it for a host or path.
	CasaOSPublicTarget = "casaos-unix://public"

	// UserServicePublicSocket serves UserService's public router (not UserServiceSocket).
	UserServicePublicSocket = "user-service-public.sock"
	// UserServicePublicTarget is the sentinel gateway route target for UserServicePublicSocket.
	UserServicePublicTarget = "casaos-unix://user-service"

	// AppManagementPublicSocket serves AppManagement's public router (token-authenticated).
	AppManagementPublicSocket = "app-management-public.sock"
	// AppManagementPublicTarget is the sentinel gateway route target for AppManagementPublicSocket.
	AppManagementPublicTarget = "casaos-unix://app-management"

	// MessageBusPublicSocket serves MessageBus's public (token-authenticated) router (not MessageBusSocket).
	MessageBusPublicSocket = "message-bus-public.sock"
	// MessageBusPublicTarget is the sentinel gateway route target for MessageBusPublicSocket.
	MessageBusPublicTarget = "casaos-unix://message-bus"

	// LocalStoragePublicSocket serves LocalStorage's public (token-authenticated) router.
	LocalStoragePublicSocket = "local-storage-public.sock"
	// LocalStoragePublicTarget is the sentinel gateway route target for LocalStoragePublicSocket.
	LocalStoragePublicTarget = "casaos-unix://local-storage"
)

// PublicUpstream is a service whose public router is reachable by Gateway over a
// dedicated socket. Target is a sentinel to match exactly, never to parse.
type PublicUpstream struct {
	Name, Socket, Target string
	Prefixes             []string
}

var casaOSPublicPrefixes = []string{
	"/v1/sys", "/v1/port", "/v1/file", "/v1/folder", "/v1/batch", "/v1/image", "/v1/samba",
	"/v1/notify", "/v1/driver", "/v1/cloud", "/v1/recover", "/v1/other", "/v1/zt", "/v1/test",
	"/v2/casaos", "/doc/v2/casaos", "/v3/file",
}

// Mirrors CasaOS-UserService route.V2APIPath (openapi servers url), route.V2DocPath
// and jwt.JWKSPath. No prefix may be a string prefix of another upstream's prefix.
var userServicePublicPrefixes = []string{"/v1/users", "/v2/users", "/doc/v2/users", "/.well-known/jwks.json"}

// Mirrors CasaOS-AppManagement's Gateway registrations: route.V1DocPath, route.V2APIPath and
// route.V2DocPath (derived from its openapi servers url), plus the two vestigial v1 prefixes.
var appManagementPublicPrefixes = []string{
	"/v1/apps", "/v1/container", "/v1/app-categories", "/v1doc/v1/app_management",
	"/v2/app_management", "/doc/v2/app_management",
}

// Mirrors CasaOS-MessageBus main.go: the openapi servers url (/v2/message_bus) and its "/doc" variant.
var messageBusPublicPrefixes = []string{"/v2/message_bus", "/doc/v2/message_bus"}

// Mirrors CasaOS-LocalStorage main.go: the three v1 prefixes it registers with Gateway (its /v1/cloud,
// /v1/driver and /v1/recover routes are deliberately not registered), plus route.V2APIPath and
// route.V2DocPath (derived from its openapi servers url).
var localStoragePublicPrefixes = []string{
	"/v1/usb", "/v1/disks", "/v1/storage", "/v2/local_storage", "/doc/v2/local_storage",
}

var publicUpstreams = []PublicUpstream{
	{"casaos", CasaOSPublicSocket, CasaOSPublicTarget, casaOSPublicPrefixes},
	{"user-service", UserServicePublicSocket, UserServicePublicTarget, userServicePublicPrefixes},
	{"app-management", AppManagementPublicSocket, AppManagementPublicTarget, appManagementPublicPrefixes},
	{"message-bus", MessageBusPublicSocket, MessageBusPublicTarget, messageBusPublicPrefixes},
	{"local-storage", LocalStoragePublicSocket, LocalStoragePublicTarget, localStoragePublicPrefixes},
}

// PublicUpstreams returns deep copies of the registry. New public prefixes must
// be added here before deployment, or Gateway will not route them.
func PublicUpstreams() []PublicUpstream {
	out := make([]PublicUpstream, len(publicUpstreams))
	for i, u := range publicUpstreams {
		out[i] = u
		out[i].Prefixes = append([]string(nil), u.Prefixes...)
	}
	return out
}

func findPublicUpstream(match func(PublicUpstream) bool) (PublicUpstream, bool) {
	for _, u := range PublicUpstreams() {
		if match(u) {
			return u, true
		}
	}
	return PublicUpstream{}, false
}

// PublicUpstreamByTarget looks up an upstream by its exact sentinel target.
func PublicUpstreamByTarget(target string) (PublicUpstream, bool) {
	return findPublicUpstream(func(u PublicUpstream) bool { return u.Target == target })
}

// PublicUpstreamBySocket looks up an upstream by its public socket name.
func PublicUpstreamBySocket(socket string) (PublicUpstream, bool) {
	return findPublicUpstream(func(u PublicUpstream) bool { return u.Socket == socket })
}

// CasaOSPublicPrefixes returns the route prefixes served by CasaOSPublicSocket.
// A fresh copy is returned on every call.
func CasaOSPublicPrefixes() []string { return append([]string(nil), casaOSPublicPrefixes...) }

// NewPublicTransport returns a transport hard-wired to CasaOSPublicSocket.
func NewPublicTransport(runtimePath string) *http.Transport {
	return NewTransport(runtimePath, CasaOSPublicSocket)
}

// NewPublicTransportFor returns a transport hard-wired to u.Socket.
func NewPublicTransportFor(runtimePath string, u PublicUpstream) *http.Transport {
	return NewTransport(runtimePath, u.Socket)
}
