//go:build siembed

package main

import "embed"

// Only include the named inputs prepared by tools/siembed.
//
//go:embed siassets/ota.bin siassets/cfg_tool.bin siassets/script.ver siassets/tail.bin
//go:embed siassets/????-boot.bin siassets/????-isd_config.ini siassets/????-blimit.bin
var siAssets embed.FS

func embeddedSIComponents() (map[string][]byte, error) {
	entries, err := siAssets.ReadDir("siassets")
	if err != nil {
		return nil, err
	}

	files := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		body, err := siAssets.ReadFile("siassets/" + entry.Name())
		if err != nil {
			return nil, err
		}

		files[entry.Name()] = body
	}

	return files, nil
}
