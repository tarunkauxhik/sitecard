# ADR 0001: Redis Streams for tasks and results (v1)

Status: accepted

## Context
Scans fan out to workers and fan back in. The VM is shared with other projects
(2 ARM cores, 11 GB RAM), so every extra service costs real memory.

## Decision
Use Redis Streams with consumer groups for task and result messages.
Code talks to a small bus interface (Publish, Consume), not to Redis directly.

## Why not Kafka
Kafka (or Redpanda) adds another 1 GB+ service. Redis Streams still gives
consumer groups, acknowledgements, redelivery of stuck tasks and a dead-letter
stream, which are the concepts this project is meant to teach.

## When to revisit
If we need long retention, replay of history, or many partitions, write a Kafka
adapter for the same bus interface.
