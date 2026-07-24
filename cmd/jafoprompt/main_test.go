package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/linsomniac/jafoprompt/internal/gitstatus"
	"github.com/linsomniac/jafoprompt/internal/protocol"
)

func TestLazyWorkerReturnsCacheAt250msThenFreshStatusAndDone(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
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

	server, client := net.Pipe()
	errCh := make(chan error, 1)
	go func() { errCh <- serve(server, server, 2*time.Second, runner) }()
	defer client.Close()
	if err := client.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	request := protocol.ShellRequest{
		Command: "render", ID: 7, CWD: repo,
		GitCache: encodeGitCache(repo, gitstatus.Status{Branch: "cached", Dirty: true}),
	}
	started := time.Now()
	if err := json.NewEncoder(client).Encode(request); err != nil {
		t.Fatal(err)
	}

	reader := bufio.NewReader(client)
	var firstPrimary string
	for firstPrimary == "" {
		_, kind, payload := readRecord(t, reader)
		if kind == protocol.RecordPrimary {
			firstPrimary = payload
		}
	}
	elapsed := time.Since(started)
	if elapsed < 225*time.Millisecond || elapsed > 325*time.Millisecond {
		t.Fatalf("cached prompt arrived after %v, want approximately 250ms", elapsed)
	}
	if !strings.Contains(firstPrimary, "cached") || !strings.Contains(firstPrimary, "●") {
		t.Fatalf("first prompt did not use cached Git state: %q", firstPrimary)
	}

	var freshPrimary, freshToken string
	for {
		_, kind, payload := readRecord(t, reader)
		switch kind {
		case protocol.RecordCache:
			freshToken = payload
		case protocol.RecordPrimary:
			freshPrimary = payload
		case protocol.RecordDone:
			if !strings.Contains(freshPrimary, "fresh") || !strings.Contains(freshPrimary, "⇡2") {
				t.Fatalf("async prompt did not contain fresh Git state: %q", freshPrimary)
			}
			cached, ok := decodeGitCache(freshToken, repo)
			if !ok || cached.Branch != "fresh" || cached.Ahead != 2 {
				t.Fatalf("unexpected cache token: %+v, ok=%v", cached, ok)
			}
			_ = client.Close()
			select {
			case err := <-errCh:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("worker did not exit after its pipes closed")
			}
			return
		}
	}
}

func TestLazyWorkerFinishesImmediatelyForFastGit(t *testing.T) {
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := func(context.Context, string) (gitstatus.Status, error) {
		return gitstatus.Status{Branch: "main"}, nil
	}
	server, client := net.Pipe()
	errCh := make(chan error, 1)
	go func() { errCh <- serve(server, server, time.Second, runner) }()
	if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := json.NewEncoder(client).Encode(protocol.ShellRequest{Command: "render", ID: 1, CWD: repo}); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(client)
	for {
		_, kind, _ := readRecord(t, reader)
		if kind == protocol.RecordDone {
			break
		}
	}
	if elapsed := time.Since(started); elapsed >= gitWaitLimit {
		t.Fatalf("fast worker took %v", elapsed)
	}
	_ = client.Close()
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}

func readRecord(t *testing.T, reader *bufio.Reader) (uint64, byte, string) {
	t.Helper()
	record, err := reader.ReadBytes(0)
	if err != nil {
		t.Fatal(err)
	}
	record = bytes.TrimSuffix(record, []byte{0})
	separator := bytes.IndexByte(record, protocol.RecordSeparator)
	if separator < 1 || separator+1 >= len(record) {
		t.Fatalf("invalid record %q", record)
	}
	var id uint64
	if _, err := fmt.Sscanf(string(record[:separator]), "%d", &id); err != nil {
		t.Fatal(err)
	}
	return id, record[separator+1], string(record[separator+2:])
}
