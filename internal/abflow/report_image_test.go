package abflow

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"html"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReportImagePair(t *testing.T) {
	s := Store{Dir: t.TempDir(), Query: func(_, _ string) ([]byte, error) {
		t.Fatal("unexpected database access")
		return nil, nil
	}}
	draft := sampleDraft(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	draft.Groups = 2
	p := draft.Plan()
	p.Salt = "0123456789abcdef0123456789abcdef"
	st := State{Version: 1, Plan: p, PlanSHA: PlanHash(p), Status: StatusAAFailed,
		Reports: []Report{{Stage: AnalysisAA, Outcome: OutcomeAAFailed}}}
	if err := s.Save(st); err != nil {
		t.Fatal(err)
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	state, _ := s.path(p.ID)
	before := read(state)
	var a, b bytes.Buffer
	if err := png.Encode(&a, image.NewRGBA(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 1)), nil); err != nil {
		t.Fatal(err)
	}
	// An appended payload and a JPEG comment must not appear even in the embedded bytes.
	const secret = "<script>private</script>"
	a.WriteString(secret)
	comment := append([]byte{0xff, 0xfe, 0, byte(len(secret) + 2)}, secret...)
	jpg := append(append([]byte{0xff, 0xd8}, comment...), b.Bytes()[2:]...)
	pathA, pathB := filepath.Join(s.Dir, "private-A.png"), filepath.Join(s.Dir, "private-B.jpg")
	if err := os.WriteFile(pathA, a.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pathB, jpg, 0600); err != nil {
		t.Fatal(err)
	}
	result, err := s.ExportHTMLWithImages(p.ID, true, pathA, pathB)
	if err != nil || result.Status != StatusAAFailed || !result.Synthetic {
		t.Fatalf("unexpected report: %+v %v", result, err)
	}
	data := read(result.Path)
	page := html.UnescapeString(string(data))
	if !strings.Contains(page, aaScope) || !strings.Contains(page, "img-src data:") ||
		strings.Count(page, "<img ") != 2 || strings.Contains(page, "private") || strings.Contains(page, "ZgotmplZ") {
		t.Fatal("expected only embedded examples with the unchanged A/A failure explanation")
	}
	rest := page
	for _, marker := range []string{`class="summary"`, `class="context"`, "対象者", `class="variants"`, "A（現行版）", "B（変更版）", "過去データの集計"} {
		var found bool
		_, rest, found = strings.Cut(rest, marker)
		if !found {
			t.Fatalf("missing or out of order: %s", marker)
		}
	}
	for i, format := range []string{"png", "jpeg"} {
		_, rest, found := strings.Cut(page, `src="data:image/`+format+`;base64,`)
		value, _, _ := strings.Cut(rest, `"`)
		raw, err := base64.StdEncoding.DecodeString(value)
		if !found || err != nil || bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("invalid or unsanitized %s image: %v", format, err)
		}
		img, got, err := image.Decode(bytes.NewReader(raw))
		if err != nil || got != format || img.Bounds().Dx() != i+2 {
			t.Fatalf("unexpected embedded image for %s: %s %v", format, got, err)
		}
	}
	for _, pair := range [][2]string{{pathA, ""}, {"", pathB}, {pathA, state}} {
		if _, err := s.ExportHTMLWithImages(p.ID, true, pair[0], pair[1]); err == nil {
			t.Fatalf("accepted invalid pair %v", pair)
		}
	}
	if !bytes.Equal(data, read(result.Path)) || !bytes.Equal(before, read(state)) {
		t.Fatal("changed saved state or overwrote report on error")
	}
	plain, err := s.ExportHTML(p.ID, true)
	if err != nil || plain != result || bytes.Contains(read(plain.Path), []byte("<img")) {
		t.Fatalf("images were persisted: %v", err)
	}
}

func TestReportImageRejectsInvalidFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.png")
	link := filepath.Join(dir, "link.png")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(buf.Bytes())
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"input.png", "https://example.org/a.png", "data:image/png;base64,AAAA", "//server/share/a.png", dir, link, os.DevNull} {
		if _, err := reportImage(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if err := os.Truncate(path, maxImageBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := reportImage(path); err == nil {
		t.Fatal("accepted oversized input")
	}
	for _, bad := range [][]byte{[]byte("<svg><script>alert(1)</script></svg>"), buf.Bytes()[:33]} {
		write(bad)
		if _, err := reportImage(path); err == nil {
			t.Fatal("accepted SVG or truncated PNG")
		}
	}
	// Change the IHDR dimensions and CRC without allocating the claimed image.
	for _, size := range [][2]uint32{{8193, 1}, {1, 8193}, {4000, 3001}} {
		raw := buf.Bytes()
		binary.BigEndian.PutUint32(raw[16:], size[0])
		binary.BigEndian.PutUint32(raw[20:], size[1])
		binary.BigEndian.PutUint32(raw[29:], crc32.ChecksumIEEE(raw[12:29]))
		write(raw)
		if _, err := reportImage(path); err == nil || !strings.Contains(err.Error(), "画素") {
			t.Errorf("missing pre-decode dimension check for %v: %v", size, err)
		}
	}
}
