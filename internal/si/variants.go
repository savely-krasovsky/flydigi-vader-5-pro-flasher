package si

import (
	"crypto/sha256"
	"fmt"
	"slices"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// The other components an SI operation was tested with.
const (
	mainLegacy  uint16 = 0x7154
	mainCurrent uint16 = 0x7228
	rfVersion   uint16 = 0x1048
)

// Payload of the factory 3.5.1.8 UFW, marker included. A flash read from a
// controller matched it byte for byte.
const physicalSHA256V3518 = "3abeed4c1de957905f9418c49b7b86050cfb49acba24ff468d83c3fce51d2bf9"

// 3.5.1.8 as read from a second-revision controller. It differs from the
// factory payload in 17 of the last 32 bytes, the marker. What these bytes
// mean is unknown, so only this exact content is accepted.
const physicalSHA256V3518AltMarker = "b4c3b4db69b53de1e52ddce015950606545e37a48dc3243e1b1dee07181d5297"

// 3.5.1.7 as read from a controller. There is no factory UFW of this version.
const physicalSHA256V3517 = "850fc014cd0ac23f5d2c3809ddbaa24cfeadfc1cffbc931f7fada4cf0b6bbcd8"

const physicalSHA256V3605 = "461c04faa6af7949373db25ffbf329e8b45143c6dad10d4cca7bdb1e0a953380"

// variant is one SI version as it is found in the flash of a controller. The
// digests cover the first firmware.SIFlashSize bytes.
type variant struct {
	version uint16
	// payload is the digest of what the factory UFW of this version puts
	// there. Empty if no such UFW is known, which makes the version a source
	// only.
	payload string
	// observed lists the other exact digests read from controllers.
	observed []string
	// targets are the versions this one may be replaced with.
	targets []uint16
}

// variants is everything the update accepts as a source. A version, a flash
// content or a transition that is not listed here is refused.
var variants = []variant{
	{
		version:  firmware.SI3517,
		observed: []string{physicalSHA256V3517},
		targets:  []uint16{firmware.SI3605},
	},
	{
		version:  firmware.SI3518,
		payload:  physicalSHA256V3518,
		observed: []string{physicalSHA256V3518AltMarker},
		targets:  []uint16{firmware.SI3605},
	},
	{
		version: firmware.SI3605,
		payload: physicalSHA256V3605,
		targets: []uint16{firmware.SI3518},
	},
}

// norIDs are the flash chips seen in controllers, all of 512 KiB. 0xcd7013
// is in the first batch. 0x856013 was updated with this check patched out
// (issue #8).
var norIDs = []uint32{0xcd7113, 0xcd7013, 0x856013}

func findVariant(version uint16) (variant, bool) {
	i := slices.IndexFunc(variants, func(v variant) bool { return v.version == version })
	if i < 0 {
		return variant{}, false
	}

	return variants[i], true
}

// stockSources lists the versions that may be replaced with target. A backup
// for an upgrade can therefore contain any of them, even when the previous
// device is offline.
func stockSources(target uint16) []uint16 {
	var sources []uint16

	for _, v := range variants {
		if slices.Contains(v.targets, target) {
			sources = append(sources, v.version)
		}
	}

	return sources
}

func normalSourceAllowed(source, target uint16) bool {
	return slices.Contains(stockSources(target), source)
}

// physicalHash is the digest of the factory payload, empty if there is none.
func physicalHash(version uint16) string {
	v, _ := findVariant(version)

	return v.payload
}

func verifiedSourceFlash(before []byte, source uint16) bool {
	return len(before) == physicalFlashSize &&
		verifiedSourceDigest(fmt.Sprintf("%x", sha256.Sum256(before[:firmware.SIFlashSize])), source)
}

func verifiedSourceDigest(digest string, source uint16) bool {
	v, ok := findVariant(source)
	if !ok || digest == "" {
		return false
	}

	return digest == v.payload || slices.Contains(v.observed, digest)
}
