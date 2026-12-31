package mainloader

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"
)

// Windows ERROR_GEN_FAILURE (31) does not say whether the USB status stage
// succeeded. The ordinary diagnostic path does not resend. Experimental
// recovery below requires proof the implicit cursor has not advanced.
const winErrorGenFailure syscall.Errno = 31

// An optional diagnostic read is attempted only with time left before the
// existing deadline. HID API itself is synchronous; this is a readiness
// guard, not a guarantee of how long Windows takes to complete the request.
const diagnosticMinRemaining = 5 * time.Second
const (
	maxRetriesPerPacket          = 2
	maxRetriesPerStage           = 32
	maxCursorReadRetriesPerProbe = 2
	maxCursorReadRetriesPerStage = 16
)

type stageDiagnosticLoader struct {
	Loader
	ctx               context.Context
	log               io.Writer
	started           time.Time
	acknowledged      int
	allowRecovery     bool
	retries           int
	cursorReadRetries int
}

func (l *stageDiagnosticLoader) SendFeatureReport(report []byte) error {
	start := time.Now()

	err := l.Loader.SendFeatureReport(report)
	if err == nil {
		if len(report) == loaderReportSize && report[0] == 2 {
			l.acknowledged += int(binary.LittleEndian.Uint16(report[1:3]))
		}

		return nil
	}

	deadline, hasDeadline := l.ctx.Deadline()
	fmt.Fprintf(l.log, "Main Windows SET_REPORT failure: id=%d size=%d acknowledged=%d call=%s elapsed=%s", report[0], len(report), l.acknowledged, time.Since(start), time.Since(l.started))

	if hasDeadline {
		fmt.Fprintf(l.log, " remaining=%s", time.Until(deadline))
	}

	var errno syscall.Errno

	win32 := errors.As(err, &errno)
	if win32 {
		fmt.Fprintf(l.log, " Win32=%d", uintptr(errno))
	}

	fmt.Fprintln(l.log)
	// The loader report 1 GET handler copies the transfer position/status
	// without advancing the pointer (unlike GET_REPORT 2). The same already
	// open handle is used; never enumerate/open another device, send SET or
	// reset. Ordinary diagnostics attempt it once; exact guarded recovery may retry
	// only a failed read with deadline headroom, not a disconnected handle or timeout.
	if len(report) != loaderReportSize || report[0] != 2 || !win32 || errno != winErrorGenFailure || l.ctx.Err() != nil || !hasDeadline || time.Until(deadline) < diagnosticMinRemaining {
		fmt.Fprintln(l.log, "Main diagnostic: cursor probe skipped; no retry or activation.")
		return err
	}

	position, n, probeErr := l.readCursor()
	if probeErr != nil || n != len(position) {
		fmt.Fprintf(l.log, "Main diagnostic GET_REPORT 1 unavailable: size=%d error=%v; no retry or activation.\n", n, probeErr)
		return err
	}

	fmt.Fprintf(l.log, "Main diagnostic GET_REPORT 1: report_id=%d offset=0x%05x busy=%d reserved=%x; unverified.\n", position[0], binary.LittleEndian.Uint32(position[1:5]), position[5], position[6:])

	if !l.allowRecovery {
		return err
	}

	return l.recoverData(report, position, err)
}

