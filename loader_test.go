package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// A synthetic test fixture, never a bootable image.
func mainFixture(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*37 + 11)
	}

	le.PutUint32(b, 0x2000a930)
	le.PutUint32(b[4:], mainBase+0x101)

	at := 0x200
	for _, p := range [][]byte{f5Main, loaderDescriptor, loaderConfig, loaderDevice} {
		at += copy(b[at:], p)
	}

	return b
}

func TestMainImage(t *testing.T) {
	img, err := parseImage(mainFixture(mainLimit))
	if err != nil || img.target != mainChip || img.target.connection() != rf {
		t.Fatalf("%+v, %v", img, err)
	}

	for _, n := range []int{mainLimit + 2, 2001} {
		if _, err := parseImage(mainFixture(n)); err == nil {
			t.Errorf("accepted %d bytes", n)
		}
	}

	for name, mutate := range map[string]func([]byte){
		"stack":      func(b []byte) { b[3] = 0x08 },
		"alignment":  func(b []byte) { b[0]++ },
		"thumb":      func(b []byte) { b[4]-- },
		"low reset":  func(b []byte) { le.PutUint32(b[4:], 0x08000101) },
		"high reset": func(b []byte) { le.PutUint32(b[4:], mainBase+2001) },
		"model":      func(b []byte) { b[0x200] = 'k' },
		"loader":     func(b []byte) { b[bytes.Index(b, loaderDevice)+8]++ },
	} {
		b := mainFixture(2000)
		mutate(b)

		if _, err := parseImage(b); err == nil {
			t.Errorf("accepted wrong %s", name)
		}
	}
}

func TestFactoryMainLegacy(t *testing.T) {
	path := os.Getenv("VADER5_MAIN_7154")
	if path == "" {
		t.Skip("set VADER5_MAIN_7154 to the stock .bin")
	}

	img, err := readImage(path)
	if err != nil {
		t.Fatal(err)
	}

	if img.target != mainChip || !img.legacy ||
		fmt.Sprintf("%x", img.digest) != "3b81a4ad188da14afd97384dae24f5bbd1e1434468a850ec5555eaf1fa3c637d" {
		t.Fatal("wrong legacy factory image")
	}
}

func TestFactoryMain(t *testing.T) {
	path := os.Getenv("VADER5_MAIN_7228")
	if path == "" {
		t.Skip("set VADER5_MAIN_7228 to the stock .bin")
	}

	img, err := readImage(path)
	if err != nil {
		t.Fatal(err)
	}

	if img.target != mainChip || fmt.Sprintf("%x", img.digest) != "16f5c6e953fa14758bc337e9f61c5ecad75dd7a01918b7a72a66763d82a542db" {
		t.Fatal("wrong factory image")
	}

	l := new(fakeLoader)
	if err := stage(t.Context(), l, img, io.Discard); err != nil {
		t.Fatal(err)
	}

	if err := activate(t.Context(), l, img); err != nil || !bytes.Equal(l.slot, img.data) {
		t.Fatal("wrong image in the spare slot", err)
	}
}

// fakeLoader follows the feature handlers of Main 7.2.2.8. They never report
// flash errors and leave the previous report ID in replies.
type fakeLoader struct {
	writes [][]byte
	reads  []byte
	slot   []byte
	meta   []byte
	offset int
	last   byte
	closed bool
	resets int
	metaAt time.Time     // the record's page erase started
	erase  time.Duration // its length, 100 ms if zero

	corrupt  int   // offset of a byte that fails to program
	failAt   int   // number of the failing SET report
	badFlag  bool  // activation record is not stored
	resetErr error // reset cuts off its own reply
}

