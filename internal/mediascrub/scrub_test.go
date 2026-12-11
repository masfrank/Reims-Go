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

	emojiAndTags, changed := ScrubText("hi 👨‍👩‍👧‍👦 \u202e\u00ad\U000E0061test\u200d")
	if !changed || emojiAndTags != "hi 👨‍👩‍👧‍👦 test" {
		t.Fatalf("ScrubText emoji/tag handling = (%q, %v)", emojiAndTags, changed)
	}
}

func TestScrubPhase6PDFUTF8JPEGPNGWebP(t *testing.T) {
	// PDF with invalid UTF-8 stream bytes, lowercase <rdf:rdf>, trailer /ID, and outline /Title.
	pdfDoc := []byte("%PDF-1.5\n1 0 obj\n<< /Parent 2 0 R /Title (SafeChapter) /Dest [3 0 R /Fit] >>\nstream\n\xff\xfe\xfd\nendstream\n<rdf:rdf>XMPLEAK</rdf:rdf>\ntrailer << /ID [<00112233><44556677>] >>\n%%EOF\n")
	cleanPDF, changedPDF, err := ScrubPDF(pdfDoc)
	if err != nil || !changedPDF || len(cleanPDF) != len(pdfDoc) {
		t.Fatalf("ScrubPDF UTF8 = (changed=%v, len=%d/%d, err=%v)", changedPDF, len(cleanPDF), len(pdfDoc), err)
	}
	if bytes.Contains(cleanPDF, []byte("XMPLEAK")) || bytes.Contains(cleanPDF, []byte("00112233")) {
		t.Fatalf("PDF still leaked <rdf:rdf> or trailer /ID")
	}
	if !bytes.Contains(cleanPDF, []byte("SafeChapter")) {
		t.Fatalf("PDF unexpectedly wiped /Outlines /Title")
	}

	// JPEG with JFXX, Microsoft ICC profile, progressive SOF2 scan, and post-EOI bytes.
	var jpg []byte
	jpg = append(jpg, 0xff, 0xd8) // SOI
	jfxx := []byte{'J', 'F', 'X', 'X', 0, 0x10, 0x99}
	jpg = append(jpg, 0xff, 0xe0, 0x00, byte(2+len(jfxx)))
	jpg = append(jpg, jfxx...)
	msICC := append([]byte("ICC_PROFILE\x00\x01\x01"), append(make([]byte, 4), []byte("MSFT")...)...)
	jpg = append(jpg, 0xff, 0xe2, 0x00, byte(2+len(msICC)))
	jpg = append(jpg, msICC...)
	jpg = append(jpg, 0xff, 0xc2, 0x00, 0x08, 0x08, 0, 1, 0, 1, 0) // SOF2 progressive
	jpg = append(jpg, 0xff, 0xda, 0x00, 0x04, 0x01, 0x00, 0x12, 0xff, 0xd9)
	jpg = append(jpg, []byte("POST_EOI_SECRET")...)
	cleanJPG, changedJPG, err := ScrubJPEG(jpg)
	if err != nil || !changedJPG {
		t.Fatalf("ScrubJPEG progressive/trailing = (changed=%v, err=%v)", changedJPG, err)
	}
	for _, leak := range []string{"JFXX", "MSFT", "POST_EOI_SECRET"} {
		if bytes.Contains(cleanJPG, []byte(leak)) {
			t.Fatalf("scrubbed JPEG still contains %q", leak)
		}
	}

	// PNG strips iCCP and pHYs, and rejects non-zero IEND length.
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	var rawPNG bytes.Buffer
	_ = png.Encode(&rawPNG, img)
	pb := rawPNG.Bytes()
	withICCP := append([]byte(nil), pb[:len(pb)-12]...)
	withICCP = appendPNGChunk(withICCP, "iCCP", []byte("WindowsRGB\x00\x00\x78"))
	withICCP = appendPNGChunk(withICCP, "pHYs", []byte{0, 0, 0x0b, 0x13, 0, 0, 0x0b, 0x13, 1})
	withICCP = append(withICCP, pb[len(pb)-12:]...)
	cleanPNG, changedPNG, err := ScrubPNG(withICCP)
	if err != nil || !changedPNG || bytes.Contains(cleanPNG, []byte("iCCP")) || bytes.Contains(cleanPNG, []byte("pHYs")) {
		t.Fatalf("PNG iCCP/pHYs strip failed: changed=%v err=%v", changedPNG, err)
	}
	badIEND := appendPNGChunk(append([]byte(nil), pb[:len(pb)-12]...), "IEND", []byte("junk"))
	if _, _, err := ScrubPNG(badIEND); err == nil {
		t.Fatal("expected ScrubPNG to reject non-empty IEND chunk")
	}

	// WebP strips EXIF/XMP chunks and clears VP8X EXIF/XMP bits via ScrubFileBytes.
	var body []byte
	vp8x := make([]byte, 10)
	vp8x[0] = 0x0c // EXIF (0x08) + XMP (0x04)
	body = append(body, []byte("VP8X")...)
	body = binary.LittleEndian.AppendUint32(body, uint32(len(vp8x)))
	body = append(body, vp8x...)
	body = append(body, []byte("VP8 ")...)
	body = binary.LittleEndian.AppendUint32(body, 4)
	body = append(body, 1, 2, 3, 4)
	body = append(body, []byte("EXIF")...)
	body = binary.LittleEndian.AppendUint32(body, 6)
	body = append(body, []byte("SECRET")...)
	webp := append([]byte("RIFF"), make([]byte, 4)...)
	webp = append(webp, []byte("WEBP")...)
	webp = append(webp, body...)
	binary.LittleEndian.PutUint32(webp[4:8], uint32(4+len(body)))
	cleanWebP, changedWebP := ScrubFileBytes(".webp", webp)
	if !changedWebP || bytes.Contains(cleanWebP, []byte("SECRET")) || bytes.Contains(cleanWebP, []byte("EXIF")) {
		t.Fatalf("ScrubFileBytes(.webp) failed: changed=%v", changedWebP)
	}
	if cleanWebP[20]&0x0c != 0 {
		t.Fatalf("VP8X EXIF/XMP flags not cleared: 0x%02x", cleanWebP[20])
	}
}
