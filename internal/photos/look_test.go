package photos

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"testing"
)

// shelf draws a picture with detail. Seed gives different pictures.
func shelf(w, h int, seed float64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			u, v := float64(x)/float64(w), float64(y)/float64(h)
			g := 128 + 60*math.Sin(u*17*seed+v*5) + 50*math.Cos(v*13*seed-u*7)
			img.Set(x, y, color.RGBA{uint8(g), uint8(g * 0.8), uint8(g * 0.6), 255})
		}
	}
	return img
}

func encode(t *testing.T, img image.Image, quality int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestSamePictureIsFoundAfterScaling(t *testing.T) {
	a, err := Inspect(encode(t, shelf(1200, 900, 1), 90))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Inspect(encode(t, shelf(400, 300, 1), 40))
	c, _ := Inspect(encode(t, shelf(1200, 900, 2.3), 90))
	if a.Plain || a.Type != "image/jpeg" || a.Width != 1200 {
		t.Errorf("unexpected info %+v", a)
	}
	if !Alike(a.Look, b.Look) {
		t.Error("the smaller copy is not recognised")
	}
	if Alike(a.Look, c.Look) {
		t.Error("two different pictures count as the same")
	}
}

func TestInspectRefuses(t *testing.T) {
	if _, err := Inspect([]byte("GIF89a")); !errors.Is(err, ErrFormat) {
		t.Errorf("got %v", err)
	}
	if x, err := Inspect(encode(t, image.NewGray(image.Rect(0, 0, 50, 50)), 90)); err != nil || !x.Plain {
		t.Errorf("an empty picture must be plain: %+v %v", x, err)
	}
}

func TestStore(t *testing.T) {
	s := New(t.TempDir())
	sha, err := s.Put([]byte("abc"))
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := s.Read(sha); err != nil || string(raw) != "abc" {
		t.Errorf("read %q %v", raw, err)
	}
}
