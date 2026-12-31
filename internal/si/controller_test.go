package si

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// Whatever step fails, the session is closed before the USB lock is released
// and nothing after the failed step runs.
func TestIdentifyController(t *testing.T) {
	at := device.Attachment{Kind: firmware.RF, Location: "port"}
	id := device.Identity{Main: mainLegacy, SI: firmware.SI3518, Version: rfVersion}

	for _, tc := range []struct {
		fail string
		want []string
	}{
		{"", []string{"idle", "lock", "discover", "open", "probe", "close", "unlock"}},
		{"idle", []string{"idle"}},
		{"lock", []string{"idle", "lock"}},
		{"discover", []string{"idle", "lock", "discover", "unlock"}},
		{"open", []string{"idle", "lock", "discover", "open", "unlock"}},
		{"probe", []string{"idle", "lock", "discover", "open", "probe", "close", "unlock"}},
	} {
		t.Run("fails at "+tc.fail, func(t *testing.T) {
			var log []string

			step := func(name string) error {
				log = append(log, name)
				if name == tc.fail {
					return errors.New(name + " failed")
				}

				return nil
			}

			c, err := identifyController(context.Background(), controllerOps{
				idle: func() error { return step("idle") },
				lock: func() (func(), error) {
					if err := step("lock"); err != nil {
						return nil, err
					}

					return func() { _ = step("unlock") }, nil
				},
				discover: func() (device.Attachment, error) { return at, step("discover") },
				open: func(got device.Attachment) (*device.Session, error) {
					if got != at {
						t.Fatal("opened another attachment")
					}

					return &device.Session{Close: func() { _ = step("close") }}, step("open")
				},
				probe: func(context.Context, *device.Session) (device.Identity, error) { return id, step("probe") },
			})
			if (err == nil) != (tc.fail == "") || (c == nil) != (tc.fail != "") {
				t.Fatalf("controller %v, error %v", c, err)
			}

			if c != nil {
				if c.at != at || c.id != id || c.session == nil {
					t.Fatalf("identified %+v", c)
				}

				c.close()
			}

			if !slices.Equal(log, tc.want) {
				t.Fatalf("steps %v, want %v", log, tc.want)
			}
		})
	}
}

func TestControllerStillAttached(t *testing.T) {
	at := device.Attachment{Kind: firmware.RF, Location: "port"}

	for _, tc := range []struct {
		name string
		now  device.Attachment
		err  error
		want bool
	}{
		{"same place", at, nil, true},
		{"another port", device.Attachment{Kind: firmware.RF, Location: "other"}, nil, false},
		{"became a dongle", device.Attachment{Kind: firmware.Dongle, Location: "port"}, nil, false},
		{"gone", device.Attachment{}, errors.New("no controller"), false},
		{"same place with an error", at, errors.New("two controllers"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &controller{at: at, discover: func() (device.Attachment, error) { return tc.now, tc.err }}
			if c.stillAttached() != tc.want {
				t.Fatalf("stillAttached() = %t", !tc.want)
			}
		})
	}
}
