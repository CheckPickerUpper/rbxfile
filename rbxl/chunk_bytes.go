package rbxl

import (
	"bytes"
	"encoding/binary"
	"io"
)

// headerLength is the binary format's header: the signature and marker, the
// header bytes, the version, the class and instance counts, and the reserved
// bytes.
const headerLength = len(robloxSig+binaryMarker) + len(binaryHeader) + 2 + 4 + 4 + 8

// chunkHeaderLength is each chunk's signature, compressed and decompressed
// lengths, and reserved bytes.
const chunkHeaderLength = 16

// ChunkBytes is the decompressed bytes of the file's chunks, which a caller
// scales to size a decode, read from each chunk's header without reading or
// decompressing its payload. An XML file is refused as XMLHasNoChunks.
func ChunkBytes(r io.ReadSeeker) (uint64, error) {
	header := make([]byte, headerLength)
	if _, err := io.ReadFull(r, header); err != nil {
		return 0, err
	}
	if !bytes.HasPrefix(header, []byte(robloxSig)) {
		return 0, errInvalidSig
	}
	if !bytes.HasPrefix(header, []byte(robloxSig+binaryMarker)) {
		return 0, XMLHasNoChunks{}
	}
	total := uint64(0)
	chunkHeader := make([]byte, chunkHeaderLength)
	for {
		if _, err := io.ReadFull(r, chunkHeader); err != nil {
			return 0, err
		}
		compressed := binary.LittleEndian.Uint32(chunkHeader[4:])
		decompressed := binary.LittleEndian.Uint32(chunkHeader[8:])
		total += uint64(decompressed)
		if binary.LittleEndian.Uint32(chunkHeader) == sigEND {
			return total, nil
		}
		stored := compressed
		if compressed == 0 {
			stored = decompressed
		}
		if _, err := r.Seek(int64(stored), io.SeekCurrent); err != nil {
			return 0, err
		}
	}
}
