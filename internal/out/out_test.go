package out

import (
	"bytes"
	"strings"
	"testing"
)

func TestPlainProgress(t *testing.T) {
	var b bytes.Buffer

	p := NewProgress(&b, "Writing")
	for done := 0; done <= 1000; done++ {
		p.Set(done, 1000)
	}

	p.Set(2000, 1000)
	p.Set(5, 0)

	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 10 || lines[0] != "Writing: 10%" || lines[9] != "Writing: 100%" {
		t.Fatalf("%q", lines)
	}

	// A step that jumps still reports every tenth it passed.
	b.Reset()
	NewProgress(&b, "Reading").Set(35, 100)

	if b.String() != "Reading: 10%\nReading: 20%\nReading: 30%\n" {
		t.Fatalf("%q", b.String())
	}
}

func TestLiveProgress(t *testing.T) {
	var b bytes.Buffer

	term := &Terminal{w: &b, live: true}
	p := NewProgress(term, "Writing")

	p.Set(1, 2)
	p.Set(1, 2)

	// A message in the middle of a step starts on a line of its own.
	if _, err := term.Write([]byte("Repeating a read.\n")); err != nil {
		t.Fatal(err)
	}

	p.Set(2, 2)

	if want := "\rWriting:  50%\nRepeating a read.\n\rWriting: 100%\n"; b.String() != want {
		t.Fatalf("%q, want %q", b.String(), want)
	}
}

func TestClosingLines(t *testing.T) {
	var b bytes.Buffer

	Done(&b, "rf %s is installed", "1.0.4.8")
	Unchanged(&b, "dry run")
	Warn(&b, "old SI")

	if want := "Done: rf 1.0.4.8 is installed\nNothing written: dry run\nWarning: old SI\n"; b.String() != want {
		t.Fatalf("%q", b.String())
	}

	b.Reset()
	Done(&Terminal{w: &b, color: true}, "ok")

	if want := "\x1b[1;32mDone:\x1b[0m ok\n"; b.String() != want {
		t.Fatalf("%q", b.String())
	}
}
