package mediascrub

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"strings"
)

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

var pngSafeChunks = map[string]bool{
	"IHDR": true,
	"PLTE": true,
	"IDAT": true,
	"IEND": true,
	"tRNS": true,
	"gAMA": true,
	"cHRM": true,
	"sRGB": true,
	"iCCP": true,
	"sBIT": true,
	"bKGD": true,
	"pHYs": true,
	"acTL": true,
	"fcTL": true,
	"fdAT": true,
}

var pdfMetadataKeys = []string{
	"/Author",
	"/Creator",
	"/Producer",
	"/CreationDate",
	"/ModDate",
	"/Title",
	"/Subject",
	"/Keywords",
}

// ScrubPNG removes text, EXIF, timestamp, and private PNG chunks while preserving image rendering chunks.
func ScrubPNG(data []byte) ([]byte, bool, error) {
	if len(data) < len(pngSignature)+12 || !bytes.Equal(data[:len(pngSignature)], pngSignature) {
		return nil, false, errors.New("not a valid PNG")
	}
	out := make([]byte, 0, len(data))
	out = append(out, pngSignature...)
	pos := len(pngSignature)
	changed := false
	sawIEND := false

	for pos < len(data) {
		if pos+12 > len(data) {
			return nil, false, errors.New("truncated PNG chunk header")
		}
		chunkLen := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		totalLen := 12 + chunkLen
		if chunkLen < 0 || pos+totalLen > len(data) {
			return nil, false, errors.New("truncated PNG chunk payload")
		}
		chunkType := string(data[pos+4 : pos+8])
		if pngSafeChunks[chunkType] {
			out = append(out, data[pos:pos+totalLen]...)
		} else {
			changed = true
		}
		pos += totalLen
		if chunkType == "IEND" {
			sawIEND = true
			if pos < len(data) {
				changed = true
			}
			break
		}
	}
	if !sawIEND {
		return nil, false, errors.New("PNG missing IEND")
	}
	if !changed {
		return data, false, nil
	}
	return out, true, nil
}

// ScrubJPEG removes APP1 (EXIF/XMP/GPS), APP12, APP13 (IPTC), COM, and non-ICC APP2 segments.
func ScrubJPEG(data []byte) ([]byte, bool, error) {
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return nil, false, errors.New("not a valid JPEG")
	}
	out := make([]byte, 0, len(data))
	out = append(out, 0xff, 0xd8)
	pos := 2
	changed := false

	for pos < len(data) {
		if data[pos] != 0xff {
			return nil, false, errors.New("malformed JPEG marker stream")
		}
		for pos < len(data) && data[pos] == 0xff {
			pos++
		}
		if pos >= len(data) {
			break
		}
		marker := data[pos]
		pos++

		// Standalone markers (TEM / RSTn / SOI / EOI).
		if marker == 0x00 || marker == 0x01 || (marker >= 0xd0 && marker <= 0xd9) {
			out = append(out, 0xff, marker)
			if marker == 0xd9 {
				if pos < len(data) {
					changed = true
				}
				break
			}
			continue
		}

		if pos+2 > len(data) {
			return nil, false, errors.New("truncated JPEG segment length")
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(data) {
			return nil, false, errors.New("invalid JPEG segment length")
		}
		segPayload := data[pos+2 : pos+segLen]
		pos += segLen

		// Start of Scan carries compressed entropy data until EOI; emit verbatim.
		if marker == 0xda {
			out = append(out, 0xff, marker)
			lenBytes := []byte{byte(segLen >> 8), byte(segLen)}
			out = append(out, lenBytes...)
			out = append(out, segPayload...)
			out = append(out, data[pos:]...)
			if !changed {
				return data, false, nil
			}
			return out, true, nil
		}

		keep := true
		switch {
		case marker == 0xe1 || marker == 0xec || marker == 0xed || marker == 0xfe:
			keep = false
		case marker == 0xe2:
			keep = bytes.HasPrefix(segPayload, []byte("ICC_PROFILE\x00"))
		case marker >= 0xe3 && marker <= 0xef && marker != 0xee:
			keep = false
		}
		if keep {
			out = append(out, 0xff, marker, byte(segLen>>8), byte(segLen))
			out = append(out, segPayload...)
		} else {
			changed = true
		}
	}

	if !changed {
		return data, false, nil
	}
	return out, true, nil
}

