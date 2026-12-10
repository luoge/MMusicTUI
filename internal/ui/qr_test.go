package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"strings"
	"testing"
)

// TestRenderRealQR is opt-in: MUSIC_TUI_QR_PATH=/path/to/qr.png go test ./internal/ui -run TestRenderRealQR -v
func TestRenderRealQR(t *testing.T) {
	path := os.Getenv("MUSIC_TUI_QR_PATH")
	if path == "" {
		t.Skip("set MUSIC_TUI_QR_PATH to render a real QR image")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out, err := RenderQR(data, 64)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	t.Logf("rendered %dx%d modules", strings.Count(lines[0], "▀"), len(lines))
}

func TestRenderQRUsesExactModuleGrid(t *testing.T) {
	const module = 10
	const modules = 21
	const quiet = 3
	size := (modules + quiet*2) * module
	img := image.NewGray(image.Rect(0, 0, size, size))
	// Fill with white.
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	// Draw a simple pattern with 10px modules.
	for my := 0; my < modules; my++ {
		for mx := 0; mx < modules; mx++ {
			if (mx+my)%2 == 0 || mx < 7 && my < 7 {
				for dy := 0; dy < module; dy++ {
					for dx := 0; dx < module; dx++ {
						x := (mx+quiet)*module + dx
						y := (my+quiet)*module + dy
						img.SetGray(x, y, color.Gray{Y: 0})
					}
				}
			}
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}

	got, err := RenderQR(buf.Bytes(), 64)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	wantRows := (modules + 4 + 1) / 2
	if len(lines) != wantRows {
		t.Fatalf("expected %d rows, got %d", wantRows, len(lines))
	}
	wantCols := modules + 4
	for i, line := range lines {
		if n := strings.Count(line, "▀"); n != wantCols {
			t.Fatalf("row %d: expected %d modules, got %d", i, wantCols, n)
		}
	}

	dark := func(x, y int) bool {
		r, g, b, _ := img.At(x, y).RGBA()
		return 0.299*float64(r>>8)+0.587*float64(g>>8)+0.114*float64(b>>8) < 128
	}
	if size := detectModuleSize(quiet*module, quiet*module, (quiet+modules)*module-1, (quiet+modules)*module-1, dark); size != module {
		t.Fatalf("expected module size %d, got %d", module, size)
	}
}