func (f *fakeLoader) SendFeatureReport(p []byte) error {
	f.writes = append(f.writes, bytes.Clone(p))
	if len(f.writes) == f.failAt {
		return errors.New("unplugged")
	}

	f.last = p[0]

	switch p[0] {
	case 1:
		f.offset = int(le.Uint32(p[1:]))
	case 4:
		f.slot = bytes.Repeat([]byte{0xff}, int(le.Uint32(p[1:])))
	case 2:
		f.offset += copy(f.slot[f.offset:], p[3:3+int(p[1])])
		if f.corrupt > 0 && f.offset > f.corrupt {
			f.slot[f.corrupt] = ^f.slot[f.corrupt]
			f.corrupt = 0
		}
	case 3:
		f.meta = bytes.Clone(p[1:])
		f.metaAt = time.Now()

		if f.badFlag {
			f.meta[5]++
		}
	case 5:
		f.resets++
		return f.resetErr
	}

	return nil
}

func (f *fakeLoader) GetFeatureReport(p []byte) (int, error) {
	f.reads = append(f.reads, p[0])

	// A request during the page erase of the record is refused.
	if !f.metaAt.IsZero() && time.Since(f.metaAt) < max(f.erase, 100*time.Millisecond) {
		return 0, errors.New("stalled")
	}

	switch p[0] {
	case 2:
		p[1], p[2] = loaderChunk, 0
		// The last reply continues with whatever follows the image.
		n := copy(p[3:], f.slot[f.offset:])
		copy(p[3+n:], bytes.Repeat([]byte{0xee}, loaderChunk))
		f.offset += loaderChunk
	case 3:
		copy(p[1:], f.meta)
	}

	p[0] = f.last

	return len(p), nil
}

func (f *fakeLoader) Close() error {
	f.closed = true
	return nil
}

// Reports from the mh_ota tests of vader5-linux-updater.
func TestLoaderReports(t *testing.T) {
	data := make([]byte, 61)
	for i := range data {
		data[i] = byte(i)
	}

	img := &image{target: mainChip, data: data, crc: crcMPEG2(data)}
	l := new(fakeLoader)

	if err := stage(t.Context(), l, img, io.Discard); err != nil {
		t.Fatal(err)
	}

	if err := activate(t.Context(), l, img); err != nil {
		t.Fatal(err)
	}

	want := [][]byte{
		{1, 0, 0, 0, 0, 0, 0, 0, 0},
		{4, 61, 0, 0, 0},
		append([]byte{2, 60, 0}, data[:60]...),
		append([]byte{2, 1, 0, 60}, make([]byte, 59)...),
		{1, 0, 0, 0, 0, 0, 0, 0, 0},
		{3, 0xa5, 0xa5, 0xa5, 0xa5, 0x9e, 0xe3, 0xfb, 0x4e, 61, 0, 0, 0},
	}
	if len(l.writes) != len(want) || !bytes.Equal(l.reads, []byte{2, 2, 3}) {
		t.Fatalf("%x, %x", l.writes, l.reads)
	}

	for i := range want {
		if !bytes.Equal(l.writes[i], want[i]) {
			t.Errorf("report %d: %x", i, l.writes[i])
		}
	}
}

// The loader refuses a request that arrives while it stores the record.
func TestActivationPause(t *testing.T) {
	for _, tc := range []struct {
		erase time.Duration
		reads int
		ok    bool
	}{
		{0, 1, true},
		{700 * time.Millisecond, 2, true},
		{2 * time.Second, 2, false},
	} {
		synctest.Test(t, func(t *testing.T) {
			img := &image{target: mainChip, data: []byte{1, 2, 3, 4}}
			l := &fakeLoader{erase: tc.erase}

			err := activate(t.Context(), l, img)
			if (err == nil) != tc.ok || len(l.reads) != tc.reads {
				t.Errorf("erase %v: %v after %d reads", tc.erase, err, len(l.reads))
			}
		})
	}
}

type fakeWaiter struct {
	l      *fakeLoader
	err    error
	ready  func() bool
	closed bool
}

func (w *fakeWaiter) wait(ctx context.Context) (loader, error) {
	if !w.ready() {
		return nil, errors.New("normal device still open")
	}

	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("no deadline")
	}

	return w.l, w.err
}

func (w *fakeWaiter) Close() error {
	w.closed = true
	return nil
}

