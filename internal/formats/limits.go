package formats

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
)

// checkZipLimits locates the ZIP End of Central Directory (including trailing
// bytes and ZIP64 EOCD, matching archive/zip) and walks the actual central
// directory headers with a small stack buffer so archives exceeding MaxEntries
// or metadata bounds are rejected before archive/zip allocates its file slice.
func checkZipLimits(f *os.File, size int64, lim Limits) error {
	if lim.MaxEntries <= 0 || size < 22 {
		return nil
	}
	eocdOff, eocd, ok := findZipEOCD(f, size)
	if !ok {
		return nil
	}
	entries := uint64(binary.LittleEndian.Uint16(eocd[10:12]))
	cdSize := uint64(binary.LittleEndian.Uint32(eocd[12:16]))
	cdOff := uint64(binary.LittleEndian.Uint32(eocd[16:20]))
	if entries == 0xffff || cdSize == 0xffff || cdSize == 0xffffffff || cdOff == 0xffffffff {
		if p64, e64, s64, o64, ok := readZip64EOCD(f, size, eocdOff); ok {
			eocdOff, entries, cdSize, cdOff = p64, e64, s64, o64
		}
	}
	maxCD := uint64(lim.MaxEntries)*1024 + (64 << 10)
	if entries > uint64(lim.MaxEntries) || cdSize > maxCD {
		return ErrTooMany
	}
	if cdSize > math.MaxInt64 || cdOff > math.MaxInt64 {
		return nil
	}
	baseOffset := eocdOff - int64(cdSize) - int64(cdOff)
	cdStart := baseOffset + int64(cdOff)
	if cdStart < 0 || cdStart >= size {
		return nil
	}
	// Match archive/zip: if baseOffset > 0 and cdOff itself starts with a
	// central directory header, archive/zip reads from cdOff instead.
	if baseOffset > 0 && int64(cdOff)+4 <= size {
		var sig [4]byte
		if _, err := f.ReadAt(sig[:], int64(cdOff)); err == nil && binary.LittleEndian.Uint32(sig[:]) == 0x02014b50 {
			cdStart = int64(cdOff)
		}
	}
	var hdr [46]byte
	var count int
	var walked uint64
	for off := cdStart; off+46 <= size; {
		if _, err := f.ReadAt(hdr[:], off); err != nil {
			break
		}
		if binary.LittleEndian.Uint32(hdr[0:4]) != 0x02014b50 {
			break
		}
		nameLen := uint64(binary.LittleEndian.Uint16(hdr[28:30]))
		extraLen := uint64(binary.LittleEndian.Uint16(hdr[30:32]))
		commentLen := uint64(binary.LittleEndian.Uint16(hdr[32:34]))
		recLen := 46 + nameLen + extraLen + commentLen
		if count++; count > lim.MaxEntries {
			return ErrTooMany
		}
		if walked += recLen; walked > maxCD {
			return ErrTooMany
		}
		if recLen > uint64(size-off) {
			break
		}
		off += int64(recLen)
	}
	return nil
}

// findZipEOCD mirrors archive/zip's tail search (last 1 KiB, then last 65 KiB)
// and accepts trailing bytes after the EOCD comment.
func findZipEOCD(f *os.File, size int64) (int64, []byte, bool) {
	const eocdLen = 22
	for _, want := range []int64{1024, 65 * 1024} {
		bLen := min(want, size)
		buf := make([]byte, bLen)
		if _, err := f.ReadAt(buf, size-bLen); err != nil && err != io.EOF {
			return 0, nil, false
		}
		for i := len(buf) - eocdLen; i >= 0; i-- {
			if binary.LittleEndian.Uint32(buf[i:i+4]) != 0x06054b50 {
				continue
			}
			commentLen := int(binary.LittleEndian.Uint16(buf[i+20 : i+22]))
			if i+eocdLen+commentLen <= len(buf) {
				return size - bLen + int64(i), buf[i : i+eocdLen], true
			}
		}
		if bLen == size {
			break
		}
	}
	return 0, nil, false
}

func readZip64EOCD(f *os.File, size, eocdOff int64) (pos int64, entries, cdSize, cdOff uint64, ok bool) {
	if eocdOff < 20 {
		return 0, 0, 0, 0, false
	}
	var loc [20]byte
	if _, err := f.ReadAt(loc[:], eocdOff-20); err != nil || binary.LittleEndian.Uint32(loc[0:4]) != 0x07064b50 {
		return 0, 0, 0, 0, false
	}
	off := binary.LittleEndian.Uint64(loc[8:16])
	if off > uint64(size) || int64(off)+56 > size {
		return 0, 0, 0, 0, false
	}
	var hdr [56]byte
	if _, err := f.ReadAt(hdr[:], int64(off)); err != nil || binary.LittleEndian.Uint32(hdr[0:4]) != 0x06064b50 {
		return 0, 0, 0, 0, false
	}
	return int64(off), binary.LittleEndian.Uint64(hdr[32:40]), binary.LittleEndian.Uint64(hdr[40:48]),
		binary.LittleEndian.Uint64(hdr[48:56]), true
}

