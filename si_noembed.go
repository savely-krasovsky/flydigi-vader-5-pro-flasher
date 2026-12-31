//go:build !siembed

package main

import "errors"

func embeddedSIComponents() (map[string][]byte, error) {
	return nil, errors.New("pack-si requires --template STOCK.ufw or a local build with embedded SI components")
}
