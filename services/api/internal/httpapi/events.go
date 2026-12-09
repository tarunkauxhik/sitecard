package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const maxStreamsPerIP = 5

type subscribeProgress func(context.Context, string) (<-chan *redis.Message, func(), error)

type ScanStreams struct {
	subscribe      subscribeProgress
	stopping       <-chan struct{}
	maxDuration    time.Duration
	pollEvery      time.Duration
	heartbeatEvery time.Duration

	mu   sync.Mutex
	open map[netip.Addr]int
}

func NewScanStreams(subscribe subscribeProgress, stopping <-chan struct{}) *ScanStreams {
	return &ScanStreams{
		subscribe: subscribe, stopping: stopping,
		maxDuration: 55 * time.Second, pollEvery: 5 * time.Second, heartbeatEvery: 15 * time.Second,
		open: make(map[netip.Addr]int),
	}
}

func (s *ScanStreams) acquire(ip netip.Addr) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open[ip] >= maxStreamsPerIP {
		return false
	}
	s.open[ip]++
	return true
}

func (s *ScanStreams) release(ip netip.Addr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open[ip] == 1 {
		delete(s.open, ip)
		return
	}
	s.open[ip]--
}

func (s *ScanStreams) serve(w http.ResponseWriter, r *http.Request, scans scanHandler, ip netip.Addr) {
	ctx, cancel := context.WithTimeout(r.Context(), s.maxDuration)
	defer cancel()
	r = r.WithContext(ctx)
	if _, ok := scans.lookupScan(w, r); !ok {
		return
	}
	ip = ip.Unmap()
	if !s.acquire(ip) {
		w.Header().Set("Cache-Control", "no-store")
		writeScanError(w, http.StatusTooManyRequests, "too_many_streams", "Too many open scan streams.")
		return
	}
	defer s.release(ip)

	id := r.PathValue("id")
	var messages <-chan *redis.Message
	if s.subscribe != nil {
		var unsubscribe func()
		var err error
		messages, unsubscribe, err = s.subscribe(ctx, id)
		if unsubscribe != nil {
			defer unsubscribe()
		}
		if err != nil && ctx.Err() == nil {
			scans.logger.WarnContext(ctx, "subscribe to scan progress failed", "scan_id", id)
		}
	}
	// This second read covers changes committed between the existence check and subscription.
	scan, ok := scans.lookupScan(w, r)
	if !ok {
		return
	}
	snapshot, err := json.Marshal(scanJSON(scan))
	if err != nil {
		scans.unavailable(w, "encode scan snapshot", id, err)
		return
	}

	controller := http.NewResponseController(w)
	deadline, _ := ctx.Deadline()
	// Replace the server's write timeout with the stream cap, including blocked writes.
	if err := controller.SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		scans.unavailable(w, "set scan stream deadline", id, err)
		return
	}
	defer func() { _ = controller.SetWriteDeadline(time.Time{}) }()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Cache-Control", "no-store")
	if err := writeEvent(w, controller, "snapshot", snapshot); err != nil || terminalStatus(scan.Status) && !scan.aiPending() {
		return
	}

	poll := time.NewTicker(s.pollEvery)
	defer poll.Stop()
	heartbeat := time.NewTicker(s.heartbeatEvery)
	defer heartbeat.Stop()
	last := snapshot
	for ctx.Err() == nil {
		published := false
		select {
		case <-ctx.Done():
			return
		case <-s.stopping:
			return
		case _, open := <-messages:
			if !open {
				messages = nil
				continue
			}
			published = true
		case <-poll.C:
		case <-heartbeat.C:
			if _, err := io.WriteString(w, ": heartbeat\n\n"); err != nil || controller.Flush() != nil {
				return
			}
			continue
		}
		scan, err := scans.readScan(ctx, id)
		if err != nil {
			if ctx.Err() == nil {
				scans.logger.ErrorContext(ctx, "refresh scan stream failed", "scan_id", id, "err", err)
			}
			continue
		}
		data, err := json.Marshal(scanJSON(scan))
		if err != nil {
			scans.logger.ErrorContext(ctx, "encode scan update failed", "scan_id", id, "err", err)
			continue
		}
		if published || !bytes.Equal(last, data) {
			if err := writeEvent(w, controller, "update", data); err != nil {
				return
			}
			last = data
		}
		if terminalStatus(scan.Status) && !scan.aiPending() {
			return
		}
	}
}

func terminalStatus(status string) bool {
	return status == "done" || status == "partial" || status == "failed"
}

func writeEvent(w http.ResponseWriter, controller *http.ResponseController, kind string, data []byte) error {
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data); err != nil {
		return err
	}
	return controller.Flush()
}
