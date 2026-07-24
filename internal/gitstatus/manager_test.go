package gitstatus

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestManagerRunsOnlyOneGitCheck(t *testing.T) {
	root := t.TempDir()
	repoA := filepath.Join(root, "a")
	repoB := filepath.Join(root, "b")
	for _, repo := range []string{repoA, repoB} {
		if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	running, maximum, calls := 0, 0, 0
	release := make(chan struct{})
	runner := func(ctx context.Context, repo string) (Status, error) {
		mu.Lock()
		running++
		calls++
		if running > maximum {
			maximum = running
		}
		mu.Unlock()
		select {
		case <-release:
		case <-ctx.Done():
			return Status{}, ctx.Err()
		}
		mu.Lock()
		running--
		mu.Unlock()
		return Status{Branch: filepath.Base(repo)}, nil
	}

	m := NewManager("", time.Second, runner)
	_, _, _, first := m.Request(repoA)
	_, _, _, second := m.Request(repoB)
	if first == nil || second != nil {
		t.Fatalf("unexpected jobs: first=%v second=%v", first, second)
	}
	release <- struct{}{}
	<-first.Done()

	deadline := time.Now().Add(time.Second)
	for {
		mu.Lock()
		gotCalls := calls
		gotMaximum := maximum
		mu.Unlock()
		if gotCalls == 2 {
			if gotMaximum != 1 {
				t.Fatalf("maximum concurrent checks = %d", gotMaximum)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queued check never started")
		}
		time.Sleep(time.Millisecond)
	}
	release <- struct{}{}
}
