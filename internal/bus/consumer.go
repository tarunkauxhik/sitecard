package bus

import (
	"context"
	"errors"
)

// ErrPoison marks a message that should go straight to the dead-letter topic.
var ErrPoison = errors.New("poison message")

// Message is a read-only record delivered to a consumer handler.
type Message struct {
	Key   string
	Value []byte
}

// Consumer commits a message after the handler succeeds or dead-lettering succeeds.
type Consumer interface {
	Consume(ctx context.Context, topic, group string, handler func(context.Context, Message) error) error
}
