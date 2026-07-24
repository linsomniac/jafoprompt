package gitstatus

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Status is the deliberately compact Git state displayed by the prompt.
type Status struct {
	Branch  string    `json:"branch"`
	Dirty   bool      `json:"dirty"`
	Ahead   int       `json:"ahead"`
	Behind  int       `json:"behind"`
	Updated time.Time `json:"updated,omitempty"`
}

// DiscoverRepo finds a worktree without invoking Git, so merely deciding that
// a directory is not a repository can never stall the prompt.
func DiscoverRepo(cwd string) (string, bool) {
	if cwd == "" {
		return "", false
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", false
	}
	for {
		if info, err := os.Stat(filepath.Join(abs, ".git")); err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			return abs, true
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", false
		}
		abs = parent
	}
}

// Run asks one Git subprocess for branch, dirty, and upstream divergence. The
// caller owns the context deadline. Killing the process group also cleans up a
// helper Git may have started.
func Run(ctx context.Context, repo string) (Status, error) {
	cmd := exec.CommandContext(ctx, "git", "-c", "core.quotepath=false", "-C", repo,
		"status", "--porcelain=v2", "--branch", "--untracked-files=normal")
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, os.ErrProcessDone) {
			return nil
		}
		return err
	}
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return Status{}, err
	}
	status, err := ParsePorcelainV2(out)
	if err != nil {
		return Status{}, err
	}
	status.Updated = time.Now()
	return status, nil
}

func ParsePorcelainV2(output []byte) (Status, error) {
	var s Status
	var oid string
	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "# branch.oid "):
			oid = strings.TrimPrefix(line, "# branch.oid ")
		case strings.HasPrefix(line, "# branch.head "):
			s.Branch = strings.TrimPrefix(line, "# branch.head ")
		case strings.HasPrefix(line, "# branch.ab "):
			fields := strings.Fields(strings.TrimPrefix(line, "# branch.ab "))
			for _, field := range fields {
				if strings.HasPrefix(field, "+") {
					s.Ahead, _ = strconv.Atoi(strings.TrimPrefix(field, "+"))
				} else if strings.HasPrefix(field, "-") {
					s.Behind, _ = strconv.Atoi(strings.TrimPrefix(field, "-"))
				}
			}
		case strings.HasPrefix(line, "1 "), strings.HasPrefix(line, "2 "),
			strings.HasPrefix(line, "u "), strings.HasPrefix(line, "? "):
			s.Dirty = true
		}
	}
	if err := scanner.Err(); err != nil {
		return Status{}, err
	}
	if s.Branch == "(detached)" {
		if len(oid) > 7 {
			oid = oid[:7]
		}
		s.Branch = oid
	}
	if s.Branch == "" {
		return Status{}, errors.New("git status did not report a branch")
	}
	return s, nil
}
