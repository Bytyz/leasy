// Command mouthsheet splits the mouth chewing sprite sheet into a JPEG color
// layer and a grayscale PNG alpha mask for the web client.
//
// The sheet is photographic artwork (about 240k distinct colors), so a
// lossless RGBA PNG stays around 1 MB. The color layer compresses far better
// as JPEG (~280 KB at quality 88, visually identical) and the alpha mask,
// mostly fully opaque or fully transparent, is ~50 KB; the client recombines
// the two into one texture atlas (client/src/game/mouth-atlas.ts).
//
//	go run ./cmd/mouthsheet -in ../research/mouth-preview/mouth-chew-sheet.png -out ../client/public/mouths
//
// Transparent pixels get the color of the nearest opaque neighbors before
// JPEG encoding, so block artifacts and chroma subsampling do not pull a dark
// fringe into the antialiased edge.
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log"
	"os"
	"path/filepath"
)

func main() {
	in := flag.String("in", "", "source RGBA PNG sprite sheet")
	out := flag.String("out", ".", "output directory")
	name := flag.String("name", "mouth-chew", "output base name")
	quality := flag.Int("quality", 88, "JPEG quality (1-100)")
	bleed := flag.Int("bleed", 6, "pixels of edge color bleed into transparent areas")
	flag.Parse()
	if *in == "" {
		log.Fatal("-in is required")
	}
	src, err := readPNG(*in)
	if err != nil {
		log.Fatal(err)
	}
	b := src.Bounds()
	colorImg := image.NewNRGBA(b)
	mask := image.NewGray(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			mask.SetGray(x, y, color.Gray{Y: c.A})
			if c.A > 0 {
				colorImg.SetNRGBA(x, y, color.NRGBA{c.R, c.G, c.B, 255})
			}
		}
	}
	bleedColors(colorImg, *bleed)

	colorPath := filepath.Join(*out, *name+".jpg")
	maskPath := filepath.Join(*out, *name+"-alpha.png")
	if err := writeFile(colorPath, func(f *os.File) error {
		return jpeg.Encode(f, colorImg, &jpeg.Options{Quality: *quality})
	}); err != nil {
		log.Fatal(err)
	}
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := writeFile(maskPath, func(f *os.File) error { return enc.Encode(f, mask) }); err != nil {
		log.Fatal(err)
	}
	for _, p := range []string{colorPath, maskPath} {
		st, err := os.Stat(p)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s\t%d bytes\n", p, st.Size())
	}
}

func readPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

func writeFile(path string, encode func(*os.File) error) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := encode(f); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// bleedColors grows opaque colors (A == 255 in img) into the transparent
// pixels around them, one ring per pass; the rest stays black.
func bleedColors(img *image.NRGBA, passes int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	filled := make([]bool, w*h)
	for i := range filled {
		filled[i] = img.Pix[i*4+3] == 255
	}
	next := make([]bool, len(filled))
	for pass := 0; pass < passes; pass++ {
		copy(next, filled)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if filled[y*w+x] {
					continue
				}
				var r, g, bl, n int
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						nx, ny := x+dx, y+dy
						if nx < 0 || ny < 0 || nx >= w || ny >= h || !filled[ny*w+nx] {
							continue
						}
						o := (ny*w + nx) * 4
						r += int(img.Pix[o])
						g += int(img.Pix[o+1])
						bl += int(img.Pix[o+2])
						n++
					}
				}
				if n == 0 {
					continue
				}
				o := (y*w + x) * 4
				img.Pix[o] = uint8(r / n)
				img.Pix[o+1] = uint8(g / n)
				img.Pix[o+2] = uint8(bl / n)
				next[y*w+x] = true
			}
		}
		filled, next = next, filled
	}
	for i := range filled {
		img.Pix[i*4+3] = 255
	}
}
