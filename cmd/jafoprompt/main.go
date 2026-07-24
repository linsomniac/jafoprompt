package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/linsomniac/jafoprompt/internal/gitstatus"
	"github.com/linsomniac/jafoprompt/internal/prompt"
	"github.com/linsomniac/jafoprompt/internal/protocol"
)

const (
	version        = "0.2.0"
	gitWaitLimit   = 250 * time.Millisecond
	gitHardTimeout = 30 * time.Second
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "jafoprompt:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return usageError()
	}
	switch args[0] {
	case "serve":
		return runServe()
	case "version", "--version", "-v":
		fmt.Println("jafoprompt", version)
		return nil
	case "help", "--help", "-h":
		printUsage(os.Stdout)
		return nil
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func usageError() error {
	printUsage(os.Stderr)
	return errors.New("a command is required")
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: jafoprompt <serve|version>")
}

func runServe() error {
	return serve(os.Stdin, os.Stdout, gitHardTimeout, nil)
}

type gitCache struct {
	Repo   string           `json:"repo"`
	Status gitstatus.Status `json:"status"`
}

func encodeGitCache(repo string, status gitstatus.Status) string {
	data, err := json.Marshal(gitCache{Repo: repo, Status: status})
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

func decodeGitCache(token, repo string) (*gitstatus.Status, bool) {
	if token == "" || repo == "" {
		return nil, false
	}
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, false
	}
	var cached gitCache
	if err := json.Unmarshal(data, &cached); err != nil || cached.Repo != repo {
		return nil, false
	}
	return &cached.Status, true
}

// serve is one lazy per-shell worker. A quick Git check returns a prompt and a
// done record immediately; a slow check returns the shell-provided cache at
// 250 ms, remains alive just long enough to publish the result, then reports
// done. Until the shell closes the pipes, a raced next prompt can reuse it.
func serve(in io.Reader, output io.Writer, hardLimit time.Duration, runner gitstatus.Runner) error {
	requests := make(chan protocol.ShellRequest)
	decodeErr := make(chan error, 1)
	go func() {
		decoder := json.NewDecoder(in)
		for {
			var request protocol.ShellRequest
			if err := decoder.Decode(&request); err != nil {
				decodeErr <- err
				close(requests)
				return
			}
			requests <- request
		}
	}()

	manager := gitstatus.NewManager(hardLimit, runner)
	defer manager.Close()
	updates, unsubscribe := manager.Subscribe()
	defer unsubscribe()
	renderer := prompt.NewRenderer()
	base := prompt.DefaultContext()
	out := bufio.NewWriter(output)
	defer out.Flush()

	var current *protocol.ShellRequest
	var currentRepo string
	var currentGit *gitstatus.Status
	var doneSent bool

	emit := func(done bool) error {
		if current == nil {
			return nil
		}
		ctx := base
		ctx.CWD = current.CWD
		ctx.Status = current.Status
		ctx.DurationMS = current.DurationMS
		ctx.Git = currentGit
		if currentGit != nil && currentRepo != "" {
			writeRecord(out, current.ID, protocol.RecordCache, encodeGitCache(currentRepo, *currentGit))
		}
		writeRecord(out, current.ID, protocol.RecordRight, renderer.Right(ctx))
		writeRecord(out, current.ID, protocol.RecordTransient, renderer.Transient(ctx))
		writeRecord(out, current.ID, protocol.RecordPrimary, renderer.Primary(ctx))
		if done {
			writeRecord(out, current.ID, protocol.RecordDone, "")
			doneSent = true
		}
		return out.Flush()
	}

	for {
		select {
		case request, ok := <-requests:
			if !ok {
				err := <-decodeErr
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, net.ErrClosed) {
					return nil
				}
				return err
			}
			if request.Command == "quit" {
				return nil
			}
			if request.Command != "render" {
				continue
			}

			current = &request
			doneSent = false
			repo, cached, hasCache, job, started := manager.Request(request.CWD)
			currentRepo = repo
			currentGit = nil
			if hasCache {
				copy := cached
				currentGit = &copy
			} else if cachedFromShell, ok := decodeGitCache(request.GitCache, repo); ok {
				currentGit = cachedFromShell
			}

			if started {
				timer := time.NewTimer(gitWaitLimit)
				select {
				case <-job.Done():
				case <-timer.C:
				}
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				// Recheck regardless of which side won the select; completion and
				// the 250 ms timer can become ready almost simultaneously.
				if fresh, ok := manager.Cached(repo); ok {
					copy := fresh
					currentGit = &copy
				}
			}
			if err := emit(manager.Idle()); err != nil {
				return err
			}

		case update := <-updates:
			if current == nil {
				continue
			}
			if doneSent && manager.Idle() {
				// The foreground wait already observed and rendered this
				// completion; discard its subsequently queued notification.
				continue
			}
			if update.Repo == currentRepo {
				if update.Success {
					copy := update.Status
					currentGit = &copy
				}
				if err := emit(manager.Idle()); err != nil {
					return err
				}
			} else if manager.Idle() {
				// The user left the slow repository while its check was running.
				// A coalesced current-repository check may already have finished
				// before this older notification was consumed; render its cache
				// before retiring rather than dropping that newer result.
				if fresh, ok := manager.Cached(currentRepo); ok && currentRepo != "" {
					copy := fresh
					currentGit = &copy
					if err := emit(true); err != nil {
						return err
					}
				} else {
					writeRecord(out, current.ID, protocol.RecordDone, "")
					doneSent = true
					if err := out.Flush(); err != nil {
						return err
					}
				}
			}
		}
	}
}

func writeRecord(w *bufio.Writer, id uint64, kind byte, value string) {
	w.WriteString(strconv.FormatUint(id, 10))
	w.WriteByte(protocol.RecordSeparator)
	w.WriteByte(kind)
	w.WriteString(strings.ReplaceAll(value, "\x00", "?"))
	w.WriteByte(0)
}
