package photos

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg" // photos of phones
	_ "image/png"  // screenshots and tests
	"math/bits"
)

// maxPixels stops a small file that would fill the memory when it is unpacked.
const maxPixels = 50_000_000

// Errors of Inspect.
var (
	ErrFormat = errors.New("not a JPEG or PNG picture")
	ErrLarge  = errors.New("the picture has too many pixels")
)

// Info describes a picture.
type Info struct {
	Type          string // image/jpeg or image/png
	Width, Height int
	Look          uint64 // fingerprint of what the picture shows
	Plain         bool   // too little detail to compare it with others
}

// Inspect unpacks a picture and works out its fingerprint.
func Inspect(raw []byte) (Info, error) {
	head, kind, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return Info{}, ErrFormat
	}
	if head.Width*head.Height > maxPixels {
		return Info{}, ErrLarge
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return Info{}, ErrFormat
	}
	x := Info{Type: "image/" + kind, Width: head.Width, Height: head.Height}
	x.Look, x.Plain = look(img)
	return x, nil
}

// look is a difference hash: the picture is shrunk to 9 x 8 grey fields, and each
// bit says whether a field is brighter than its right neighbour.
func look(img image.Image) (hash uint64, plain bool) {
	const samples = 12 // in each direction for one field
	b := img.Bounds()
	var grey [8][9]float64
	for y := range grey {
		for x := range grey[y] {
			sum := 0.0
			for i := 0; i < samples; i++ {
				for j := 0; j < samples; j++ {
					px := b.Min.X + (x*samples+i)*b.Dx()/(9*samples)
					py := b.Min.Y + (y*samples+j)*b.Dy()/(8*samples)
					r, g, bl, _ := img.At(px, py).RGBA()
					sum += 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)
				}
			}
			grey[y][x] = sum / (samples * samples)
		}
	}
	clear := 0 // neighbours that differ by more than 1% of full brightness
	for y := range grey {
		for x := 0; x < 8; x++ {
			d := grey[y][x] - grey[y][x+1]
			if d > 0 {
				hash |= 1 << uint(y*8+x)
			}
			if d > 655 || d < -655 {
				clear++
			}
		}
	}
	return hash, clear < 16
}

// Alike tells whether two fingerprints are so close that both pictures probably
// come from the same photo: at most 5 of 64 bits differ.
func Alike(a, b uint64) bool { return bits.OnesCount64(a^b) <= 5 }
