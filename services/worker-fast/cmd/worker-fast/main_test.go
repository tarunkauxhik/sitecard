package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCheckHeartbeat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker-fast.heartbeat")
	now := time.Now()
	if err := checkHeartbeat(path, now); err == nil {
		t.Fatal("missing heartbeat file passed")
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkHeartbeat(path, now); err != nil {
		t.Fatalf("fresh heartbeat failed: %v", err)
	}
	if err := checkHeartbeat(path, now.Add(3*heartbeatEvery+time.Second)); err == nil {
		t.Fatal("stale heartbeat passed")
	}
}
