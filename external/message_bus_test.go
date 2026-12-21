package external

import "testing"

func TestMessageBusServer(t *testing.T) {
	if APIMessageBus != "/v2/message_bus" || MessageBusServer != "http://unix/v2/message_bus" {
		t.Fatalf("APIMessageBus=%q MessageBusServer=%q", APIMessageBus, MessageBusServer)
	}
}
