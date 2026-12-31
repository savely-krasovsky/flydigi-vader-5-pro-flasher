package mainloader

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

type faultingLoader struct {
	testkit.Loader
	failAt          int
	err             error
	probeErr        error
	probeN          int
	probeOffset     uint32
	writes, queries int
}

func (l *faultingLoader) SendFeatureReport(p []byte) error {
	l.writes++
	if l.writes == l.failAt {
		return fmt.Errorf("HidD_SetFeature: %w", l.err)
	}

	return l.Loader.SendFeatureReport(p)
}
func (l *faultingLoader) GetFeatureReport(p []byte) (int, error) {
	if p[0] == 1 {
		l.queries++
		p[0] = 2 // factory firmware may leave the preceding report ID
		binary.LittleEndian.PutUint32(p[1:5], l.probeOffset)

		return l.probeN, l.probeErr
	}

	return l.Loader.GetFeatureReport(p)
}

func TestMainStageDiagnosticNoRetry(t *testing.T) {
	for _, tc := range []struct {
		name      string
		err       error
		failAt    int
		deadline  time.Duration
		cancel    bool
		probeErr  error
		probeN    int
		wantQuery bool
		expect    string
	}{
		{"generic, write applied", syscall.Errno(31), 4, time.Minute, false, nil, 9, true, "report_id=2 offset=0x00078"},
		{"generic, probe refused", syscall.Errno(31), 4, time.Minute, false, errors.New("stalled"), 0, true, "unavailable"},
		{"generic, short probe", syscall.Errno(31), 4, time.Minute, false, nil, 8, true, "unavailable"},
		{"invalid handle", syscall.Errno(6), 4, time.Minute, false, nil, 9, false, "Win32=6"},
		{"device not connected", syscall.Errno(1167), 4, time.Minute, false, nil, 9, false, "Win32=1167"},
		{"near deadline", syscall.Errno(31), 4, time.Second, false, nil, 9, false, "cursor probe skipped"},
		{"erase failure", syscall.Errno(31), 2, time.Minute, false, nil, 9, false, "cursor probe skipped"},
		{"expired before stage", syscall.Errno(31), 4, -time.Second, false, nil, 9, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &faultingLoader{failAt: tc.failAt, err: tc.err, probeErr: tc.probeErr, probeN: tc.probeN, probeOffset: 120}

			ctx, cancel := context.WithTimeout(t.Context(), tc.deadline)
			defer cancel()

			if tc.cancel {
				cancel()
			}

			var log bytes.Buffer

			wrap := &stageDiagnosticLoader{Loader: l, ctx: ctx, log: &log, started: time.Now()}
			img := &firmware.Image{Target: firmware.Main, Data: make([]byte, 600)}

			err := stage(ctx, wrap, img, &log)
			if err == nil {
				t.Fatal("failed SET treated as success")
			}

			if tc.deadline > 0 && (!errors.Is(err, tc.err) || l.writes != tc.failAt) {
				t.Fatalf("err=%v writes=%d", err, l.writes)
			}

			if (l.queries == 1) != tc.wantQuery || l.queries > 1 || len(l.Meta) != 0 || l.Resets != 0 {
				t.Fatalf("queries=%d meta=%x resets=%d", l.queries, l.Meta, l.Resets)
			}

			if !strings.Contains(log.String(), tc.expect) {
				t.Fatalf("log=%s", log.String())
			}

			if tc.deadline > 0 && !strings.Contains(log.String(), "remaining=") {
				t.Fatal("missing deadline evidence")
			}
		})
	}
}

func TestDiagnosticSuccessfulStageIdentical(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	a, b := new(testkit.Loader), new(testkit.Loader)
	img := &firmware.Image{Target: firmware.Main, Data: make([]byte, 61)}

	var outA, outB bytes.Buffer
	if e := stage(ctx, a, img, &outA); e != nil {
		t.Fatal(e)
	}

	if e := stage(ctx, &stageDiagnosticLoader{Loader: b, ctx: ctx, log: &outB, started: time.Now()}, img, &outB); e != nil {
		t.Fatal(e)
	}

	if len(a.Writes) != len(b.Writes) || !bytes.Equal(a.Reads, b.Reads) || !bytes.Equal(a.Slot, b.Slot) || outA.String() != outB.String() {
		t.Fatal("successful wire sequence changed")
	}

	for i := range a.Writes {
		if !bytes.Equal(a.Writes[i], b.Writes[i]) {
			t.Fatal("SET differs", i)
		}
	}
}