// ScrubPDF blanks PDF Info dictionary metadata fields and XMP packets using equal-length spacing
// so byte offsets in the PDF xref table remain intact.
func ScrubPDF(data []byte) ([]byte, bool, error) {
	if len(data) < 8 || !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, false, errors.New("not a valid PDF")
	}
	out := bytes.Clone(data)
	changed := false

	if blankPDFXMP(out) {
		changed = true
	}
	for _, key := range pdfMetadataKeys {
		if blankPDFKeyStrings(out, key) {
			changed = true
		}
	}
	if !changed {
		return data, false, nil
	}
	return out, true, nil
}

func blankPDFXMP(buf []byte) bool {
	changed := false
	lower := bytes.ToLower(buf)
	for _, pair := range [][2]string{
		{"<x:xmpmeta", "</x:xmpmeta>"},
		{"<?xpacket", "?>"},
	} {
		startTag := []byte(pair[0])
		endTag := []byte(pair[1])
		offset := 0
		for {
			idx := bytes.Index(lower[offset:], startTag)
			if idx < 0 {
				break
			}
			absStart := offset + idx
			relEnd := bytes.Index(lower[absStart+len(startTag):], endTag)
			if relEnd < 0 {
				break
			}
			absEnd := absStart + len(startTag) + relEnd + len(endTag)
			for i := absStart; i < absEnd; i++ {
				if buf[i] != ' ' {
					buf[i] = ' '
					changed = true
				}
			}
			offset = absEnd
		}
	}
	return changed
}

func blankPDFKeyStrings(buf []byte, key string) bool {
	keyBytes := []byte(key)
	changed := false
	offset := 0
	for {
		idx := bytes.Index(buf[offset:], keyBytes)
		if idx < 0 {
			break
		}
		pos := offset + idx + len(keyBytes)
		for pos < len(buf) && (buf[pos] == ' ' || buf[pos] == '\t' || buf[pos] == '\r' || buf[pos] == '\n') {
			pos++
		}
		if pos >= len(buf) {
			break
		}
		switch buf[pos] {
		case '(':
			depth := 1
			i := pos + 1
			for i < len(buf) && depth > 0 {
				if buf[i] == '\\' && i+1 < len(buf) {
					buf[i] = ' '
					buf[i+1] = ' '
					changed = true
					i += 2
					continue
				}
				switch buf[i] {
				case '(':
					depth++
					buf[i] = ' '
					changed = true
				case ')':
					depth--
					if depth > 0 {
						buf[i] = ' '
						changed = true
					}
				default:
					if buf[i] != ' ' {
						buf[i] = ' '
						changed = true
					}
				}
				i++
			}
			offset = i
		case '<':
			if pos+1 < len(buf) && buf[pos+1] == '<' {
				offset = pos + 2
				continue
			}
			i := pos + 1
			for i < len(buf) && buf[i] != '>' {
				if buf[i] != ' ' {
					buf[i] = ' '
					changed = true
				}
				i++
			}
			offset = i + 1
		default:
			offset = pos
		}
	}
	return changed
}

// ScrubFileBytes cleans supported image/document metadata based on magic header or extension.
func ScrubFileBytes(filename string, data []byte) ([]byte, bool) {
	ext := strings.ToLower(filepath.Ext(filename))
	switch {
	case len(data) >= len(pngSignature) && bytes.Equal(data[:len(pngSignature)], pngSignature):
		if scrubbed, changed, err := ScrubPNG(data); err == nil {
			return scrubbed, changed
		}
	case len(data) >= 2 && data[0] == 0xff && data[1] == 0xd8:
		if scrubbed, changed, err := ScrubJPEG(data); err == nil {
			return scrubbed, changed
		}
	case ext == ".pdf" || bytes.HasPrefix(data, []byte("%PDF-")):
		if scrubbed, changed, err := ScrubPDF(data); err == nil {
			return scrubbed, changed
		}
	}
	return data, false
}

// ScrubText removes UTF-8 BOM, zero-width tracking markers, and normalizes CRLF to LF.
func ScrubText(text string) (string, bool) {
	cleaned := strings.NewReplacer(
		"\ufeff", "",
		"\u200b", "",
		"\u200c", "",
		"\u200d", "",
		"\u2060", "",
		"\r\n", "\n",
	).Replace(text)
	return cleaned, cleaned != text
}
