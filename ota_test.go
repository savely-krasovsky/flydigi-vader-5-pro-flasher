package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

// SHA-256 of concatenated 64-byte reports from vader5-linux-updater's
// rf_ota.iter_rf_reports. Exercise record, packet and final-index boundaries.
func TestReferenceReports(t *testing.T) {
	for size, want := range map[int]string{
		1:     "d2e3a8c35f7196bd975f2f5036eec82136c979f8359ddc33cbed6c594ee27165",
		16:    "6c1273a5dc26e4bd4be1c3e24a4a64f3a7ea74f18a43114430ce98ddef226ac3",
		17:    "5bcc49e74a28eb78736495f8252f1aa9c03d38d514045a8a182cde114a506a7c",
		32:    "075103b0f1d4136ec4f38f05122b8fad3a12a6367fbb7bc828dbea7865bcf684",
		48:    "0b1e426873d8a9359d9bd9f49d1971ca3895f04d840b8604029356fa721d57b1",
		49:    "7841f0546da095111b1b99150e93ea15283a0e34f00672f6738d5c3b66da2ee8",
		511:   "d5544b3e6d9cdeb36b102621a02d974a43e1152c27af48f8bdd0634e38b7ed8d",
		12340: "5c242357ef6ea02c501dfcc02a7bd813549f2c7b8c50705ff428668c67707ef5",
	} {
		data := make([]byte, size)
		for i := range data {
			data[i] = byte(i*37 + 11)
		}

		checkStream(t, data, want)
	}
}

func checkStream(t *testing.T, data []byte, want string) {
	t.Helper()

	h := sha256.New()
	for _, r := range reports(data) {
		h.Write(r[:])
	}

	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
		t.Errorf("%d bytes: got stream %s, want %s", len(data), got, want)
	}
}

// Original images are optional and never bundled with the tool.
func TestFactoryImages(t *testing.T) {
	for _, tc := range []struct {
		env  string
		kind target
		crc  uint32
		hash string
	}{
		{"VADER5_RF_1048", rf, 0x24040e04, "e24144d7a69b25cbea5da71d1930d0533c5e98e92ac642b08fe89f6c578144e1"},
		{"VADER5_DONGLE_0485", dongle, 0xf595a2b1, "5f6579f54732dff5a40ee12686efffff17be5430e860d042a0a132c0a67312e8"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			path := os.Getenv(tc.env)
			if path == "" {
				t.Skip("set " + tc.env + " to the stock .bin")
			}

			img, err := readImage(path)
			if err != nil {
				t.Fatal(err)
			}

			if img.target != tc.kind || img.crc != tc.crc {
				t.Fatal("wrong factory image")
			}

			checkStream(t, img.data, tc.hash)
		})
	}
}

type fakePort struct {
	replies, writes [][]byte
	short           bool
}

func (f *fakePort) Write(_ context.Context, b []byte) (int, error) {
	f.writes = append(f.writes, bytes.Clone(b))
	if f.short {
		return len(b) - 1, nil
	}

	return len(b), nil
}

func (f *fakePort) Read(_ context.Context, b []byte) (int, error) {
	if len(f.replies) == 0 {
		return 0, context.DeadlineExceeded
	}

	r := f.replies[0]
	f.replies = f.replies[1:]

	return copy(b, r), nil
}

func result(code byte) []byte {
	// Real firmware leaves unspecified bytes after the status.
	b := bytes.Repeat([]byte{0xcc}, 64)
	copy(b, []byte{5, 2, 3, 0, 6, 0xff, code})

	return b
}

func echo(stream []report, endEcho bool) *fakePort {
	f := new(fakePort)

	for i := range stream {
		if i < len(stream)-1 || endEcho {
			f.replies = append(f.replies, stream[i][:])
		}
	}

	f.replies = append(f.replies, result(0))

	return f
}

func TestStopOnError(t *testing.T) {
	stream := reports(make([]byte, 96))
	start, data, last, end := stream[0][:], stream[1][:], stream[2][:], stream[3][:]
	bad := bytes.Clone(data)

	bad[63] ^= 1
	for _, tc := range []struct {
		name, message string
		replies       [][]byte
		count         int
	}{
		{"timeout", "deadline", nil, 1},
		{"short write", "short write", nil, 1},
		{"cancelled", "canceled", nil, 0},
		{"premature", "premature", [][]byte{result(0)}, 1},
		{"negative", "block CRC", [][]byte{start, result(3)}, 2},
		{"replay", "DATA 1", [][]byte{start, start}, 2},
		{"corrupt", "DATA 1", [][]byte{start, bad}, 2},
		{"short echo", "DATA 1", [][]byte{start, data[:60]}, 2},
		{"missing status", "END", [][]byte{start, data, last, end}, 4},
		{"bad result", "END", [][]byte{start, data, last, result(0)[:6]}, 4},
		{"image mismatch", "image CRC", [][]byte{start, data, last, end, result(7)}, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			if tc.name == "cancelled" {
				cancel()
			}

			f := &fakePort{replies: tc.replies, short: tc.name == "short write"}

			err := transfer(ctx, f, stream, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.message) || len(f.writes) != tc.count {
				t.Fatalf("got %d writes, error %v", len(f.writes), err)
			}
		})
	}
}