func TestUpdateMain(t *testing.T) {
	const retry = "restart by itself"

	for _, tc := range []struct {
		name, failure string
		mode          bool // update mode requested
		activated     bool
	}{
		{"dry run", "", false, false},
		{"no access", "prepare Main update", false, false},
		{"receiver", "connected dongle", false, false},
		{"cancel", "cancelled", false, false},
		{"rejected", retry, true, false},
		{"no loader", retry, true, false},
		{"unplugged", retry, true, false},
		{"bad flash", retry, true, false},
		{"bad flag", "uncertain", true, true},
		{"success", "", true, true},
		{"same version", "", true, true},
		{"reset error", "", true, true},
		{"wrong board", "board identity", true, true},
		{"radio changed", "could not verify", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				img, err := parseImage(mainFixture(2000))
				if err != nil {
					t.Fatal(err)
				}

				kind := rf
				if tc.name == "receiver" {
					kind = dongle
				}

				s, c, p := probeSession(kind)
				_, c2, p2 := probeSession(kind)
				c.replies = append(c.replies, c2.replies...)
				p.replies = append(p.replies, p2.replies...)

				if tc.name == "rejected" {
					c.replies = append(c.replies, reply(0x1f, 1))
				} else {
					c.replies = append(c.replies, reply(0x1f))
				}

				closed := false
				s.close = func() { closed = true }

				l := new(fakeLoader)
				w := &fakeWaiter{l: l, ready: func() bool { return closed }}

				switch tc.name {
				case "no loader":
					w.err = errors.New("absent")
				case "unplugged":
					l.failAt = 10
				case "bad flash":
					l.corrupt = 1990
				case "bad flag":
					l.badFlag = true
				case "reset error":
					l.resetErr = errors.New("disconnected")
				}

				var log bytes.Buffer

				u := updater{
					out:      &log,
					discover: func() (attachment, error) { return s.attachment, nil },
					open: func(attachment) (*session, error) {
						if !closed {
							return s, nil
						}

						next, cfg, ota := probeSession(kind)
						next.close = func() {}

						switch tc.name {
						case "wrong board":
							cfg.replies[2] = reply(4, 0x14, 0x20, 98)
						case "radio changed":
							ota.replies[0][8]++
						case "success":
							h := cfg.replies[1][1:]
							h[16] = 0x29
							h[31] = sum(h[2:31])
						}

						return next, nil
					},
					prepareLoader: func(attachment) (loaderWaiter, error) {
						if tc.name == "no access" {
							return nil, errors.New("denied")
						}

						return w, nil
					},
					ensureIdle: func() error { return nil },
					confirm: func(*image) error {
						if tc.name == "cancel" {
							return errors.New("cancelled")
						}

						return nil
					},
				}

				err = u.run(t.Context(), img, tc.name != "dry run")
				if (tc.failure == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.failure) {
					t.Fatalf("error %v, log %s", err, log.String())
				}

				if tc.name == "receiver" {
					if closed || len(c.writes)+len(p.writes)+len(l.writes) != 0 {
						t.Fatal("receiver was accessed")
					}

					return
				}

				request := configRequest(0x1f, 3, 0, 0x22)
				if bytes.Equal(c.writes[len(c.writes)-1], request) != tc.mode {
					t.Fatalf("last command %x", c.writes[len(c.writes)-1])
				}

				if (l.meta != nil) != tc.activated || l.resets != 0 && !tc.activated || tc.name == "bad flag" && l.resets != 0 {
					t.Fatalf("activation %x, %d resets", l.meta, l.resets)
				}

				if tc.failure == "" && tc.activated && (l.resets != 1 || !bytes.Equal(l.slot, img.data)) {
					t.Fatal("incomplete update")
				}

				opened := len(l.writes) > 0
				if !closed || opened && !l.closed || w.closed == (tc.name == "no access") {
					t.Fatal("device left open")
				}

				if strings.Contains(log.String(), "did not change") != (tc.name == "same version" || tc.name == "reset error") {
					t.Fatal(log.String())
				}
			})
		})
	}
}

