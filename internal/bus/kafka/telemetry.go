package kafka

import (
	"github.com/tarunkauxhik/sitecard/internal/telemetry"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// headerCarrier lets the W3C propagator read and write Kafka record headers.
type headerCarrier []kgo.RecordHeader

func (h *headerCarrier) Get(key string) string {
	for _, header := range *h {
		if header.Key == key {
			return string(header.Value)
		}
	}
	return ""
}

func (h *headerCarrier) Set(key, value string) {
	for i := range *h {
		if (*h)[i].Key == key {
			(*h)[i].Value = []byte(value)
			return
		}
	}
	*h = append(*h, kgo.RecordHeader{Key: key, Value: []byte(value)})
}

func (h *headerCarrier) Keys() []string {
	keys := make([]string, len(*h))
	for i, header := range *h {
		keys[i] = header.Key
	}
	return keys
}

var dlqMessages, _ = telemetry.Meter().Int64Counter("sitecard.dlq.messages",
	metric.WithDescription("Messages written to a dead-letter topic"))

func topicAttr(topic string) attribute.KeyValue {
	return attribute.String("messaging.destination.name", topic)
}
