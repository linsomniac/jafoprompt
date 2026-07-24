package prompt

import (
	"strings"
	"testing"

	"github.com/linsomniac/jafoprompt/internal/gitstatus"
)

func TestShortenPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		home string
		max  int
		want string
	}{
		{"home", "/home/sean", "/home/sean", 40, "~"},
		{"home child", "/home/sean/aix/jafoprompt", "/home/sean", 40, "~/aix/jafoprompt"},
		{"abbreviate only enough", "/one/two/three/four", "", 15, "/o/t/three/four"},
		{"dot directory", "/home/sean/.config/really-long/leaf", "/home/sean", 18, "~/.c/r/leaf"},
		{"truncate leaf", "/one/two/abcdefghijklmnopqrstuvwxyz", "", 10, "…/stuvwxyz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ShortenPath(tt.path, tt.home, tt.max); got != tt.want {
				t.Fatalf("ShortenPath() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRenderCommandLine(t *testing.T) {
	r := NewRenderer()
	c := Context{
		CWD:        "/home/sean/aix/jafoprompt",
		Home:       "/home/sean",
		User:       "sean",
		Host:       "seansxps15",
		Status:     1,
		DurationMS: 306001,
		Git: &gitstatus.Status{
			Branch: "topic",
			Dirty:  true,
			Ahead:  2,
			Behind: 3,
		},
	}
	transient := r.Transient(c)
	for _, want := range []string{"\ue0a0 topic", "\u25cf", "\u21e12", "\u21e33", "5m6s", "#BF616A"} {
		if !strings.Contains(transient, want) {
			t.Errorf("transient prompt does not contain %q: %q", want, transient)
		}
	}
	if got := r.Right(c); !strings.Contains(got, "\u2718 1") || !strings.Contains(got, "sean@seansxps15") {
		t.Fatalf("unexpected right prompt: %q", got)
	}
	if got := r.Primary(c); !strings.HasPrefix(got, "%F{#3B4252}") || !strings.Contains(got, "~/aix/jafoprompt") {
		t.Fatalf("unexpected primary prompt: %q", got)
	}
}

func TestPromptEscapesPercentInDynamicText(t *testing.T) {
	r := NewRenderer()
	c := Context{CWD: "/tmp/100%", User: "u%", Host: "h", Git: &gitstatus.Status{Branch: "50%"}}
	if strings.Contains(r.Primary(c), "100% ") {
		t.Fatal("path percent was not escaped")
	}
	if !strings.Contains(r.Primary(c), "50%%") {
		t.Fatal("branch percent was not escaped")
	}
}