// After the deadline the firmware may restart at any moment.
func TestNoActivationAfterDeadline(t *testing.T) {
	img, err := parseImage(mainFixture(2000))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := stage(ctx, new(fakeLoader), img, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestUpdateLegacyMainWithoutModeAck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		img, err := parseImage(mainFixture(2000))
		if err != nil {
			t.Fatal(err)
		}

		s, c, p := probeFixture(rf, 0x7154, 0x1048, 1)
		s.location = "USB(1)"
		a := s.attachment
		_, c2, p2 := probeFixture(rf, 0x7154, 0x1048, 1)
		c.replies = append(c.replies, c2.replies...)
		p.replies = append(p.replies, p2.replies...)
		// Deliberately no 0x1F reply: 7.1.5.4 switches without an ACK.

		closed := false
		s.close = func() { closed = true }

		l := new(fakeLoader)
		w := &fakeWaiter{l: l, ready: func() bool { return closed }}

		var log bytes.Buffer

		u := updater{
			out:      &log,
			discover: func() (attachment, error) { return a, nil },
			open: func(attachment) (*session, error) {
				if !closed {
					return s, nil
				}

				next, _, _ := probeFixture(rf, 0x7228, 0x1048, 0)
				next.attachment = a
				next.close = func() {}

				return next, nil
			},
			prepareLoader: func(attachment) (loaderWaiter, error) { return w, nil },
			ensureIdle:    func() error { return nil },
			confirm:       func(*image) error { return nil },
		}

		if err := u.run(t.Context(), img, true); err != nil {
			t.Fatalf("%v\n%s", err, &log)
		}

		if !closed || !l.closed || l.resets != 1 || !bytes.Equal(l.slot, img.data) {
			t.Fatal("legacy no-ACK update did not complete through the loader")
		}

		if !strings.Contains(log.String(), "did not acknowledge") {
			t.Fatalf("missing no-ACK note in log: %s", &log)
		}
	})
}

// Factory 7.1.5.4 Main can leave normal mode without acknowledging 0x1F.
// The loader must still appear on the original port; a received rejection
// and a modern firmware that stays silent remain terminal.
func TestLegacyMainModeSwitchWithoutAck(t *testing.T) {
	img, err := parseImage(mainFixture(2000))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		legacy  bool
		replies [][]byte
		ok      bool
		opened  bool
		mention string
	}{
		{"legacy no ack", true, nil, true, true, "did not acknowledge"},
		{"legacy rejected", true, [][]byte{reply(0x1f, 1)}, false, false, "rejected"},
		{"legacy bad response", true, [][]byte{{0x5a, 0xa5, 0x1f, 1, 0}}, false, false, "invalid response"},
		{"modern no ack", false, nil, false, false, "context deadline exceeded"},
		{"modern ack", false, [][]byte{reply(0x1f)}, true, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := &fakePort{replies: tc.replies}
				closed := false
				s := &session{config: cfg, close: func() { closed = true }}
				l := new(fakeLoader)
				w := &fakeWaiter{l: l, ready: func() bool { return closed }}

				var log bytes.Buffer

				u := updater{out: &log}

				err := u.programMain(t.Context(), s, w, img, tc.legacy)
				if (tc.ok && err != nil) || (!tc.ok && (err == nil || !strings.Contains(err.Error(), tc.mention))) {
					t.Fatalf("%v, log %s", err, log.String())
				}

				if !tc.ok && closed {
					t.Fatal("normal device closed after terminal failure")
				}

				if tc.ok {
					if !closed || !l.closed || !bytes.Equal(l.slot, img.data) {
						t.Fatalf("closed=%t loader=%t", closed, l.closed)
					}
				} else if l.meta != nil || len(l.writes) != 0 {
					t.Fatal("wrote to loader after failed mode switch")
				}

				if tc.mention != "" && !strings.Contains(log.String()+fmt.Sprint(err), tc.mention) {
					t.Fatalf("missing %q in %q, %v", tc.mention, log.String(), err)
				}
			})
		})
	}
}
