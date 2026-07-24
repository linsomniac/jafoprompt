package gitstatus

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestManagerRunsOnlyOneGitCheckAndCoalescesPending(t *testing.T) {
	root := t.TempDir()
	repos := []string{filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "c")}
	for _, repo := range repos {
		if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	running, maximum := 0, 0
	var calls []string
	release := make(chan struct{})
	runner := func(ctx context.Context, repo string) (Status, error) {
		mu.Lock()
		running++
		calls = append(calls, filepath.Base(repo))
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

	m := NewManager(time.Second, runner)
	_, _, _, first, started := m.Request(repos[0])
	if first == nil || !started {
		t.Fatal("first request did not start a job")
	}
	_, _, _, second, _ := m.Request(repos[1])
	_, _, _, third, _ := m.Request(repos[2])
	if second != nil || third != nil {
		t.Fatal("a different repository started while one was active")
	}

	release <- struct{}{}
	<-first.Done()
	deadline := time.Now().Add(time.Second)
	for {
		mu.Lock()
		gotCalls := append([]string(nil), calls...)
		gotMaximum := maximum
		mu.Unlock()
		if len(gotCalls) == 2 {
			if gotMaximum != 1 {
				t.Fatalf("maximum concurrent checks = %d", gotMaximum)
			}
			if gotCalls[0] != "a" || gotCalls[1] != "c" {
				t.Fatalf("checks = %v, want [a c]", gotCalls)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("coalesced check never started; calls=%v", gotCalls)
		}
		time.Sleep(time.Millisecond)
	}
	release <- struct{}{}
	m.Close()
}

func TestManagerCloseCancelsActiveCheck(t *testing.T) {
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cancelled := make(chan struct{})
	runner := func(ctx context.Context, _ string) (Status, error) {
		<-ctx.Done()
		close(cancelled)
		return Status{}, ctx.Err()
	}
	m := NewManager(time.Minute, runner)
	m.Request(repo)
	m.Close()
	select {
	case <-cancelled:
	default:
		t.Fatal("active Git check was not cancelled")
	}
}
