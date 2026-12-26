package ui

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func TestReadForClipboard(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 30, 20))); err != nil {
		t.Fatal(err)
	}
	c, err := readForClipboard("/tmp/pic.png", buf.Bytes())
	if err != nil || c.image == nil {
		t.Fatalf("image: %v %v", c, err)
	}
	if c.image.GetWidth() != 30 || c.image.GetHeight() != 20 {
		t.Errorf("image copied at %dx%d, not its own size", c.image.GetWidth(), c.image.GetHeight())
	}
	if c, err := readForClipboard("/tmp/notes.md", []byte("# Notes\n")); err != nil || c.text != "# Notes\n" {
		t.Errorf("markdown: %q %v", c.text, err)
	}
	if _, err := readForClipboard("/tmp/blob.md", []byte{0xff, 0xfe, 0x00}); err == nil {
		t.Error("binary data copied as text")
	}
	if _, err := readForClipboard("/tmp/bad.png", []byte("not a png")); err == nil {
		t.Error("a broken image copied")
	}
}
