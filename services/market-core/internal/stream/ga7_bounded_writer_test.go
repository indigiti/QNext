package stream

import (
	"encoding/binary"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type faultStreamWriter struct {
	deadline    time.Time
	deadlineErr error
	writeErr    error
	jsonWrites  int
	rawWrites   int
	closed      bool
}

func (w *faultStreamWriter) SetWriteDeadline(at time.Time) error {
	w.deadline = at
	return w.deadlineErr
}
func (w *faultStreamWriter) WriteMessage(_ int, _ []byte) error {
	w.rawWrites++
	return w.writeErr
}
func (w *faultStreamWriter) WriteJSON(_ any) error {
	w.jsonWrites++
	return w.writeErr
}
func (w *faultStreamWriter) Close() error {
	w.closed = true
	return nil
}

func TestBoundedStreamWriteClosesFailedConnection(t *testing.T) {
	failure := errors.New("injected socket failure")
	for _, tc := range []struct {
		name     string
		writer   *faultStreamWriter
		encoded  bool
		wantJSON int
		wantRaw  int
		wantErr  bool
	}{
		{"deadline", &faultStreamWriter{deadlineErr: failure}, false, 0, 0, true},
		{"json", &faultStreamWriter{writeErr: failure}, false, 1, 0, true},
		{"encoded", &faultStreamWriter{writeErr: failure}, true, 0, 1, true},
		{"success", &faultStreamWriter{}, false, 1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := serverMessage{Op: "heartbeat"}
			if tc.encoded {
				message.encoded = &sharedLiveEncoding{data: []byte("{}")}
			}
			before := time.Now()
			err := writeBoundedStreamMessage(tc.writer, message, time.Second)
			if (err != nil) != tc.wantErr || tc.writer.closed != tc.wantErr {
				t.Fatalf("write failure cleanup: %v closed=%v", err, tc.writer.closed)
			}
			if tc.writer.deadline.Before(before.Add(time.Second)) || tc.writer.jsonWrites != tc.wantJSON || tc.writer.rawWrites != tc.wantRaw {
				t.Fatalf("deadline or encoding path mismatch: %+v", tc.writer)
			}
		})
	}
}

func TestWebSocketOversizedRequestReleasesSubscriptions(t *testing.T) {
	broker := NewBroker(8, 8)
	server := httptest.NewServer(NewWebSocketHandler(broker))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var message serverMessage
	if err := conn.ReadJSON(&message); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(clientMessage{Op: "subscribe", Channel: "bars", Symbol: "NSE:NIFTY50", Timeframe: "1m"}); err != nil {
		t.Fatal(err)
	}
	if err := conn.ReadJSON(&message); err != nil || message.Op != "subscribed" {
		t.Fatalf("subscription failed: %+v %v", message, err)
	}
	// A masked FIN/text frame declaring an oversized payload is enough to
	// trigger the read limit. Do not send unread payload bytes: closing a
	// socket with unread bytes may produce a TCP reset instead of a close frame.
	header := make([]byte, 14)
	header[0], header[1] = 0x81, 0xff
	binary.BigEndian.PutUint64(header[2:10], uint64(streamReadLimit+1))
	if n, err := conn.UnderlyingConn().Write(header); err != nil || n != len(header) {
		t.Fatalf("write oversized frame header: %d %v", n, err)
	}
	if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseMessageTooBig) {
		t.Fatalf("oversized message did not trigger read limit: %v", err)
	}
	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		stats := broker.Stats()
		if stats.WebSocketConnections == 0 && stats.Subscribers == 0 {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("closed socket leaked demand: %+v", stats)
		case <-ticker.C:
		}
	}
}
