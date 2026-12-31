package si

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// The tests run silent. A test that checks the messages captures them.
func TestMain(m *testing.M) {
	messages = io.Discard

	os.Exit(m.Run())
}

func captureMessages(t *testing.T) *bytes.Buffer {
	t.Helper()

	var b bytes.Buffer

	old := messages
	messages = &b

	t.Cleanup(func() { messages = old })

	return &b
}

// Scripts read the last marker to learn whether the controller returned and
// whether a backup exists.
func TestRefusalMarkers(t *testing.T) {
	a := device.Attachment{Kind: firmware.RF, Location: "port"}
	id := device.Identity{Main: mainLegacy, SI: firmware.SI3605, Version: rfVersion}
	lost := errors.New("did not return")

	for _, tc := range []struct {
		name    string
		failure error
		reset   error
		wait    error
		want    []string
	}{
		{"returned after a refusal with a backup", &preWriteRefusal{reason: errors.New("unknown source"), backupSaved: true}, nil, nil, []string{
			"SI update refused before erase/program. Requesting one guarded restart; no flash write.",
			"SI_PREWRITE_RETURN_VERIFIED backup_saved=true",
		}},
		{"returned after a refusal without a backup", &preWriteRefusal{reason: errors.New("disk full")}, nil, nil, []string{
			"SI update refused before erase/program. Requesting one guarded restart; no flash write.",
			"SI_PREWRITE_RETURN_VERIFIED backup_saved=false",
		}},
		{"reset reply lost but returned", &preWriteRefusal{reason: errors.New("declined"), backupSaved: true}, errors.New("stalled"), nil, []string{
			"SI update refused before erase/program. Requesting one guarded restart; no flash write.",
			"SI refusal reset response: stalled; checking unchanged controller without retry.",
			"SI_PREWRITE_RETURN_VERIFIED backup_saved=true",
		}},
		{"not returned", &preWriteRefusal{reason: errors.New("declined"), backupSaved: true}, nil, lost, []string{
			"SI update refused before erase/program. Requesting one guarded restart; no flash write.",
			"SI_PREWRITE_RETURN_UNVERIFIED backup_saved=true",
		}},
		{"already stock", &preWriteRefusal{reason: errAlreadyFactory, backupSaved: true}, nil, nil, []string{
			"SI already exact factory stock; requesting one guarded restart without erase/program.",
			"SI_NOOP_RETURN_VERIFIED backup_saved=true",
		}},
		{"already stock but not returned", &preWriteRefusal{reason: errAlreadyFactory, backupSaved: true}, nil, lost, []string{
			"SI already exact factory stock; requesting one guarded restart without erase/program.",
			"SI_PREWRITE_RETURN_UNVERIFIED backup_saved=true",
		}},
		{"failure after the first write", errors.New("SI state uncertain"), nil, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := captureMessages(t)

			_ = recoverRefusal(context.Background(), a, id, tc.failure,
				func(context.Context, string) error { return tc.reset },
				func(context.Context, device.Attachment, device.Identity) error { return tc.wait })

			want := ""
			if len(tc.want) != 0 {
				want = strings.Join(tc.want, "\n") + "\n"
			}

			if got.String() != want {
				t.Fatalf("messages:\n%swant:\n%s", got, want)
			}
		})
	}
}

// One retried read is announced, and only one.
func TestReadRetryIsAnnounced(t *testing.T) {
	const notice = "Transient read-only SI storage error; retrying one complete read transaction on the same verified loader (no writes).\n"

	transient := errors.New("transient")

	for _, tc := range []struct {
		name   string
		errs   []error
		want   string
		wantOK bool
	}{
		{"clean read", []error{nil}, "", true},
		{"one transient error", []error{transient, nil}, notice, true},
		{"two transient errors", []error{transient, transient}, notice, false},
		{"other error", []error{errors.New("unplugged")}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := captureMessages(t)
			calls := 0

			_, err := readOnlyRetry(context.Background(), func() ([]byte, error) {
				calls++

				return nil, tc.errs[calls-1]
			}, func(err error) bool { return errors.Is(err, transient) }, func() error { return nil })
			if (err == nil) != tc.wantOK || calls != len(tc.errs) || got.String() != tc.want {
				t.Fatalf("err=%v calls=%d messages=%q", err, calls, got)
			}
		})
	}
}
