package cover

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
)

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodeScalesAndRenders(t *testing.T) {
	// Left half red, right half blue so the output must contain both colors.
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			if x < 4 {
				img.Set(x, y, color.RGBA{R: 200, G: 20, B: 20, A: 255})
			} else {
				img.Set(x, y, color.RGBA{R: 20, G: 20, B: 200, A: 255})
			}
		}
	}

	art, err := Decode(encodePNG(t, img), 8, 4)
	if err != nil {
		t.Fatal(err)
	}
	if art.Width != 8 || art.Height != 8 {
		t.Fatalf("unexpected art size %dx%d", art.Width, art.Height)
	}

	lines := Render(art)
	if len(lines) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(lines))
	}
	for _, line := range lines {
		if got := strings.Count(line, "▀"); got != 8 {
			t.Fatalf("expected 8 cells per row, got %d", got)
		}
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "200;20;20") {
		t.Fatal("left half red is missing from the render")
	}
	if !strings.Contains(joined, "20;20;200") {
		t.Fatal("right half blue is missing from the render")
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	if _, err := Decode([]byte("not an image"), 4, 2); err == nil {
		t.Fatal("expected an error for non-image bytes")
	}
}

func TestScaleTransparentUsesPanelColor(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	art := Scale(img, 2, 1)
	// Fully transparent pixels composite onto the panel color.
	if art.RGB[0] != panelRGB[0] || art.RGB[1] != panelRGB[1] || art.RGB[2] != panelRGB[2] {
		t.Fatalf("expected panel color, got %d,%d,%d", art.RGB[0], art.RGB[1], art.RGB[2])
	}
}

func TestPlaceholderShape(t *testing.T) {
	lines := Placeholder(6, 3)
	if len(lines) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(lines))
	}
	for _, line := range lines {
		if strings.Count(line, "▀") != 6 {
			t.Fatal("placeholder row has wrong width")
		}
	}
}

func TestFetchReadsLocalFile(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	data := encodePNG(t, img)
	path := t.TempDir() + "/cover.png"
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Fetch(context.Background(), "file://"+path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("本地封面读取内容不一致")
	}
	if _, err := Fetch(context.Background(), "file:///definitely/missing.png"); err == nil {
		t.Fatal("缺失文件应报错")
	}
}