// checkRarLimits scans up to 1 MiB for a RAR4/RAR5 signature (covering SFX
// archives) and counts file blocks by seeking headers so archives over
// MaxEntries are rejected before rardecode.OpenFS allocates its index tree.
func checkRarLimits(p string, lim Limits) error {
	if lim.MaxEntries <= 0 {
		return nil
	}
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() < 7 {
		return nil
	}
	start, rar5, ok := findRarSignature(f, st.Size())
	if !ok {
		return nil
	}
	if rar5 {
		return checkRar5Limits(f, start, st.Size(), lim.MaxEntries)
	}
	return checkRar4Limits(f, start, st.Size(), lim.MaxEntries)
}

var (
	rar4Sig = []byte("Rar!\x1a\x07\x00")
	rar5Sig = []byte("Rar!\x1a\x07\x01\x00")
)

func findRarSignature(f *os.File, size int64) (after int64, rar5, ok bool) {
	const maxScan = 1 << 20 // matches rardecode's SFX search window
	limit := min(size, maxScan)
	buf := make([]byte, 64<<10)
	for off := int64(0); off < limit; {
		want := int(min(int64(len(buf)), limit-off))
		n, err := f.ReadAt(buf[:want], off)
		if n < 7 {
			return 0, false, false
		}
		chunk := buf[:n]
		i4, i5 := bytes.Index(chunk, rar4Sig), bytes.Index(chunk, rar5Sig)
		switch {
		case i5 >= 0 && (i4 < 0 || i5 < i4):
			return off + int64(i5) + int64(len(rar5Sig)), true, true
		case i4 >= 0:
			return off + int64(i4) + int64(len(rar4Sig)), false, true
		}
		if err != nil || off+int64(n) >= limit {
			return 0, false, false
		}
		off += int64(n) - 7 // overlap so a signature across chunk boundaries is found
	}
	return 0, false, false
}

func checkRar4Limits(f *os.File, start, size int64, maxEntries int) error {
	var buf [40]byte
	entries := 0
	for off := start; off+7 <= size; {
		n, _ := f.ReadAt(buf[:], off)
		if n < 7 {
			return nil
		}
		typ := buf[2]
		flags := binary.LittleEndian.Uint16(buf[3:5])
		hdrSize := uint64(binary.LittleEndian.Uint16(buf[5:7]))
		if hdrSize < 7 || (typ == 0x73 && flags&0x0080 != 0) || typ == 0x7b {
			return nil
		}
		var addSize uint64
		if flags&0x8000 != 0 || typ == 0x74 {
			if n < 11 {
				return nil
			}
			addSize = uint64(binary.LittleEndian.Uint32(buf[7:11]))
			// RAR4 LARGE_FILE: HIGH_PACK_SIZE is at offset 32..35 in the file header.
			if typ == 0x74 && flags&0x0100 != 0 {
				if n < 36 {
					return nil
				}
				addSize |= uint64(binary.LittleEndian.Uint32(buf[32:36])) << 32
			}
		}
		if typ == 0x74 {
			if entries++; entries > maxEntries {
				return ErrTooMany
			}
		}
		if hdrSize > uint64(math.MaxInt64-off) || addSize > uint64(math.MaxInt64-off)-hdrSize {
			return nil
		}
		off += int64(hdrSize + addSize)
	}
	return nil
}

func checkRar5Limits(f *os.File, start, size int64, maxEntries int) error {
	var buf [64]byte
	entries := 0
	for off := start; off+5 <= size; {
		n, _ := f.ReadAt(buf[:], off)
		if n < 5 {
			return nil
		}
		pos := 4 // skip CRC32
		hdrSize, k := rar5Vint(buf[pos:n])
		if k == 0 || hdrSize == 0 {
			return nil
		}
		pos += k
		hdrStart := off + int64(pos)
		hdrType, k := rar5Vint(buf[pos:n])
		if k == 0 {
			return nil
		}
		pos += k
		hdrFlags, k := rar5Vint(buf[pos:n])
		if k == 0 {
			return nil
		}
		pos += k
		if hdrFlags&0x0001 != 0 {
			if _, k = rar5Vint(buf[pos:n]); k == 0 {
				return nil
			}
			pos += k
		}
		var dataSize uint64
		if hdrFlags&0x0002 != 0 {
			if dataSize, k = rar5Vint(buf[pos:n]); k == 0 {
				return nil
			}
		}
		if hdrType == 2 {
			if entries++; entries > maxEntries {
				return ErrTooMany
			}
		}
		if hdrType == 4 || hdrType == 5 {
			return nil
		}
		if hdrSize > uint64(math.MaxInt64-hdrStart) || dataSize > uint64(math.MaxInt64-hdrStart)-hdrSize {
			return nil
		}
		off = hdrStart + int64(hdrSize+dataSize)
	}
	return nil
}

func rar5Vint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i]&0x80 == 0 {
			return v, i + 1
		}
	}
	return 0, 0
}
