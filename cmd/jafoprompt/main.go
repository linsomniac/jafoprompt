package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/linsomniac/jafoprompt/internal/gitstatus"
	"github.com/linsomniac/jafoprompt/internal/prompt"
	"github.com/linsomniac/jafoprompt/internal/protocol"
)

const version = "0.1.0"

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
	case "daemon":
		return runDaemon(args[1:])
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
	fmt.Fprintln(w, "usage: jafoprompt <serve|daemon|version>")
}

func runtimePaths() (socket, lock, cache string, err error) {
	runtimeBase := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeBase == "" {
		runtimeBase, err = os.UserCacheDir()
		if err != nil {
			return "", "", "", err
		}
		runtimeBase = filepath.Join(runtimeBase, "jafoprompt", "run")
	} else {
		runtimeBase = filepath.Join(runtimeBase, "jafoprompt")
	}
	if err := os.MkdirAll(runtimeBase, 0o700); err != nil {
		return "", "", "", err
	}
	_ = os.Chmod(runtimeBase, 0o700)
	cacheBase, err := os.UserCacheDir()
	if err != nil {
		return "", "", "", err
	}
	return filepath.Join(runtimeBase, "git.sock"), filepath.Join(runtimeBase, "daemon.lock"),
		filepath.Join(cacheBase, "jafoprompt", "git-status.json"), nil
}

func runDaemon(args []string) error {
	flags := flag.NewFlagSet("daemon", flag.ContinueOnError)
	hardTimeout := flags.Duration("git-hard-timeout", 30*time.Second, "kill a Git check after this long")
	if err := flags.Parse(args); err != nil {
		return err
	}
	socketPath, lockPath, cachePath, err := runtimePaths()
	if err != nil {
		return err
	}
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lockFile.Close()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil // the per-user daemon already owns the worker slot
	}
	defer syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN) //nolint:errcheck

	if conn, dialErr := net.DialTimeout("unix", socketPath, 20*time.Millisecond); dialErr == nil {
		_ = conn.Close()
		return nil
	}
	_ = os.Remove(socketPath)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return err
	}
	defer listener.Close()
	defer os.Remove(socketPath)
	if err := os.Chmod(socketPath, 0o600); err != nil {
		return err
	}

	manager := gitstatus.NewManager(cachePath, *hardTimeout, nil)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		_ = listener.Close()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go handleDaemonClient(conn, manager)
	}
}

type lockedEncoder struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func (e *lockedEncoder) encode(v any) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.enc.Encode(v)
}

