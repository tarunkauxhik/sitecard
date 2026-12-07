package bus

import "context"

// Publisher returns success only after the broker acknowledges the message.
type Publisher interface {
	Publish(ctx context.Context, topic, key string, value []byte) error
}
