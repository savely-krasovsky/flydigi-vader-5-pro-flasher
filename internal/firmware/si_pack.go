package firmware

import "bytes"

func sealUFWHeader(b, h []byte) {
	le.PutUint16(h[2:], UFWCRC(b[ufwHeaderSize:ufwHeaderSize+ufwEntries*ufwEntrySize]))
	le.PutUint16(h, UFWCRC(h[2:]))
	copy(b, ufwDecode(h))
}

// buildUFW serializes the seven SI file bodies in factory order. Only the
// envelope, alignment padding and record checksums are generated here.
func buildUFW(parts ufwParts) []byte {
	b := bytes.Repeat([]byte{0xff}, ufwDataOffset)
	seed := ufwTailSeed(parts[ufwEntries-1][:32])

	for i, file := range ufwFiles {
		body := parts[i]
		off := uint32(len(b))
		block := bytes.Repeat([]byte{0xff}, (len(body)+31)&^31)
		copy(block, body)

		row := make([]byte, ufwEntrySize)
		le.PutUint16(row, file.typ)
		le.PutUint16(row[2:], uint16(i))
		le.PutUint16(row[4:], UFWCRC(body))
		le.PutUint32(row[8:], off)
		le.PutUint32(row[12:], uint32(len(body)))
		le.PutUint32(row[16:], uint32(len(block)))
		copy(row[64:], file.name)

		if file.masked {
			le.PutUint32(row[24:], uint32(len(block)))
			block = UFWRegion(block, seed, off)
		}

		copy(b[ufwHeaderSize+i*ufwEntrySize:], ufwDecode(row))
		b = append(b, block...)
	}

	h := make([]byte, ufwHeaderSize)
	le.PutUint32(h[4:], uint32(len(b)))
	le.PutUint16(h[8:], uint16(ufwEntries))
	copy(h[10:16], []byte{4, 0, 0, 2, 0, 0}) // Same in the 3518 and 3605 headers.
	copy(h[16:], "AC695X")
	sealUFWHeader(b, h)

	return b
}
