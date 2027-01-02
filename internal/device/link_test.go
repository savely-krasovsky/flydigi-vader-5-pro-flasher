package device

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// fakeLink records its steps and fails at one of them.
func fakeLink(at *Attachment, id *Identity, log *[]string, fail string) Link {
	step := func(name string) error {
		*log = append(*log, name)
		if name == fail {
			return errors.New(name + " failed")
		}

		return nil
	}

	return Link{
		Discover: func() (Attachment, error) { return *at, step("discover") },
		Open: func(Attachment) (*Session, error) {
			return &Session{Close: func() { _ = step("close") }}, step("open")
		},
		Probe: func(context.Context, *Session) (Identity, error) { return *id, step("probe") },
	}
}

// Whatever step fails, an opened session is closed and nothing after the
// failed step runs.
func TestIdentify(t *testing.T) {
	at := Attachment{Kind: firmware.RF, Location: "port"}
	id := Identity{Main: 0x7228, Version: 0x1048}

	for _, tc := range []struct {
		fail string
		want []string
	}{
		{"", []string{"discover", "open", "discover", "probe", "discover", "close"}},
		{"discover", []string{"discover"}},
		{"open", []string{"discover", "open"}},
		{"probe", []string{"discover", "open", "discover", "probe", "close"}},
	} {
		var log []string

		d, err := fakeLink(&at, &id, &log, tc.fail).Identify(t.Context())
		if (err == nil) != (tc.fail == "") {
			t.Fatalf("fail at %q: %v", tc.fail, err)
		}

		if d != nil {
			if d.Attachment != at || d.ID != id {
				t.Fatalf("identified %+v", d)
			}

			d.Close()
		}

		if !slices.Equal(log, tc.want) {
			t.Fatalf("fail at %q: steps %v, want %v", tc.fail, log, tc.want)
		}
	}
}

func TestAttached(t *testing.T) {
	at := Attachment{Kind: firmware.RF, Location: "port"}
	now, id := at, Identity{}

	var log []string

	d, err := fakeLink(&now, &id, &log, "").Identify(t.Context())
	if err != nil || d.Attached() != nil {
		t.Fatal(err)
	}

	for _, moved := range []Attachment{{Kind: firmware.RF, Location: "other"}, {Kind: firmware.Dongle, Location: "port"}} {
		now = moved
		if d.Attached() == nil {
			t.Fatalf("%+v was taken for the same device", moved)
		}

		if _, err := d.Probe(t.Context()); err == nil {
			t.Fatal("a moved device was probed")
		}
	}
}

func TestAwaitReturn(t *testing.T) {
	old := Attachment{Kind: firmware.RF, Location: "port"}
	notYet := errors.New("old image")

	for _, tc := range []struct {
		name    string
		now     Attachment
		accept  error
		other   bool
		timeout bool
	}{
		{"back", old, nil, false, false},
		{"another port", Attachment{Kind: firmware.RF, Location: "other"}, nil, true, false},
		{"the receiver", Attachment{Kind: firmware.Dongle, Location: "port"}, nil, true, false},
		{"another board", old, ErrOtherDevice, true, false},
		{"never ready", old, notYet, false, true},
	} {
		synctest.Test(t, func(t *testing.T) {
			var log []string

			now, id := tc.now, Identity{Main: 0x7228}

			got, err := fakeLink(&now, &id, &log, "").AwaitReturn(t.Context(), old, func(Identity) error { return tc.accept })

			var late *NotBackError

			switch {
			case errors.Is(err, ErrOtherDevice) != tc.other, errors.As(err, &late) != tc.timeout:
				t.Fatalf("%s: %v", tc.name, err)
			case err == nil && got != id:
				t.Fatalf("%s: returned %+v", tc.name, got)
			case tc.timeout && !errors.Is(late.Last, notYet):
				t.Fatalf("%s: last check %v", tc.name, late.Last)
			}
		})
	}
}
