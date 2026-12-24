package jellycompat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestHandleSocket_SendsForceKeepAliveAndEchoesKeepAlive(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(HandleSocket))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d, want 101", resp.StatusCode)
	}

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read ForceKeepAlive: %v", err)
	}
	var force wsOutboundMessage
	if err := json.Unmarshal(raw, &force); err != nil {
		t.Fatalf("unmarshal ForceKeepAlive: %v", err)
	}
	if force.MessageType != "ForceKeepAlive" {
		t.Fatalf("first message type = %q, want ForceKeepAlive", force.MessageType)
	}
	switch data := force.Data.(type) {
	case float64:
		if int(data) != compatWebSocketLostTimeout {
			t.Fatalf("ForceKeepAlive Data = %v, want %d", data, compatWebSocketLostTimeout)
		}
	case int:
		if data != compatWebSocketLostTimeout {
			t.Fatalf("ForceKeepAlive Data = %v, want %d", data, compatWebSocketLostTimeout)
		}
	default:
		t.Fatalf("ForceKeepAlive Data type = %T, want numeric %d", force.Data, compatWebSocketLostTimeout)
	}

	if err := conn.WriteJSON(wsOutboundMessage{MessageType: "KeepAlive"}); err != nil {
		t.Fatalf("write KeepAlive: %v", err)
	}
	_, raw, err = conn.ReadMessage()
	if err != nil {
		t.Fatalf("read KeepAlive echo: %v", err)
	}
	var keep wsOutboundMessage
	if err := json.Unmarshal(raw, &keep); err != nil {
		t.Fatalf("unmarshal KeepAlive echo: %v", err)
	}
	if keep.MessageType != "KeepAlive" {
		t.Fatalf("echo type = %q, want KeepAlive", keep.MessageType)
	}
}