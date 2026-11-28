package nexpdf

import (
	"bytes"
	"encoding/binary"
	"strings"
)

// isEbookZip reports whether a ZIP archive is an e-book or comic for nexpdf_open_ebook (EPUB,
// zipped FictionBook, XPS/OpenXPS, or a CBZ that holds only pictures) rather than an Office file.
// It reads the entry names from the central directory and never decompresses anything.
func isEbookZip(data []byte) bool {
	if !bytes.HasPrefix(data, []byte("PK\x03\x04")) || len(data) < 30 {
		return false
	}
	// EPUB: the first entry is an uncompressed "mimetype" holding "application/epub+zip".
	n, x := int(binary.LittleEndian.Uint16(data[26:])), int(binary.LittleEndian.Uint16(data[28:]))
	if 30+n+x <= len(data) && string(data[30:30+n]) == "mimetype" &&
		bytes.HasPrefix(data[30+n+x:], []byte("application/epub+zip")) {
		return true
	}
	pictures, others := 0, 0
	for _, name := range zipNames(data) {
		k := strings.ToLower(name)
		switch {
		case k == "meta-inf/container.xml", strings.HasSuffix(k, ".fb2"),
			strings.HasSuffix(k, ".fdseq"), strings.HasSuffix(k, ".fpage"), strings.Contains(k, ".fpage/"):
			return true
		case strings.HasSuffix(k, "/"), strings.HasPrefix(k, "__macosx/"):
		case k == "comicinfo.xml", strings.HasSuffix(k, ".ds_store"), strings.HasSuffix(k, "thumbs.db"):
		case strings.HasSuffix(k, ".jpg"), strings.HasSuffix(k, ".jpeg"), strings.HasSuffix(k, ".png"),
			strings.HasSuffix(k, ".tif"), strings.HasSuffix(k, ".tiff"):
			pictures++
		default:
			others++
		}
	}
	return pictures > 0 && others == 0
}

// zipNames lists the entry names in a ZIP's central directory (nil when it cannot be found).
func zipNames(data []byte) []string {
	le := binary.LittleEndian
	eocd := -1
	for i := len(data) - 22; i >= 0 && i >= len(data)-22-0xFFFF; i-- {
		if data[i] == 'P' && data[i+1] == 'K' && data[i+2] == 5 && data[i+3] == 6 {
			eocd = i
			break
		}
	}
	if eocd < 0 {
		return nil
	}
	count, p := int(le.Uint16(data[eocd+10:])), int(le.Uint32(data[eocd+16:]))
	var names []string
	for ; count > 0 && p >= 0 && p+46 <= len(data) && bytes.Equal(data[p:p+4], []byte("PK\x01\x02")); count-- {
		n, x, c := int(le.Uint16(data[p+28:])), int(le.Uint16(data[p+30:])), int(le.Uint16(data[p+32:]))
		if p+46+n > len(data) {
			break
		}
		names = append(names, string(data[p+46:p+46+n]))
		p += 46 + n + x + c
	}
	return names
}
