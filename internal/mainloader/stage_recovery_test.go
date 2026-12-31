package mainloader

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"syscall"
	"testing"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

type scriptedProbe struct {
	id             byte
	offset         uint32
	busy, reserved byte
	n              int
	err            error
}
type scriptedFailure struct {
	err   error
	apply bool
}
type recoveryFixture struct {
	testkit.Loader
	// Track every host SET and each successful device SET independently.
	sent             [][]byte
	failures         map[int]scriptedFailure // 1-indexed call
	probes           []scriptedProbe
	probeCount       int
	cancelAfterProbe context.CancelFunc
}

func (l *recoveryFixture) SendFeatureReport(p []byte) error {
	l.sent = append(l.sent, bytes.Clone(p))
	if f, ok := l.failures[len(l.sent)]; ok {
		if f.apply {
			if e := l.Loader.SendFeatureReport(p); e != nil {
				return e
			}
		}

		return f.err
	}

	return l.Loader.SendFeatureReport(p)
}
func (l *recoveryFixture) GetFeatureReport(p []byte) (int, error) {
	if p[0] != 1 {
		return l.Loader.GetFeatureReport(p)
	}

	if l.probeCount >= len(l.probes) {
		return 0, errors.New("unexpected cursor query")
	}

	q := l.probes[l.probeCount]
	l.probeCount++
	p[0] = q.id
	binary.LittleEndian.PutUint32(p[1:5], q.offset)
	p[5], p[6] = q.busy, q.reserved

	if l.cancelAfterProbe != nil {
		l.cancelAfterProbe()
	}

	return q.n, q.err
}
func probe(at uint32) scriptedProbe { return scriptedProbe{id: 2, offset: at, n: 9} }

var genericFailure = scriptedFailure{err: syscall.Errno(31)}

