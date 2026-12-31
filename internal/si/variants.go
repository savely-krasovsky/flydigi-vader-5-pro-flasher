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

// The digest is independently computed from the exact whitelisted UFW's
// reconstructed physical payload (including its factory marker) and matched
// byte-for-byte against the saved real 3518 readback. The remaining 290816
// bytes are not part of this known image and are backed up/preserved unchanged.
const physicalSHA256V3518 = "3abeed4c1de957905f9418c49b7b86050cfb49acba24ff468d83c3fce51d2bf9"

// Second physical 3518 variant, observed in a repeated matching read on a
// second-revision controller. All bytes before 0x38fe0 match the canonical
// factory image; exactly 17 of the final 32 bytes differ. In particular the
// six blimit-derived bytes at 0x38ff8..0x38ffd are identical. We do not infer
// the meaning of the remaining marker bytes or allow arbitrary changes there:
// accept only this exact digest for the live source. The payload digest of
// the variant stays the canonical UFW reconstruction, so optional source
// files are still checked against the one canonical factory payload.
const physicalSHA256V3518AltMarker = "b4c3b4db69b53de1e52ddce015950606545e37a48dc3243e1b1dee07181d5297"

// Verified two matching physical reads with SI 3.5.1.7 header and OEM DLL marker.
// No canonical source UFW available; this digest binds the exact observed prefix
// only, not future variants. SI 3.5.1.7 is not a supported target.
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

// Only the exact NOR identities observed with the pinned BR23 loader and
// validated factory SI layouts are accepted. First-batch controller reports
// raw 13 70 cd 00; the originally supported batch reports 13 71 cd 00. A
// controller with raw 13 60 85 00 was backed up and updated on Windows with
// this check patched out (issue #8). All three report 512 KiB.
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
