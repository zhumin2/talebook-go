package main

import (
	"bytes"
	"hash/fnv"
	"image"
	"image/color"
	"image/png"
	"net/http"
)

// writePlaceholderCover writes a deterministic PNG cover. Moke fetches cover
// bytes through its native HTTP bridge and turns them into a Blob URL; SVG
// blobs are unreliable in WebView2, so the fallback must be raster.
func writePlaceholderCover(w http.ResponseWriter, b *Book) {
	const width, height = 300, 400
	seed := uint32(1)
	if b != nil {
		h := fnv.New32a()
		_, _ = h.Write([]byte(b.Title + "|" + b.Author))
		seed = h.Sum32()
	}

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	base := color.RGBA{
		R: uint8(38 + seed%55),
		G: uint8(54 + (seed>>8)%55),
		B: uint8(74 + (seed>>16)%55),
		A: 255,
	}
	for y := 0; y < height; y++ {
		shade := float64(y) / float64(height) * 28
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: clampByte(int(base.R) + int(shade)),
				G: clampByte(int(base.G) + int(shade)),
				B: clampByte(int(base.B) + int(shade)),
				A: 255,
			})
		}
	}

	accent := color.RGBA{
		R: uint8(190 + (seed>>4)%50),
		G: uint8(140 + (seed>>12)%70),
		B: uint8(70 + (seed>>20)%60),
		A: 255,
	}
	fillRect(img, 28, 52, 272, 56, accent)
	fillRect(img, 28, 126, 6, 246, accent)
	fillRect(img, 48, 316, 224, 4, color.RGBA{R: 238, G: 226, B: 204, A: 255})
	fillRect(img, 48, 332, 154, 4, color.RGBA{R: 190, G: 180, B: 164, A: 255})

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		http.Error(w, "cover.encode_failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(buf.Bytes())
}

func fillRect(img *image.RGBA, x0, y0, w, h int, c color.RGBA) {
	for y := y0; y < y0+h; y++ {
		for x := x0; x < x0+w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func clampByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
