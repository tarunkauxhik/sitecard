# ADR 0001: Apache Kafka for task and result events

Status: accepted (replaces the earlier "Redis Streams" draft)

## Context
Each scan fans out to workers and fans back in to the aggregator. We need consumer groups,
at-least-once delivery, ordering per scan, and replay. The VM is shared (2 ARM cores, ~9 GB free).
Kafka is also the industry-standard tool for this, which matters for a portfolio project.

## Decision
- Apache Kafka 4, official `apache/kafka` image, single broker in KRaft mode (no ZooKeeper).
- Heap capped at 512 MB, container limit 1 GB, retention 24 h (7 days for DLQs).
- Topics keyed by scan_id; 3 partitions; explicit topic creation.
- Go: franz-go client. TypeScript: @confluentinc/kafka-javascript (prebuilt for Linux arm64 and Windows x64).
- Services use a small bus interface (Publish, Consume); only the adapter imports the Kafka client.
- Redis stays for cache, rate limits, in-flight locks and SSE pub/sub.

## Consequences
- At-least-once: consumers commit offsets after saving work; all consumers are idempotent.
- Poison messages: retry in-process 3 times, then send to <topic>.dlq and commit.
- One more service (~1 GB). Acceptable on this VM; per-container limits protect other projects.
- No high availability (one broker, replication factor 1). Production would use 3 brokers,
  replication factor 3 and min.insync.replicas=2.

## Alternatives rejected
- Redis Streams: lighter, but weaker replay/partitioning story and less relevant to industry practice.
- Redpanda: Kafka-compatible and lighter, but we prefer Apache Kafka itself for clarity.
