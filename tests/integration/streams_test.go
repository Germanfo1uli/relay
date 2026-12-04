package integration

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestWebSocketAndEventStream(t *testing.T) {
	token := newToken(t)
	h := newHarness(t, map[string]string{"stream": token})
	release := make(chan struct{})
	port := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/events" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: first\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-release:
				fmt.Fprint(w, "data: second\n\n")
			case <-r.Context().Done():
			}
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		for {
			typ, data, err := ws.Read(r.Context())
			if err != nil {
				return
			}
			if ws.Write(r.Context(), typ, data) != nil {
				return
			}
		}
	})
	defer close(release)
	events, _, cancel := h.start(t, "stream", token, port)
	event(t, events, "connected")

	ctx, finish := context.WithTimeout(t.Context(), 8*time.Second)
	defer finish()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.url("stream")+"/events", nil)
	req.Header.Set("Accept", "text/event-stream")
	response, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || response.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("unexpected SSE response: %s", response.Status)
	}
	first, err := bufio.NewReader(response.Body).ReadString('\n')
	if err != nil || first != "data: first\n" {
		t.Fatalf("first event not flushed: %q, %v", first, err)
	}

	transport := h.client.Transport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	transport.Protocols = protocols
	dial := &websocket.DialOptions{HTTPClient: &http.Client{Transport: transport}}
	address := "wss" + strings.TrimPrefix(h.url("stream"), "https") + "/websocket"
	firstSocket, _, err := websocket.Dial(ctx, address, dial)
	if err != nil {
		t.Fatal(err)
	}
	defer firstSocket.CloseNow()
	secondSocket, _, err := websocket.Dial(ctx, address, dial)
	if err != nil {
		t.Fatal(err)
	}
	defer secondSocket.CloseNow()
	for i, ws := range []*websocket.Conn{firstSocket, secondSocket} {
		message := []byte{0, 7, byte(i), 255}
		if err := ws.Write(ctx, websocket.MessageBinary, message); err != nil {
			t.Fatal(err)
		}
		typ, data, err := ws.Read(ctx)
		if err != nil || typ != websocket.MessageBinary || string(data) != string(message) {
			t.Fatalf("incorrect binary echo %v %v %v", typ, data, err)
		}
	}
	reading := make(chan error, 1)
	go func() { _, _, err := firstSocket.Read(ctx); reading <- err }()
	if err := firstSocket.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-reading:
		if err == nil {
			t.Fatal("socket survived agent shutdown")
		}
	case <-ctx.Done():
		t.Fatal("socket failed to close when the agent stopped")
	}
}
