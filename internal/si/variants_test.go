package si

import (
	"slices"
	"testing"
)

// A new entry must not open a transition that the update cannot check.
func TestVariantsTable(t *testing.T) {
	var digests []string

	for _, v := range variants {
		if n := len(stockSources(v.version)); (n != 0) != (v.payload != "") {
			t.Errorf("SI %#x: %d sources, factory payload known: %t", v.version, n, v.payload != "")
		}

		if v.payload == "" && len(v.observed) == 0 {
			t.Errorf("SI %#x has no accepted flash contents", v.version)
		}

		for _, target := range v.targets {
			if other, ok := findVariant(target); !ok || other.payload == "" || target == v.version {
				t.Errorf("SI %#x cannot be replaced with %#x", v.version, target)
			}
		}

		for _, d := range append([]string{v.payload}, v.observed...) {
			if d == "" {
				continue
			}

			if len(d) != 64 || slices.Contains(digests, d) {
				t.Errorf("SI %#x: digest %q is malformed or listed twice", v.version, d)
			}

			digests = append(digests, d)
		}
	}

	versions := stockVersions()
	slices.Sort(versions)

	if len(slices.Compact(versions)) != len(variants) {
		t.Error("a version is listed twice")
	}
}

func stockVersions() []uint16 {
	versions := make([]uint16, 0, len(variants))
	for _, v := range variants {
		versions = append(versions, v.version)
	}

	return versions
}
