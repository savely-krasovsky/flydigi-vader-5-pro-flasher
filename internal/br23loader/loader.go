// Package br23loader holds the USB loader that runs in the RAM of the SI chip,
// a JieLi BR23. It is br23loader.bin of jl-uboot-tool, an unmodified vendor
// binary that the license of this repository does not cover:
// https://github.com/kagaimiq/jl-uboot-tool/tree/main/data/loaderblobs/usb
package br23loader

import _ "embed"

// Blob is the loader. The SI code starts only this exact file.
//
//go:embed br23loader.bin
var Blob []byte
