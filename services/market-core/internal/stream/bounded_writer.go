package stream

import (
	"time"

	"github.com/gorilla/websocket"
)

// Stream writes are serialized by the connection handler. A failed write
// permanently invalidates the websocket; closing it also wakes ReadJSON so
// the handler cancels all broker subscriptions and releases provider demand.
type streamMessageWriter interface {
	SetWriteDeadline(time.Time) error
	WriteMessage(int, []byte) error
	WriteJSON(any) error
	Close() error
}

func writeBoundedStreamMessage(connection streamMessageWriter, message serverMessage, timeout time.Duration) error {
	err := connection.SetWriteDeadline(time.Now().Add(timeout))
	if err == nil {
		if message.encoded != nil && message.encoded.data != nil {
			err = connection.WriteMessage(websocket.TextMessage, message.encoded.data)
		} else {
			err = connection.WriteJSON(message)
		}
	}
	if err != nil {
		_ = connection.Close()
	}
	return err
}