func TestGuardedRecoveryPaths(t *testing.T) {
	// 2 initial SETs, first 60-byte data at call 3, second at call 4.
	for _, tc := range []struct {
		name                     string
		fails                    map[int]scriptedFailure
		probes                   []scriptedProbe
		ok                       bool
		writes, retries, queries int
		cancel                   bool
	}{
		{"same packet then full exact readback", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(60), probe(120)}, true, 7, 1, 2, false},
		{"second bounded retry", map[int]scriptedFailure{4: genericFailure, 5: genericFailure}, []scriptedProbe{probe(60), probe(60), probe(120)}, true, 8, 2, 3, false},
		{"retry cap at same packet", map[int]scriptedFailure{4: genericFailure, 5: genericFailure, 6: genericFailure}, []scriptedProbe{probe(60), probe(60), probe(60)}, false, 6, 2, 3, false},
		{"advanced original aborted", map[int]scriptedFailure{4: {err: syscall.Errno(31), apply: true}}, []scriptedProbe{probe(120)}, false, 4, 0, 1, false},
		{"advanced failed retry aborted", map[int]scriptedFailure{4: genericFailure, 5: {err: syscall.Errno(31), apply: true}}, []scriptedProbe{probe(60), probe(120)}, false, 5, 1, 2, false},
		{"wrong cursor", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(0)}, false, 4, 0, 1, false},
		{"busy", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{{id: 2, offset: 60, busy: 1, n: 9}}, false, 4, 0, 1, false},
		{"nonzero reserved", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{{id: 2, offset: 60, reserved: 1, n: 9}}, false, 4, 0, 1, false},
		{"unexpected ID", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{{id: 1, offset: 60, n: 9}}, false, 4, 0, 1, false},
		{"short GET", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{{id: 2, offset: 60, n: 8}}, false, 4, 0, 1, false},
		{"failed GET", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{{err: errors.New("no reply")}}, false, 4, 0, 1, false},
		{"ACK but cursor unchanged", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(60), probe(60)}, false, 5, 1, 2, false},
		{"ACK but post probe wrong ID", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(60), {id: 1, offset: 120, n: 9}}, false, 5, 1, 2, false},
		{"initial GET transient recovered", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{{err: syscall.Errno(31)}, probe(60), probe(120)}, true, 7, 1, 3, false},
		{"post GET transient recovered", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(60), {err: syscall.Errno(31)}, probe(120)}, true, 7, 1, 3, false},
		{"post GET two transient errors", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(60), {err: syscall.Errno(31)}, {err: syscall.Errno(31)}, probe(120)}, true, 7, 1, 4, false},
		{"post GET retry cap", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(60), {err: syscall.Errno(31)}, {err: syscall.Errno(31)}, {err: syscall.Errno(31)}}, false, 5, 1, 4, false},
		{"post GET transient followed by wrong cursor", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(60), {err: syscall.Errno(31)}, probe(60)}, false, 5, 1, 3, false},
		{"post GET disconnected no retry", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(60), {err: syscall.Errno(1167)}}, false, 5, 1, 2, false},
		{"post GET partial error no retry", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(60), {id: 2, offset: 120, n: 8, err: syscall.Errno(31)}}, false, 5, 1, 2, false},
		{"initial GET transient followed by advanced cursor", map[int]scriptedFailure{4: {err: syscall.Errno(31), apply: true}}, []scriptedProbe{{err: syscall.Errno(31)}, probe(120)}, false, 4, 0, 2, false},
		{"ACK but post probe error", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(60), {err: errors.New("lost")}}, false, 5, 1, 2, false},
		{"non-generic retry error", map[int]scriptedFailure{4: genericFailure, 5: {err: syscall.Errno(1167)}}, []scriptedProbe{probe(60)}, false, 5, 1, 1, false},
		{"initial invalid handle", map[int]scriptedFailure{4: {err: syscall.Errno(6)}}, nil, false, 4, 0, 0, false},
		{"context expires during probe", map[int]scriptedFailure{4: genericFailure}, []scriptedProbe{probe(60)}, false, 4, 0, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &recoveryFixture{failures: tc.fails, probes: tc.probes}

			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()

			if tc.cancel {
				l.cancelAfterProbe = cancel
			}

			data := make([]byte, 121)
			for i := range data {
				data[i] = byte(i + 1)
			}

			img := &firmware.Image{Target: firmware.Main, Data: data}
			wrap := &stageDiagnosticLoader{Loader: l, ctx: ctx, log: io.Discard, started: time.Now(), allowRecovery: true}

			err := stage(ctx, wrap, img, io.Discard)
			if (err == nil) != tc.ok || len(l.sent) != tc.writes || wrap.retries != tc.retries || l.probeCount != tc.queries {
				t.Fatalf("err=%v writes=%d retries=%d queries=%d", err, len(l.sent), wrap.retries, l.probeCount)
			}

			if len(l.Meta) != 0 || l.Resets != 0 {
				t.Fatal("stage activated or reset")
			}

			if tc.retries > 0 {
				for i := 0; i < tc.retries; i++ {
					if !bytes.Equal(l.sent[3], l.sent[4+i]) {
						t.Fatal("retry changed wire bytes")
					}
				}
			}

			if tc.ok {
				if !bytes.Equal(l.Slot, data) || len(l.Reads) != 3 || !bytes.Equal(l.Reads, []byte{2, 2, 2}) {
					t.Fatal("full exact readback not performed")
				}

				if len(l.Writes) != 6 {
					t.Fatal("normal successful wire sequence changed", len(l.Writes))
				}
			}
		})
	}
}