func handleDaemonClient(conn net.Conn, manager *gitstatus.Manager) {
	defer conn.Close()
	updates, unsubscribe := manager.Subscribe()
	defer unsubscribe()
	clientDone := make(chan struct{})
	defer close(clientDone)
	encoder := &lockedEncoder{enc: json.NewEncoder(conn)}

	var watchMu sync.RWMutex
	var watchedRepo string
	var generation uint64
	go func() {
		for {
			var update gitstatus.Update
			select {
			case update = <-updates:
			case <-clientDone:
				return
			}
			watchMu.RLock()
			matches := update.Repo == watchedRepo
			gen := generation
			watchMu.RUnlock()
			if matches {
				state := update.Status
				_ = encoder.encode(protocol.GitResponse{Type: "git", Generation: gen, Repo: update.Repo, Status: &state})
			}
		}
	}()

	decoder := json.NewDecoder(conn)
	for {
		var request protocol.GitRequest
		if err := decoder.Decode(&request); err != nil {
			return
		}
		if request.Type != "watch" {
			continue
		}
		repo, cached, hasCache, job := manager.Request(request.CWD)
		watchMu.Lock()
		watchedRepo, generation = repo, request.Generation
		watchMu.Unlock()

		fresh := false
		if job != nil {
			timer := time.NewTimer(250 * time.Millisecond)
			select {
			case <-job.Done():
				fresh = job.Success()
			case <-timer.C:
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		if repo != "" {
			cached, hasCache = manager.Cached(repo)
		}
		var state *gitstatus.Status
		if hasCache {
			copy := cached
			state = &copy
		}
		if err := encoder.encode(protocol.GitResponse{
			Type: "git", Generation: request.Generation, Repo: repo, Status: state,
			Stale: !fresh && repo != "", Initial: true,
		}); err != nil {
			return
		}
	}
}

func ensureDaemon() (net.Conn, error) {
	socketPath, _, _, err := runtimePaths()
	if err != nil {
		return nil, err
	}
	if conn, err := net.DialTimeout("unix", socketPath, 50*time.Millisecond); err == nil {
		return conn, nil
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(executable, "daemon")
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	_ = cmd.Process.Release()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if conn, err := net.DialTimeout("unix", socketPath, 50*time.Millisecond); err == nil {
			return conn, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil, errors.New("Git status daemon did not start")
}

type gitConnection struct {
	conn      net.Conn
	encoder   *json.Encoder
	responses chan protocol.GitResponse
}

func connectGit() (*gitConnection, error) {
	conn, err := ensureDaemon()
	if err != nil {
		return nil, err
	}
	g := &gitConnection{conn: conn, encoder: json.NewEncoder(conn), responses: make(chan protocol.GitResponse, 16)}
	go func() {
		defer close(g.responses)
		decoder := json.NewDecoder(conn)
		for {
			var response protocol.GitResponse
			if err := decoder.Decode(&response); err != nil {
				return
			}
			g.responses <- response
		}
	}()
	return g, nil
}

func runServe() error {
	requests := make(chan protocol.ShellRequest)
	decodeErr := make(chan error, 1)
	go func() {
		decoder := json.NewDecoder(os.Stdin)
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

	git, _ := connectGit()
	defer func() {
		if git != nil {
			_ = git.conn.Close()
		}
	}()
	renderer := prompt.NewRenderer()
	base := prompt.DefaultContext()
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	var current *protocol.ShellRequest
	var currentGit *gitstatus.Status
	lastPrimary, lastRight, lastTransient := "", "", ""
	emit := func(force bool) error {
		if current == nil {
			return nil
		}
		ctx := base
		ctx.CWD = current.CWD
		ctx.Status = current.Status
		ctx.DurationMS = current.DurationMS
		ctx.Git = currentGit
		primary := renderer.Primary(ctx)
		right := renderer.Right(ctx)
		transient := renderer.Transient(ctx)
		if force || right != lastRight {
			writeRecord(out, current.ID, protocol.RecordRight, right)
		}
		if force || primary != lastPrimary {
			writeRecord(out, current.ID, protocol.RecordPrimary, primary)
		}
		if force || transient != lastTransient {
			writeRecord(out, current.ID, protocol.RecordTransient, transient)
		}
		lastPrimary, lastRight, lastTransient = primary, right, transient
		return out.Flush()
	}

	for {
		var gitResponses <-chan protocol.GitResponse
		if git != nil {
			gitResponses = git.responses
		}
		select {
		case request, ok := <-requests:
			if !ok {
				err := <-decodeErr
				if errors.Is(err, io.EOF) {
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
			currentGit = nil
			if git == nil {
				git, _ = connectGit()
			}
			if git != nil {
				if err := git.encoder.Encode(protocol.GitRequest{Type: "watch", Generation: request.ID, CWD: request.CWD}); err != nil {
					_ = git.conn.Close()
					git = nil
				}
			}
			gotInitial := false
			if git != nil {
				timer := time.NewTimer(300 * time.Millisecond)
				for !gotInitial {
					select {
					case response, ok := <-git.responses:
						if !ok {
							_ = git.conn.Close()
							git = nil
							gotInitial = true
							break
						}
						if response.Generation == request.ID {
							currentGit = response.Status
							gotInitial = true
						}
					case <-timer.C:
						gotInitial = true
					}
				}
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			}
			if err := emit(true); err != nil {
				return err
			}
		case response, ok := <-gitResponses:
			if !ok {
				_ = git.conn.Close()
				git = nil
				continue
			}
			if current != nil && response.Generation == current.ID {
				currentGit = response.Status
				if err := emit(false); err != nil {
					return err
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
