// Package internalapi provides private local transports for CasaOS services.
package internalapi

const (
	GatewaySocket = "gateway.sock"
	CasaOSSocket  = "casaos.sock"
	// UserServiceSocket is PRIVATE and key-only: it serves the token-signing JWKS
	// (and token validation) to local services. It must never be a public upstream.
	UserServiceSocket = "user-service.sock"
	// MessageBusSocket is PRIVATE: local services register event/action types, publish
	// and subscribe over it. It must never be a public upstream (see MessageBusPublicSocket).
	MessageBusSocket = "message-bus.sock"
)
