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
	"sBIT": true,
	"bKGD": true,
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

// ScrubPNG removes text, EXIF, ICC, physical-pixel, timestamp, and private PNG chunks while preserving image rendering chunks.
func ScrubPNG(data []byte) ([]byte, bool, error) {
	if len(data) < len(pngSignature)+12 || !bytes.Equal(data[:len(pngSignature)], pngSignature) {
		return nil, false, errors.New("not a valid PNG")
	}
	var out []byte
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
		if chunkType == "IEND" && chunkLen != 0 {
			return nil, false, errors.New("invalid non-empty PNG IEND chunk")
		}
		if pngSafeChunks[chunkType] {
			if changed {
				out = append(out, data[pos:pos+totalLen]...)
			}
		} else {
			if !changed {
				out = make([]byte, pos, len(data))
				copy(out, data[:pos])
				changed = true
			}
		}
		pos += totalLen
		if chunkType == "IEND" {
			sawIEND = true
			if pos < len(data) {
				if !changed {
					out = make([]byte, pos)
					copy(out, data[:pos])
					changed = true
				}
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

func isSafeJPEGApp0(segPayload []byte) bool {
	return !bytes.HasPrefix(segPayload, []byte("JFXX\x00"))
}

func isSafeJPEGICC(segPayload []byte) bool {
	if !bytes.HasPrefix(segPayload, []byte("ICC_PROFILE\x00")) {
		return false
	}
	return !bytes.Contains(segPayload, []byte("MSFT"))
}

// ScrubJPEG removes APP1 (EXIF/XMP/GPS), APP0 JFXX thumbnails, APP12, APP13 (IPTC),
// COM, Windows MSFT ICC APP2 segments, progressive post-SOS metadata, and post-EOI data.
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

		// Start of Scan carries entropy-coded data until the next non-stuffed/non-RST marker.
		if marker == 0xda {
			out = append(out, 0xff, marker, byte(segLen>>8), byte(segLen))
			out = append(out, segPayload...)
			scanStart := pos
			for pos < len(data) {
				if data[pos] != 0xff {
					pos++
					continue
				}
				if pos+1 >= len(data) {
					pos++
					break
				}
				next := data[pos+1]
				if next == 0x00 || (next >= 0xd0 && next <= 0xd7) {
					pos += 2
					continue
				}
				if next == 0xff {
					pos++
					continue
				}
				break
			}
			out = append(out, data[scanStart:pos]...)
			continue
		}

		keep := true
		switch {
		case marker == 0xe0:
			keep = isSafeJPEGApp0(segPayload)
		case marker == 0xe1 || marker == 0xec || marker == 0xed || marker == 0xfe:
			keep = false
		case marker == 0xe2:
			keep = isSafeJPEGICC(segPayload)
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

// ScrubWebP strips RIFF EXIF and XMP metadata chunks while updating RIFF size and VP8X flags.
func ScrubWebP(data []byte) ([]byte, bool, error) {
	if len(data) < 12 || !bytes.Equal(data[0:4], []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WEBP")) {
		return nil, false, errors.New("not a valid WebP")
	}
	out := make([]byte, 0, len(data))
	out = append(out, data[:12]...)
	pos := 12
	changed := false
	vp8xOffset := -1
	for pos < len(data) {
		if pos+8 > len(data) {
			return nil, false, errors.New("truncated WebP chunk header")
		}
		tag := string(data[pos : pos+4])
		chunkLen := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		padded := chunkLen + (chunkLen & 1)
		total := 8 + padded
		if chunkLen < 0 || pos+total > len(data) {
			return nil, false, errors.New("truncated WebP chunk payload")
		}
		if tag == "EXIF" || tag == "XMP " {
			changed = true
			pos += total
			continue
		}
		if tag == "VP8X" && chunkLen >= 10 {
			vp8xOffset = len(out)
		}
		out = append(out, data[pos:pos+total]...)
		pos += total
	}
	if !changed {
		return data, false, nil
	}
	if vp8xOffset >= 0 && vp8xOffset+9 < len(out) {
		out[vp8xOffset+8] &^= 0x0c // clear XMP (0x04) & EXIF (0x08) flags
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out, true, nil
}

// ScrubPDF blanks PDF Info dictionary metadata fields, trailer IDs, and XMP packets using
// equal-length spacing so byte offsets in the PDF xref table remain intact.
func ScrubPDF(data []byte) ([]byte, bool, error) {
	if len(data) < 8 || !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, false, errors.New("not a valid PDF")
	}
	out := bytes.Clone(data)
	changed := false

	if blankPDFXMP(out) {
		changed = true
	}
	if blankPDFTrailerID(out) {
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

func toLowerASCII(src []byte) []byte {
	out := make([]byte, len(src))
	for i, b := range src {
		if b >= 'A' && b <= 'Z' {
			out[i] = b + ('a' - 'A')
		} else {
			out[i] = b
		}
	}
	return out
}

func blankPDFXMP(buf []byte) bool {
	changed := false
	lower := toLowerASCII(buf)
	for _, pair := range [][2]string{
		{"<x:xmpmeta", "</x:xmpmeta>"},
		{"<rdf:rdf", "</rdf:rdf>"},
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

func blankPDFTrailerID(buf []byte) bool {
	key := []byte("/ID")
	changed := false
	offset := 0
	for {
		idx := bytes.Index(buf[offset:], key)
		if idx < 0 {
			break
		}
		pos := offset + idx + len(key)
		for pos < len(buf) && (buf[pos] == ' ' || buf[pos] == '\t' || buf[pos] == '\r' || buf[pos] == '\n') {
			pos++
		}
		if pos >= len(buf) || buf[pos] != '[' {
			offset = pos
			continue
		}
		i := pos + 1
		for i < len(buf) && buf[i] != ']' {
			if buf[i] == '<' {
				for i++; i < len(buf) && buf[i] != '>'; i++ {
					if buf[i] != ' ' {
						buf[i] = ' '
						changed = true
					}
				}
			} else if buf[i] == '(' {
				for i++; i < len(buf) && buf[i] != ')'; i++ {
					if buf[i] != ' ' {
						buf[i] = ' '
						changed = true
					}
				}
			}
			i++
		}
		offset = i + 1
	}
	return changed
}

func isPDFOutlineTitle(dictSlice []byte) bool {
	hasOutline := bytes.Contains(dictSlice, []byte("/Parent")) ||
		bytes.Contains(dictSlice, []byte("/Prev")) ||
		bytes.Contains(dictSlice, []byte("/Next")) ||
		bytes.Contains(dictSlice, []byte("/Dest")) ||
		bytes.Contains(dictSlice, []byte("/First")) ||
		bytes.Contains(dictSlice, []byte("/Last"))
	hasInfo := bytes.Contains(dictSlice, []byte("/Author")) ||
		bytes.Contains(dictSlice, []byte("/Creator")) ||
		bytes.Contains(dictSlice, []byte("/Producer"))
	return hasOutline && !hasInfo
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
		absKey := offset + idx
		pos := absKey + len(keyBytes)
		if key == "/Title" {
			if open := bytes.LastIndex(buf[:absKey], []byte("<<")); open >= 0 && isPDFOutlineTitle(buf[open:absKey]) {
				offset = pos
				continue
			}
		}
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
	case ext == ".webp" || (len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP"))):
		if scrubbed, changed, err := ScrubWebP(data); err == nil {
			return scrubbed, changed
		}
	}
	return data, false
}

func isEmojiOrJoinContextRune(r rune) bool {
	return r >= 0x1f000 || r == 0xfe0f || (r >= 0x2600 && r <= 0x27bf)
}

func isStrippedWatermarkRune(r rune) bool {
	switch {
	case r == '\ufeff', r == '\u200b', r == '\u2060', r == '\u00ad', r == '\u200e', r == '\u200f':
		return true
	case r >= 0x202a && r <= 0x202e:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	case r >= 0xe0000 && r <= 0xe007f:
		return true
	}
	return false
}

// ScrubText removes UTF-8 BOM, zero-width/bidi/tag tracking markers, preserves valid emoji ZWJ sequences,
// and normalizes CRLF to LF without allocating when text is already clean.
func ScrubText(text string) (string, bool) {
	var b strings.Builder
	changed := false
	lastIdx := 0
	prevEmoji := false
	for i, r := range text {
		if r == '\r' && i+1 < len(text) && text[i+1] == '\n' {
			if !changed {
				b.Grow(len(text))
				changed = true
			}
			b.WriteString(text[lastIdx:i])
			lastIdx = i + 1
			prevEmoji = false
			continue
		}
		strip := false
		if isStrippedWatermarkRune(r) {
			strip = true
		} else if r == '\u200d' || r == '\u200c' {
			nextRune := rune(0)
			if nextStart := i + len(string(r)); nextStart < len(text) {
				for _, nr := range text[nextStart:] {
					nextRune = nr
					break
				}
			}
			if !prevEmoji && !isEmojiOrJoinContextRune(nextRune) {
				strip = true
			}
		}
		if strip {
			if !changed {
				b.Grow(len(text))
				changed = true
			}
			b.WriteString(text[lastIdx:i])
			lastIdx = i + len(string(r))
			continue
		}
		if r != '\u200d' && r != '\u200c' {
			prevEmoji = isEmojiOrJoinContextRune(r)
		}
	}
	if !changed {
		return text, false
	}
	b.WriteString(text[lastIdx:])
	return b.String(), true
}
