package main

import (
	"errors"
	"fmt"
)

// descriptorUsage returns the Usage Page and Usage of the first top-level
// collection of a HID report descriptor. Unlike hid.DeviceInfo on Linux, it
// keeps an explicit Usage 0 (the OTA interfaces use Usage 0 followed by other
// usages whose first byte is 1 or 2).
func descriptorUsage(b []byte) (uint16, uint16, error) {
	var (
		page, usage       uint16
		havePage, haveUse bool
	)

	for i := 0; i < len(b); {
		prefix := b[i]
		i++

		if prefix == 0xfe {
			// Long item: size, tag and data.
			if i+2 > len(b) {
				return 0, 0, errors.New("truncated HID descriptor long item")
			}

			size := int(b[i])
			i += 2

			if size > len(b)-i {
				return 0, 0, errors.New("truncated HID descriptor long item")
			}

			i += size

			continue
		}

		size := [4]int{0, 1, 2, 4}[prefix&3]
		if size > len(b)-i {
			return 0, 0, fmt.Errorf("truncated HID descriptor item 0x%02x", prefix)
		}

		data := b[i : i+size]
		i += size

		var value uint16

		for j := len(data) - 1; j >= 0; j-- {
			value = value<<8 | uint16(data[j])
		}

		// Global item, Usage Page (tag 0, type 1).
		if prefix&0xfc == 0x04 && !havePage {
			page, havePage = value, true
		}

		// Local item, Usage (tag 0, type 2).
		if prefix&0xfc == 0x08 && !haveUse {
			usage, haveUse = value, true
		}
	}

	if !havePage || !haveUse {
		return 0, 0, errors.New("HID descriptor has no usage page or usage")
	}

	return page, usage, nil
}
