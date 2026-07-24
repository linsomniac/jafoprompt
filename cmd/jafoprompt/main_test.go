package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/linsomniac/jafoprompt/internal/gitstatus"
	"github.com/linsomniac/jafoprompt/internal/protocol"
)

func TestDaemonReturnsCacheAt250msThenPublishesFreshStatus(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(t.TempDir(), "cache.json")
	cache, err := json.Marshal(map[string]gitstatus.Status{
		repo: {Branch: "cached", Dirty: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, cache, 0o600); err != nil {
		t.Fatal(err)
	}

	runner := func(ctx context.Context, _ string) (gitstatus.Status, error) {
		select {
		case <-time.After(350 * time.Millisecond):
			return gitstatus.Status{Branch: "fresh", Ahead: 2}, nil
		case <-ctx.Done():
			return gitstatus.Status{}, ctx.Err()
		}
	}
	manager := gitstatus.NewManager(cachePath, 2*time.Second, runner)
	server, client := net.Pipe()
	defer client.Close()
	go handleDaemonClient(server, manager)

	encoder := json.NewEncoder(client)
	decoder := json.NewDecoder(client)
	started := time.Now()
	if err := encoder.Encode(protocol.GitRequest{Type: "watch", Generation: 7, CWD: repo}); err != nil {
		t.Fatal(err)
	}
	var first protocol.GitResponse
	if err := decoder.Decode(&first); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(started)
	if elapsed < 225*time.Millisecond || elapsed > 325*time.Millisecond {
		t.Fatalf("cached response arrived after %v, want approximately 250ms", elapsed)
	}
	if !first.Initial || !first.Stale || first.Status == nil || first.Status.Branch != "cached" {
		t.Fatalf("unexpected cached response: %+v", first)
	}

	var update protocol.GitResponse
	if err := decoder.Decode(&update); err != nil {
		t.Fatal(err)
	}
	if update.Initial || update.Stale || update.Status == nil || update.Status.Branch != "fresh" || update.Status.Ahead != 2 {
		t.Fatalf("unexpected async update: %+v", update)
	}
}
