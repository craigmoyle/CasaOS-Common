//go:build !linux

package internalapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

var errUnsupported = errors.New("private sockets require Linux peer credentials")

func Listen(runtimePath, socketName string) (net.Listener, error) { return nil, errUnsupported }

func NewTransport(runtimePath, socketName string) *http.Transport {
	return &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, errUnsupported },
	}
}

func NewClient(runtimePath, socketName string, timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: NewTransport(runtimePath, socketName)}
}