func TestGuardedRecoveryGlobalCapAndTail(t *testing.T) {
	// Simulate one transient failure for each packet, then successful retry.
	n := maxRetriesPerStage + 1
	data := bytes.Repeat([]byte{0x3a}, n*loaderChunk)

	l := &recoveryFixture{failures: map[int]scriptedFailure{}}
	for i := 0; i < n; i++ {
		l.failures[3+i*2] = genericFailure
		l.probes = append(l.probes, probe(uint32(i*loaderChunk)), probe(uint32((i+1)*loaderChunk)))
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	wrap := &stageDiagnosticLoader{Loader: l, ctx: ctx, log: io.Discard, started: time.Now(), allowRecovery: true}
	if e := stage(ctx, wrap, &firmware.Image{Target: firmware.Main, Data: data}, io.Discard); e == nil {
		t.Fatal("global cap ignored")
	}

	if wrap.retries != maxRetriesPerStage || len(l.sent) != 3+2*maxRetriesPerStage || len(l.Meta) != 0 || l.Resets != 0 {
		t.Fatal("wrong global cap", wrap.retries, len(l.sent))
	}
	// Verify a short final report's exact length in both resend and advancement.
	l = &recoveryFixture{failures: map[int]scriptedFailure{4: genericFailure}, probes: []scriptedProbe{probe(60), probe(61)}}
	data = bytes.Repeat([]byte{0x5a}, 61)

	wrap = &stageDiagnosticLoader{Loader: l, ctx: ctx, log: io.Discard, started: time.Now(), allowRecovery: true}
	if e := stage(ctx, wrap, &firmware.Image{Target: firmware.Main, Data: data}, io.Discard); e != nil {
		t.Fatal(e)
	}

	if !bytes.Equal(l.sent[3], l.sent[4]) || !bytes.Equal(l.Slot, data) || len(l.Reads) != 2 {
		t.Fatal("tail incorrect")
	}
}

func TestGuardedRecoveryContextAndReadback(t *testing.T) {
	for _, tc := range []struct {
		name      string
		deadline  time.Duration
		corrupt   bool
		wantRetry bool
	}{
		{"near timeout", time.Second, false, false},
		{"readback mismatch", time.Minute, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &recoveryFixture{failures: map[int]scriptedFailure{4: genericFailure}, probes: []scriptedProbe{probe(60), probe(120)}}
			if tc.corrupt {
				l.Corrupt = 80
			}

			ctx, cancel := context.WithTimeout(t.Context(), tc.deadline)
			defer cancel()

			wrap := &stageDiagnosticLoader{Loader: l, ctx: ctx, log: io.Discard, started: time.Now(), allowRecovery: true}
			if e := stage(ctx, wrap, &firmware.Image{Target: firmware.Main, Data: make([]byte, 121)}, io.Discard); e == nil {
				t.Fatal("unsafe successful stage")
			}

			if (wrap.retries > 0) != tc.wantRetry || len(l.Meta) != 0 || l.Resets != 0 {
				t.Fatalf("unexpected recovery %d", wrap.retries)
			}
		})
	}
}

func TestCursorReadRetryScope(t *testing.T) {
	for _, tc := range []struct {
		name    string
		guarded bool
		used    int
		queries int
	}{
		{"ordinary remains single shot", false, 0, 1},
		{"guarded one retry", true, 0, 2},
		{"guarded stage budget exhausted", true, maxCursorReadRetriesPerStage, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()

			f := &recoveryFixture{probes: []scriptedProbe{{err: syscall.Errno(31)}, probe(60)}}
			l := &stageDiagnosticLoader{Loader: f, ctx: ctx, log: io.Discard, allowRecovery: tc.guarded, cursorReadRetries: tc.used}
			p, n, e := l.readCursor()

			if f.probeCount != tc.queries || len(f.sent) != 0 {
				t.Fatal("unexpected I/O", f.probeCount, len(f.sent))
			}

			if tc.queries == 2 {
				if e != nil || n != 9 || !exactDataCursor(p, 60) || l.cursorReadRetries != tc.used+1 {
					t.Fatal("valid response not accepted", e, n)
				}
			} else if e == nil || l.cursorReadRetries != tc.used {
				t.Fatal("ordinary or exhausted path retried", e, l.cursorReadRetries)
			}
		})
	}
}
