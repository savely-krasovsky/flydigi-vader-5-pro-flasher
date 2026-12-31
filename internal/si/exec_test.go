package si

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func TestPlanModel(t *testing.T) {
	// Synthetic, nonbootable 57-sector flash payload.
	image := bytes.Repeat([]byte{0x5a}, firmware.SIFlashSize)

	plan, err := buildPlanBytes(image)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(plan) != 234 {
		t.Fatalf("unexpected step count %d", len(plan))
	}

	storage := bytes.Repeat([]byte{0x33}, 0x80000)
	reserved := bytes.Clone(storage[firmware.SIFlashSize:])
	run := func(_ context.Context, step planStep) (uint16, error) {
		switch step.op {
		case 0xfb01:
			copy(storage[step.addr:], bytes.Repeat([]byte{0xff}, sectorSize))
		case 0xfb04:
			// SPI NOR: only 1->0 programming without an erase.
			for i, v := range step.data {
				at := step.addr + uint32(i)
				if storage[at]&v != v {
					return 0, errors.New("write without erase")
				}

				storage[at] &= v
			}
		case 0xfc13:
			return firmware.UFWCRC(storage[step.addr : step.addr+uint32(step.length)]), nil
		}

		return 0, nil
	}

	if err := runPlan(t.Context(), plan, func() error { return nil }, run); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !bytes.Equal(storage[:firmware.SIFlashSize], image) || !bytes.Equal(storage[firmware.SIFlashSize:], reserved) {
		t.Fatal("wrong flash image or modified reserved region")
	}

	// Inject a transport failure at every step. No later operation may run.
	for failure := range plan {
		calls := 0

		err := runPlan(t.Context(), plan, func() error { return nil }, func(_ context.Context, step planStep) (uint16, error) {
			calls++

			if calls == failure+1 {
				return 0, errors.New("simulated disconnect")
			}

			return step.crc, nil
		})
		if err == nil || calls != failure+1 {
			t.Fatalf("did not stop at failing step %d", failure)
		}
	}

	// Wrong reported CRC, changed attachment, and invalid protected range.
	calls := 0
	if err := runPlan(t.Context(), plan, func() error { return nil }, func(_ context.Context, step planStep) (uint16, error) {
		calls++
		return step.crc ^ 1, nil
	}); err == nil || calls != 2 {
		t.Fatal("did not stop on erase verification CRC mismatch")
	}

	calls = 0
	if err := runPlan(t.Context(), plan, func() error { return errors.New("changed board") }, func(_ context.Context, _ planStep) (uint16, error) {
		calls++
		return 0, nil
	}); err == nil || calls != 0 {
		t.Fatal("issued a command after identity changed")
	}

	calls = 0

	bad := append([]planStep{}, plan...)
	bad[len(bad)-1].addr = 0x7f000

	if err := runPlan(t.Context(), bad, func() error { return nil }, func(_ context.Context, _ planStep) (uint16, error) {
		calls++
		return 0, nil
	}); err == nil || calls != 0 {
		t.Fatal("invalid protected range not refused before first command")
	}
}
