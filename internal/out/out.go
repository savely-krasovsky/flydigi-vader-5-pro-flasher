// Package out is the one way the program talks to the user: plain lines for
// what it does, a progress line for what takes long, and a closing line that
// says how it ended.
package out

import (
	"fmt"
	"io"
	"os"
	"sync"

	"golang.org/x/term"
)

// Terminal writes to a console or to a file. On a console a progress line is
// rewritten in place and the closing lines are colored; elsewhere the output
// is plain text with a progress line every ten percent.
type Terminal struct {
	mu    sync.Mutex
	w     io.Writer
	live  bool // a console: rewrite the progress line
	color bool
	open  bool // a progress line has no line end yet
}

// Stdout is the standard output of the program.
var Stdout = newTerminal(os.Stdout)

// Stderr takes the closing line of a failure.
var Stderr = newTerminal(os.Stderr)

func newTerminal(f *os.File) *Terminal {
	live := term.IsTerminal(int(f.Fd()))

	return &Terminal{w: f, live: live, color: live && os.Getenv("NO_COLOR") == "" && enableColor(f)}
}

// Write ends an open progress line first, so that a message never lands
// behind a percentage.
func (t *Terminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.endLine()

	return t.w.Write(p)
}

func (t *Terminal) endLine() {
	if t.open {
		fmt.Fprintln(t.w)

		t.open = false
	}
}

// EndLine ends an open progress line. Call it before another stream writes
// to the same console.
func (t *Terminal) EndLine() {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.endLine()
}

const (
	green  = "32"
	yellow = "33"
	red    = "31"
)

// closing writes one line with a colored label in front.
func closing(w io.Writer, color, label, format string, args ...any) {
	if t, ok := w.(*Terminal); ok && t.color {
		label = "\x1b[1;" + color + "m" + label + "\x1b[0m"
	}

	fmt.Fprintf(w, label+" "+format+"\n", args...)
}

// Done closes a command that did what it was asked.
func Done(w io.Writer, format string, args ...any) { closing(w, green, "Done:", format, args...) }

// Unchanged closes a command that wrote nothing and was right not to: a dry
// run, or a device that already holds the image.
func Unchanged(w io.Writer, format string, args ...any) {
	closing(w, green, "Nothing written:", format, args...)
}

// Warn is a line the user should not skip.
func Warn(w io.Writer, format string, args ...any) { closing(w, yellow, "Warning:", format, args...) }

// Fail closes a command that failed.
func Fail(err error) {
	Stdout.EndLine()
	closing(Stderr, red, "Error:", "%v", err)
}

// Progress is one long step. Set reports how far it is.
type Progress struct {
	w     io.Writer
	label string
	shown int // percent last written, -1 before the first
}

// NewProgress starts a step that is reported to w under label.
func NewProgress(w io.Writer, label string) *Progress {
	return &Progress{w: w, label: label, shown: -1}
}

// Set reports that done of total is finished. On a console every percent
// rewrites the line; elsewhere every tenth is a line of its own.
func (p *Progress) Set(done, total int) {
	if total <= 0 || done < 0 {
		return
	}

	percent := min(100, int(int64(done)*100/int64(total)))

	t, _ := p.w.(*Terminal)
	if t == nil || !t.live {
		for next := p.shown - p.shown%10 + 10; next <= percent; next += 10 {
			fmt.Fprintf(p.w, "%s: %d%%\n", p.label, next)

			p.shown = next
		}

		return
	}

	if percent == p.shown {
		return
	}

	p.shown = percent

	t.mu.Lock()
	defer t.mu.Unlock()

	fmt.Fprintf(t.w, "\r%s: %3d%%", p.label, percent)

	t.open = percent < 100
	if !t.open {
		fmt.Fprintln(t.w)
	}
}
