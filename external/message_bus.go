package external

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"text/tabwriter"
	"time"

	"github.com/IceWhaleTech/CasaOS-Common/internalapi"
)

const (
	// Deprecated: only for removing the stale file; nothing reads it any more.
	MessageBusAddressFilename = "message-bus.url"
	APIMessageBus             = "/v2/message_bus"
	// MessageBusServer is the base URL for generated clients over NewMessageBusHTTPClient.
	MessageBusServer = "http://unix" + APIMessageBus
)

type EventType struct {
	Name             string
	SourceID         string
	PropertyTypeList []PropertyType
}

type PropertyType struct {
	Name        string
	Description *string
	Example     *string
}

func PrintEventTypesAsMarkdown(sourceID, version string, eventTypes []EventType) {
	fmt.Printf("## Source ID: `%s` (v%s)\n\n", sourceID, version)
	for _, eventType := range eventTypes {
		fmt.Printf("### Event Type: `%s`\n\n", eventType.Name)

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)

		fmt.Fprintln(w, "| Property\t| Description\t| Example\t|")
		fmt.Fprintln(w, "| --------\t| -----------\t| -------\t|")

		for _, propertyType := range eventType.PropertyTypeList {
			fmt.Fprintf(w, "| `%s`\t|", propertyType.Name)

			if propertyType.Description != nil {
				fmt.Fprintf(w, " %s", *propertyType.Description)
			}

			fmt.Fprintf(w, "\t|")

			if propertyType.Example != nil {
				fmt.Fprintf(w, " `%s`", *propertyType.Example)
			}

			fmt.Fprintln(w, "\t|")
		}
		w.Flush()

		fmt.Println()
	}
}

// NewMessageBusHTTPClient returns a client for the private MessageBus socket. It never
// falls back to TCP or /tmp and does not follow redirects. MessageBusServer only supplies
// the request host and path to generated clients.
func NewMessageBusHTTPClient(runtimePath string) *http.Client {
	client := internalapi.NewClient(runtimePath, internalapi.MessageBusSocket, 10*time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

// DialMessageBus opens a hardened connection to the private MessageBus socket (for the
// WebSocket subscriber). The caller owns the returned conn and must close it.
func DialMessageBus(ctx context.Context, runtimePath string) (net.Conn, error) {
	// The transport pools nothing when only DialContext is used, so there is nothing to close.
	return internalapi.NewTransport(runtimePath, internalapi.MessageBusSocket).DialContext(ctx, "", "")
}
