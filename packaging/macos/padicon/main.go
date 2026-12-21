// Command padicon pads a PNG onto a transparent square canvas (image centred, no
// scaling) so non-square artwork keeps its aspect ratio in the .icns files.
//
//	go run ./packaging/macos/padicon in.png out.png
package main

import (
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: padicon in.png out.png")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "padicon:", err)
		os.Exit(1)
	}
}

func run(inPath, outPath string) error {
	in, err := os.Open(inPath)
	if err != nil {
		return err
	}
	defer in.Close()
	src, err := png.Decode(in)
	if err != nil {
		return err
	}
	b := src.Bounds()
	side := max(b.Dx(), b.Dy())
	dst := image.NewNRGBA(image.Rect(0, 0, side, side))
	off := image.Pt((side-b.Dx())/2, (side-b.Dy())/2)
	draw.Draw(dst, image.Rectangle{Min: off, Max: off.Add(b.Size())}, src, b.Min, draw.Src)
	out, err := os.Create(outPath)
	if err != nil {
		return err
	}
	if err := png.Encode(out, dst); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
