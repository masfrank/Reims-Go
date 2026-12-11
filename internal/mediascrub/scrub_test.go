package mediascrub

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func appendPNGChunk(dst []byte, typ string, payload []byte) []byte {
	var hdr [8]byte
	binary.BigEndian.PutUint32(hdr[0:4], uint32(len(payload)))
	copy(hdr[4:8], typ)
	out := append(dst, hdr[:]...)
	out = append(out, payload...)
	h := crc32.NewIEEE()
	_, _ = h.Write(hdr[4:8])
	_, _ = h.Write(payload)
	var crc [4]byte
	binary.BigEndian.PutUint32(crc[:], h.Sum32())
	return append(out, crc[:]...)
}

func TestScrubPNGPreservesImageAndStripsMetadata(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	b := raw.Bytes()
	iendPos := len(b) - 12
	withMeta := append([]byte(nil), b[:iendPos]...)
	withMeta = appendPNGChunk(withMeta, "tEXt", []byte("Author\x00WindowsUser"))
	withMeta = appendPNGChunk(withMeta, "eXIf", []byte("MM\x00*secretcamera"))
	withMeta = appendPNGChunk(withMeta, "tIME", []byte{0x07, 0xea, 12, 11, 10, 0, 0})
	withMeta = append(withMeta, b[iendPos:]...)

	cleaned, changed, err := ScrubPNG(withMeta)
	if err != nil {
		t.Fatalf("ScrubPNG: %v", err)
	}
	if !changed {
		t.Fatal("expected metadata chunks to be stripped")
	}
	for _, needle := range []string{"WindowsUser", "secretcamera", "tEXt", "eXIf", "tIME"} {
		if bytes.Contains(cleaned, []byte(needle)) {
			t.Fatalf("scrubbed PNG still contains %q", needle)
		}
	}
	decoded, err := png.Decode(bytes.NewReader(cleaned))
	if err != nil {
		t.Fatalf("decoded scrubbed PNG failed: %v", err)
	}
	if decoded.Bounds().Dx() != 2 || decoded.Bounds().Dy() != 2 {
		t.Fatalf("unexpected decoded bounds: %v", decoded.Bounds())
	}
}

func TestScrubJPEGStripsEXIFAndCOMAndKeepsICC(t *testing.T) {
	var src []byte
	src = append(src, 0xff, 0xd8) // SOI
	// APP0 JFIF
	src = append(src, 0xff, 0xe0, 0x00, 0x07, 'J', 'F', 'I', 'F', 0x00)
	// APP1 EXIF (strip)
	src = append(src, 0xff, 0xe1, 0x00, 0x0c, 'E', 'x', 'i', 'f', 0, 0, 'S', 'E', 'C', 'R')
	// APP2 ICC_PROFILE (keep)
	icc := append([]byte("ICC_PROFILE\x00"), 0x01, 0x01)
	src = append(src, 0xff, 0xe2, 0x00, byte(2+len(icc)))
	src = append(src, icc...)
	// COM (strip)
	src = append(src, 0xff, 0xfe, 0x00, 0x08, 'H', 'O', 'S', 'T', 'I', 'P')
	// SOS + dummy scan + EOI
	src = append(src, 0xff, 0xda, 0x00, 0x04, 0x01, 0x00, 0x11, 0x22, 0xff, 0xd9)

	cleaned, changed, err := ScrubJPEG(src)
	if err != nil || !changed {
		t.Fatalf("ScrubJPEG = (changed=%v, err=%v)", changed, err)
	}
	if bytes.Contains(cleaned, []byte("SECR")) || bytes.Contains(cleaned, []byte("HOSTIP")) {
		t.Fatalf("scrubbed JPEG leaked EXIF/COM")
	}
	if !bytes.Contains(cleaned, []byte("ICC_PROFILE\x00")) || !bytes.Contains(cleaned, []byte("JFIF")) {
		t.Fatalf("scrubbed JPEG stripped ICC/JFIF")
	}
}

func TestScrubPDFPreservesLengthAndBlanksMetadata(t *testing.T) {
	doc := []byte("%PDF-1.4\n1 0 obj\n<< /Author (Alice Example) /Creator (Microsoft Word \\(Win11\\)) /CreationDate (D:20261211) /Title <FEFF0041> >>\nendobj\n<x:xmpmeta xmlns:x=\"adobe:ns:meta/\">SECRET</x:xmpmeta>\n%%EOF\n")
	cleaned, changed, err := ScrubPDF(doc)
	if err != nil || !changed {
		t.Fatalf("ScrubPDF = (changed=%v, err=%v)", changed, err)
	}
	if len(cleaned) != len(doc) {
		t.Fatalf("PDF byte length changed: got %d want %d", len(cleaned), len(doc))
	}
	for _, secret := range []string{"Alice", "Microsoft Word", "20261211", "FEFF0041", "x:xmpmeta", "SECRET"} {
		if bytes.Contains(cleaned, []byte(secret)) {
			t.Fatalf("scrubbed PDF still contains %q", secret)
		}
	}
}

func TestScrubText(t *testing.T) {
	clean, changed := ScrubText("\ufeffhello\u200b\r\nworld\u200d")
	if !changed || clean != "hello\nworld" {
		t.Fatalf("ScrubText = (%q, %v)", clean, changed)
	}
	plain, changed := ScrubText("normal ascii\nline2")
	if changed || plain != "normal ascii\nline2" {
		t.Fatalf("plain ScrubText mutated: (%q, %v)", plain, changed)
	}
}
