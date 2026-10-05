package playback

import (
	"encoding/binary"
	"io"
	"os"
)

const (
	maxMP4PrefixScan     = 64 << 20 // 64 MiB
	maxSynthesizedPrefix = 16 << 20 // cap synthesized first chunk
)

// mp4PlayablePrefixEnd returns the byte offset immediately after the initial
// moov atom when moov precedes mdat (typical faststart). Zero means unknown.
func mp4PlayablePrefixEnd(r io.ReaderAt, size int64) int64 {
	if size <= 8 {
		return 0
	}
	scan := size
	if scan > maxMP4PrefixScan {
		scan = maxMP4PrefixScan
	}
	buf := make([]byte, scan)
	if _, err := r.ReadAt(buf, 0); err != nil && err != io.EOF {
		return 0
	}

	var moovEnd int64
	var sawMDAT bool
	for pos := int64(0); pos+8 <= scan; {
		boxSize, boxType, _, ok := mp4BoxHeader(buf, pos, scan)
		if !ok {
			break
		}
		end := pos + boxSize
		switch boxType {
		case "moov":
			if !sawMDAT && end > moovEnd {
				moovEnd = end
			}
		case "mdat":
			sawMDAT = true
			if moovEnd > 0 {
				return moovEnd
			}
		}
		if boxSize < 8 {
			break
		}
		pos = end
	}
	if moovEnd > 0 && !sawMDAT {
		return moovEnd
	}
	return 0
}

func mp4BoxHeader(buf []byte, pos, limit int64) (size int64, typ string, headerLen int64, ok bool) {
	if pos+8 > limit {
		return 0, "", 0, false
	}
	p := int(pos)
	rawSize := binary.BigEndian.Uint32(buf[p : p+4])
	typ = string(buf[p+4 : p+8])
	switch rawSize {
	case 0:
		size = limit - pos
		headerLen = 8
	case 1:
		if pos+16 > limit {
			return 0, "", 0, false
		}
		size = int64(binary.BigEndian.Uint64(buf[p+8 : p+16]))
		headerLen = 16
	default:
		size = int64(rawSize)
		headerLen = 8
	}
	if size < headerLen {
		return 0, "", 0, false
	}
	return size, typ, headerLen, true
}

func synthesizedDirectPlayEnd(file *os.File, size int64) int64 {
	end := initialDirectPlayChunk
	ext := size
	if ext > 0 {
		if prefix := mp4PlayablePrefixEnd(file, size); prefix > end {
			end = prefix
		}
	}
	if end > maxSynthesizedPrefix {
		end = maxSynthesizedPrefix
	}
	if end > size {
		end = size
	}
	return end
}
