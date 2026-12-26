package mainloader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestFactoryMain(t *testing.T) {
	path := os.Getenv("VADER5_MAIN_7228")
	if path == "" {
		t.Skip("set VADER5_MAIN_7228 to the stock .bin")
	}

	img, err := firmware.Read(path)
	if err != nil {
		t.Fatal(err)
	}

	if img.Target != firmware.Main || fmt.Sprintf("%x", img.Digest) != "16f5c6e953fa14758bc337e9f61c5ecad75dd7a01918b7a72a66763d82a542db" {
		t.Fatal("wrong factory image")
	}

	l := new(testkit.Loader)
	if err := Stage(t.Context(), l, img, io.Discard); err != nil {
		t.Fatal(err)
	}

	if err := Activate(t.Context(), l, img); err != nil || !bytes.Equal(l.Slot, img.Data) {
		t.Fatal("wrong image in the spare slot", err)
	}
}

// Reports from the mh_ota tests of vader5-linux-updater.
func TestLoaderReports(t *testing.T) {
	data := make([]byte, 61)
	for i := range data {
		data[i] = byte(i)
	}

	img := &firmware.Image{Target: firmware.Main, Data: data, CRC: 0x4efbe39e}
	l := new(testkit.Loader)

	if err := Stage(t.Context(), l, img, io.Discard); err != nil {
		t.Fatal(err)
	}

	if err := Activate(t.Context(), l, img); err != nil {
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
	if len(l.Writes) != len(want) || !bytes.Equal(l.Reads, []byte{2, 2, 3}) {
		t.Fatalf("%x, %x", l.Writes, l.Reads)
	}

	for i := range want {
		if !bytes.Equal(l.Writes[i], want[i]) {
			t.Errorf("report %d: %x", i, l.Writes[i])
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
			img := &firmware.Image{Target: firmware.Main, Data: []byte{1, 2, 3, 4}}
			l := &testkit.Loader{Erase: tc.erase}

			err := Activate(t.Context(), l, img)
			if (err == nil) != tc.ok || len(l.Reads) != tc.reads {
				t.Errorf("erase %v: %v after %d reads", tc.erase, err, len(l.Reads))
			}
		})
	}
}

// After the deadline the firmware may restart at any moment.
func TestNoActivationAfterDeadline(t *testing.T) {
	img, err := firmware.Parse(testkit.MainImage(2000))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := Stage(ctx, new(testkit.Loader), img, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
