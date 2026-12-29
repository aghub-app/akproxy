//go:build !server

package main

import (
	"bytes"
	"image"
	"image/png"

	"golang.org/x/image/draw"
)

const (
	dockIconCanvas = 1024
	dockIconMargin = 100
)

// SetIcon draws this bitmap directly in the Dock, so leave space around the artwork.
func dockIcon(pngBytes []byte) []byte {
	inset, err := insetIcon(pngBytes, dockIconCanvas, dockIconMargin)
	if err != nil {
		return pngBytes
	}
	return inset
}

func insetIcon(pngBytes []byte, canvas, margin int) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, err
	}
	body := canvas - margin*2
	if body <= 0 {
		return nil, image.ErrFormat
	}
	dst := image.NewNRGBA(image.Rect(0, 0, canvas, canvas))
	draw.BiLinear.Scale(dst, dst.Bounds().Inset(margin), src, src.Bounds(), draw.Src, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
