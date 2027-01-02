package si

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// target is what a flash command writes: a factory image, or a custom
// application that replaces the one in the factory 3.6.0.5 flash.
type target struct {
	// image identifies the file in the confirmation.
	image *firmware.Image
	// version and payload of a factory image.
	version uint16
	payload []byte
	// app is a custom application. It makes version zero.
	app []byte
}

// readTarget reads a factory UFW or a custom SI application.
func readTarget(path string) (*target, error) {
	if img, err := firmware.Read(path); err == nil {
		if img.Target != firmware.SI {
			return nil, fmt.Errorf("image is for %s, requested si", img.Target)
		}

		version := firmware.SIVersion(img)
		if len(stockSources(version)) == 0 {
			return nil, errors.New("the factory SI image must be 3.5.1.8 or 3.6.0.5")
		}

		payload, err := firmware.SIPayload(img)
		if err != nil {
			return nil, err
		}

		return &target{image: img, version: version, payload: payload}, nil
	}

	app, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	if err = firmware.CheckSIApplication(app); err != nil {
		return nil, fmt.Errorf("%s is neither a factory SI image nor a custom SI application: %w", path, err)
	}

	return &target{image: &firmware.Image{Target: firmware.SI, Data: app, Digest: sha256.Sum256(app)}, app: app}, nil
}

// name is what the messages call the target.
func (t *target) name() string {
	if t.app != nil {
		return fmt.Sprintf("custom application %x", t.image.Digest[:4])
	}

	return "factory SI " + firmware.FormatVersion(t.version)
}

// flashVersion is the factory version that flash holds exactly, or zero.
func flashVersion(flash []byte) uint16 {
	digest := fmt.Sprintf("%x", sha256.Sum256(flash))
	for _, v := range variants {
		if verifiedSourceDigest(digest, v.version) {
			return v.version
		}
	}

	return 0
}

// describeFlash names the contents of the first firmware.SIFlashSize bytes.
func describeFlash(flash []byte) string {
	if v := flashVersion(flash); v != 0 {
		return "factory SI " + firmware.FormatVersion(v)
	}

	if firmware.SIFactoryContainer(flash) {
		return "factory SI 3.6.0.5 with another application"
	}

	return "an unknown image"
}

// payloadFor returns the bytes to write over before, the whole flash as it was
// read. Only a flash whose contents are known is replaced: a factory version
// that may be followed by the target, or factory 3.6.0.5 with whatever
// application. errAlreadyFactory says that nothing has to be written.
func (t *target) payloadFor(before []byte) ([]byte, error) {
	if len(before) != physicalFlashSize {
		return nil, errors.New("the whole SI flash is required")
	}

	flash := before[:firmware.SIFlashSize]
	source := flashVersion(flash)
	container := firmware.SIFactoryContainer(flash)

	payload := t.payload

	switch {
	case t.app != nil:
		if !container {
			return nil, fmt.Errorf(
				"a custom application goes over factory SI 3.6.0.5, and the flash holds %s; write the factory 3.6.0.5 image first",
				describeFlash(flash),
			)
		}

		var err error
		if payload, err = firmware.SICustomFlash(flash, t.app); err != nil {
			return nil, err
		}
	case bytes.Equal(flash, payload):
	case container && source == 0:
		// Another application in the 3.6.0.5 flash: both factory images replace it.
	case !normalSourceAllowed(source, t.version):
		return nil, fmt.Errorf("the flash holds %s, which %s does not replace", describeFlash(flash), t.name())
	}

	if bytes.Equal(flash, payload) {
		return nil, errAlreadyFactory
	}

	return payload, nil
}

// CheckImage reads the file a flash command would write and describes it.
func CheckImage(path string) (*firmware.Image, string, error) {
	t, err := readTarget(path)
	if err != nil {
		return nil, "", err
	}

	if t.app != nil {
		return t.image, "custom SI application; only its size and first instructions were checked, not whether it starts", nil
	}

	plan, err := buildPlanBytes(t.payload)
	if err != nil {
		return nil, "", err
	}

	return t.image, fmt.Sprintf("%s, verified, %d planned operations", t.name(), len(plan)), nil
}