// The stock Main 7154 GET1 handler copies the transfer record, not the
// position-setting or data-reading handlers. SET2 runs after the status
// acknowledgement and only increments the cursor on flash-write success.
// A failed write may have partially programmed spare-slot bytes even with
// unchanged cursor. Retrying identical bytes cannot activate the slot; a
// successful transport retry is NOT enough without cursor and full readback.
// Never skip an already-advanced cursor in this first diagnostic build.
func (l *stageDiagnosticLoader) recoverData(report, position []byte, original error) error {
	n := int(binary.LittleEndian.Uint16(report[1:3]))
	if n < 1 || n > loaderChunk || l.acknowledged > int(^uint32(0)>>1)-n {
		return original
	}
	// Preserve exact wire bytes and verify every probe independently. ID 2
	// is intentionally the preceding SET2 ID; GET1 does not rewrite it.
	// Requiring 2 excludes unexpected reports, including zero-filled HID
	// buffers, or erase/seek ID when the first data transfer never arrived.
	for perPacket := 0; perPacket < maxRetriesPerPacket; perPacket++ {
		if l.retries >= maxRetriesPerStage || !l.canRecoverNow() || !exactDataCursor(position, l.acknowledged) {
			fmt.Fprintln(l.log, "Main guarded recovery refused: unchanged idle data cursor or retry/deadline limits not proved; no activation.")
			return original
		}

		l.retries++
		fmt.Fprintf(l.log, "Main guarded retry %d/%d (session %d/%d) at 0x%05x: exact same report.\n", perPacket+1, maxRetriesPerPacket, l.retries, maxRetriesPerStage, l.acknowledged)

		err := l.Loader.SendFeatureReport(report)
		if err != nil {
			var errno syscall.Errno
			if !errors.As(err, &errno) || errno != winErrorGenFailure || !l.canRecoverNow() {
				return fmt.Errorf("guarded SET2 retry failed, stopping: %w", err)
			}
		} else if !l.canRecoverNow() {
			return errors.New("guarded SET2 returned after diagnostic deadline headroom; no activation")
		}
		// A fresh GET1 after *every* retry is required, and no retry is made
		// if readback is missing, busy, invalid or already advanced.
		var (
			got      int
			probeErr error
		)

		position, got, probeErr = l.readCursor()
		if probeErr != nil || got != len(position) || !l.canRecoverNow() {
			return fmt.Errorf("guarded SET2 position probe unavailable (length %d, error %v); no activation", got, probeErr)
		}

		fmt.Fprintf(l.log, "Main guarded GET_REPORT 1: report_id=%d offset=0x%05x busy=%d reserved=%x.\n", position[0], binary.LittleEndian.Uint32(position[1:5]), position[5], position[6:])

		if err == nil {
			if !exactDataCursor(position, l.acknowledged+n) {
				return errors.New("guarded SET2 retry acknowledged but exact cursor advancement not proved; no activation")
			}

			l.acknowledged += n
			fmt.Fprintln(l.log, "Main guarded retry acknowledged and cursor advanced exactly; full spare-slot readback still required.")

			return nil
		}
		// Failed retry with unchanged valid cursor can permit one further
		// bounded attempt at the top; advancement on ambiguous failure aborts.
	}

	return fmt.Errorf("guarded SET2 retry limit reached: %w", original)
}

// Retry only a read-only GET1 on ERROR_GEN_FAILURE with no returned bytes.
// Keep ordinary diagnostics single-shot; on the guarded path each response
// starts with a new zeroed buffer and must pass the original exact cursor
// checks. No extra SET, reopen, seek, reset, or activation is allowed.
func (l *stageDiagnosticLoader) readCursor() ([]byte, int, error) {
	for attempt := 0; ; attempt++ {
		position := make([]byte, 9)
		position[0] = 1
		n, err := l.GetFeatureReport(position)

		var errno syscall.Errno
		if err == nil || n != 0 || !l.allowRecovery || !errors.As(err, &errno) || errno != winErrorGenFailure || attempt >= maxCursorReadRetriesPerProbe || l.cursorReadRetries >= maxCursorReadRetriesPerStage || !l.canRecoverNow() {
			return position, n, err
		}

		delay := time.Duration(10+15*attempt) * time.Millisecond

		timer := time.NewTimer(delay)
		select {
		case <-l.ctx.Done():
			timer.Stop()
			return position, n, err
		case <-timer.C:
		}

		if !l.canRecoverNow() {
			return position, n, err
		}

		l.cursorReadRetries++
		fmt.Fprintf(l.log, "Main guarded GET_REPORT 1 transient Win32=31, read-only retry %d/%d (session %d/%d) after %s.\n", attempt+1, maxCursorReadRetriesPerProbe, l.cursorReadRetries, maxCursorReadRetriesPerStage, delay)
	}
}

func (l *stageDiagnosticLoader) canRecoverNow() bool {
	dl, ok := l.ctx.Deadline()
	return ok && l.ctx.Err() == nil && time.Until(dl) >= diagnosticMinRemaining
}

func exactDataCursor(p []byte, at int) bool {
	return len(p) == 9 && p[0] == 2 && binary.LittleEndian.Uint32(p[1:5]) == uint32(at) && p[5] == 0 && p[6] == 0 && p[7] == 0 && p[8] == 0
}
