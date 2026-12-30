//go:build ignore

// Ricrea icona/app.ico da logo.png: go run icona/crea.go
// Poi si ricrea il file .syso: vedi README.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"os"

	"golang.org/x/image/draw"
)

func ok(err error) {
	if err != nil {
		panic(err)
	}
}

func main() {
	f, err := os.Open("logo.png")
	ok(err)
	src, err := png.Decode(f)
	ok(err)
	// Riquadro del disegno, senza i margini trasparenti o bianchi.
	r := image.Rectangle{}
	b := src.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if cr, cg, cb, ca := src.At(x, y).RGBA(); ca > 0x8000 && (cr < 0xe000 || cg < 0xe000 || cb < 0xe000) {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	misure := []int{16, 24, 32, 48, 64, 256}
	var testa, corpo bytes.Buffer
	ok(binary.Write(&testa, binary.LittleEndian, []uint16{0, 1, uint16(len(misure))}))
	for _, n := range misure {
		img := image.NewNRGBA(image.Rect(0, 0, n, n))
		w, h := n, n
		if r.Dx() > r.Dy() {
			h = n * r.Dy() / r.Dx()
		} else {
			w = n * r.Dx() / r.Dy()
		}
		x, y := (n-w)/2, (n-h)/2
		draw.CatmullRom.Scale(img, image.Rect(x, y, x+w, y+h), src, r, draw.Over, nil)
		var p bytes.Buffer
		ok(png.Encode(&p, img))
		testa.Write([]byte{byte(n), byte(n), 0, 0, 1, 0, 32, 0})
		ok(binary.Write(&testa, binary.LittleEndian, []uint32{uint32(p.Len()), uint32(6 + 16*len(misure) + corpo.Len())}))
		corpo.Write(p.Bytes())
	}
	testa.Write(corpo.Bytes())
	ok(os.WriteFile("icona/app.ico", testa.Bytes(), 0o644))
}
