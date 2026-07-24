package prompt

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/linsomniac/jafoprompt/internal/gitstatus"
)

const (
	colorDarkSlate = "#2E3440"
	colorPath      = "#3B4252"
	colorPathText  = "#ECEFF4"
	colorCyan      = "#88C0D0"
	colorRed       = "#BF616A"
	colorGreen     = "#A3BE8C"
	colorAmber     = "#D08770"
	colorDuration  = "#D0BC8E"
	colorSession   = "#81A1C1"

	leftCap  = "\ue0b6"
	rightCap = "\ue0b4"
	branch   = "\ue0a0"
	prompt   = "\u276f"
	dirty    = "\u25cf"
	ahead    = "\u21e1"
	behind   = "\u21e3"
	failure  = "\u2718"
)

// Context is everything that can affect one prompt cycle. Git may be nil when
// the working directory is not in a repository or no result is cached yet.
type Context struct {
	CWD        string
	Home       string
	User       string
	Host       string
	Status     int
	DurationMS int64
	IsRoot     bool
	Git        *gitstatus.Status
}

// Renderer contains the intentionally small set of fixed presentation rules.
type Renderer struct {
	PathMaxWidth   int
	BranchMaxRunes int
}

func NewRenderer() Renderer {
	return Renderer{PathMaxWidth: 40, BranchMaxRunes: 25}
}

func DefaultContext() Context {
	home, _ := os.UserHomeDir()
	name := os.Getenv("USER")
	if current, err := user.Current(); err == nil && current.Username != "" {
		name = current.Username
	}
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(host, ".")
	return Context{
		Home:       home,
		User:       name,
		Host:       host,
		DurationMS: -1,
		IsRoot:     os.Geteuid() == 0,
	}
}

func (r Renderer) Primary(c Context) string {
	path := pill(colorPath, colorPathText, " "+escapePrompt(ShortenPath(c.CWD, c.Home, r.PathMaxWidth))+" ")
	return path + "\n" + r.commandLine(c)
}

func (r Renderer) Transient(c Context) string {
	return r.commandLine(c)
}

func (r Renderer) Right(c Context) string {
	var b strings.Builder
	if c.Status != 0 {
		fmt.Fprintf(&b, " %%F{%s}%s %s%%f", colorRed, failure, escapePrompt(exitLabel(c.Status)))
	}
	if c.User != "" || c.Host != "" {
		fmt.Fprintf(&b, " %%F{%s}%s@%s%%f", colorSession, escapePrompt(c.User), escapePrompt(c.Host))
	}
	return b.String()
}

func (r Renderer) commandLine(c Context) string {
	var b strings.Builder
	if c.Git != nil && c.Git.Branch != "" {
		bg := colorAmber
		if c.Git.Branch == "main" || c.Git.Branch == "master" {
			bg = colorGreen
		}
		branchName := truncateRunes(c.Git.Branch, r.BranchMaxRunes)
		text := " " + branch + " " + escapePrompt(branchName)
		if c.Git.Dirty {
			text += " " + dirty
		}
		if c.Git.Ahead > 0 {
			text += fmt.Sprintf(" %s%d", ahead, c.Git.Ahead)
		}
		if c.Git.Behind > 0 {
			text += fmt.Sprintf(" %s%d", behind, c.Git.Behind)
		}
		b.WriteString(pill(bg, colorDarkSlate, text+" "))
		b.WriteByte(' ')
	}
	if c.DurationMS > 5000 {
		fmt.Fprintf(&b, "%%F{%s}%s%%f ", colorDuration, humanDuration(c.DurationMS))
	}
	inputColor := colorCyan
	if c.IsRoot || c.Status != 0 {
		inputColor = colorRed
	}
	input := prompt
	if c.IsRoot {
		input = "#"
	}
	b.WriteString(pill(inputColor, colorDarkSlate, " "+input+" "))
	b.WriteByte(' ')
	return b.String()
}

func pill(background, foreground, text string) string {
	return "%F{" + background + "}" + leftCap + "%f" +
		"%K{" + background + "}%F{" + foreground + "}" + text + "%f%k" +
		"%F{" + background + "}" + rightCap + "%f"
}

func humanDuration(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	return d.Round(time.Second).String()
}

func exitLabel(code int) string {
	switch code {
	case 130:
		return "SIGINT(2)"
	case 131:
		return "SIGQUIT(3)"
	case 134:
		return "SIGABRT(6)"
	case 137:
		return "SIGKILL(9)"
	case 139:
		return "SIGSEGV(11)"
	case 141:
		return "SIGPIPE(13)"
	case 143:
		return "SIGTERM(15)"
	default:
		return fmt.Sprintf("%d", code)
	}
}

func escapePrompt(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '%':
			b.WriteString("%%")
		case r == '\t' || unicode.IsControl(r):
			b.WriteRune('?')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ShortenPath follows the useful part of powerlevel's path behavior: use ~ for
// home, then abbreviate parent components only as much as needed. If even that
// cannot fit, preserve the leaf and truncate from the left.
func ShortenPath(path, home string, maxWidth int) string {
	if path == "" {
		return "?"
	}
	path = filepath.Clean(path)
	display := path
	if home != "" {
		home = filepath.Clean(home)
		if path == home {
			display = "~"
		} else if strings.HasPrefix(path, home+string(filepath.Separator)) {
			display = "~" + strings.TrimPrefix(path, home)
		}
	}
	if runeLen(display) <= maxWidth || maxWidth <= 0 {
		return display
	}

	prefix := ""
	body := display
	switch {
	case strings.HasPrefix(display, "~/"):
		prefix, body = "~/", strings.TrimPrefix(display, "~/")
	case strings.HasPrefix(display, "/"):
		prefix, body = "/", strings.TrimPrefix(display, "/")
	}
	parts := strings.Split(body, "/")
	for i := 0; i < len(parts)-1 && runeLen(prefix+strings.Join(parts, "/")) > maxWidth; i++ {
		parts[i] = abbreviate(parts[i])
	}
	short := prefix + strings.Join(parts, "/")
	if runeLen(short) <= maxWidth {
		return short
	}

	leaf := parts[len(parts)-1]
	if maxWidth <= 1 {
		return "…"
	}
	want := maxWidth - 2 // ellipsis plus slash
	if want < 1 {
		want = 1
	}
	return "…/" + rightRunes(leaf, want)
}

func abbreviate(s string) string {
	if s == "" {
		return s
	}
	runes := []rune(s)
	if runes[0] == '.' && len(runes) > 1 {
		return string(runes[:2])
	}
	return string(runes[0])
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string([]rune(s)[:max-1]) + "…"
}

func rightRunes(s string, count int) string {
	r := []rune(s)
	if len(r) <= count {
		return s
	}
	return string(r[len(r)-count:])
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }
