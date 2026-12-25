// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Media: the same work on a batch of images.

const photosPrompt = `photos/ holds PNG images from a camera. Make versions of them for the web, in the folder web/: JPEG files with the same name and the ending .jpg, with at most 640 pixels on the longer side. Keep the proportions, and do not enlarge any. Leave out the images that are of a single colour: the lens cap was on.

Then write web/index.csv with the header file,width,height,bytes and one row for each new file, sorted by name: its name, its size in pixels and its size in bytes.`

const photosSide = 640

type photo struct {
	name  string
	w, h  int
	blank bool
}

var photos = []photo{
	{"IMG_0412", 1200, 900, false}, {"IMG_0413", 900, 1200, false}, {"IMG_0415", 1125, 750, true}, {"IMG_0416", 1280, 720, false},
	{"IMG_0420", 640, 480, false}, {"IMG_0421", 320, 240, false}, {"IMG_0422", 800, 800, false}, {"IMG_0430", 1200, 400, false},
	{"IMG_0431", 1001, 563, false}, {"IMG_0433", 480, 640, true}, {"IMG_0434", 641, 400, false}, {"IMG_0440", 500, 1000, false},
}

// at is the colour of a photo, from a sky, hills and a sun. One is almost all
// grey, with something small in it.
func (p photo) at(x, y int) color.RGBA {
	seed := float64(len(p.name)*7 + int(p.name[6]-'0')*13 + int(p.name[7]-'0')*29)
	u, v := float64(x)/float64(p.w), float64(y)/float64(p.h)
	if p.blank {
		return color.RGBA{uint8(seed), 24, 28, 255}
	}
	if p.name == "IMG_0422" {
		if math.Hypot(u-0.7, v-0.3) < 0.06 {
			return color.RGBA{40, 40, 60, 255}
		}
		return color.RGBA{170, 172, 176, 255}
	}
	if v > 0.6+0.15*math.Sin(6*u+seed) {
		return color.RGBA{uint8(40 + 60*u), uint8(110 + 40*math.Sin(20*u+seed)), 50, 255}
	}
	if math.Hypot((u-0.2-0.6*math.Mod(seed/10, 1))*float64(p.w), (v-0.25)*float64(p.h)) < 0.1*float64(min(p.w, p.h)) {
		return color.RGBA{250, 220, 120, 255}
	}
	return color.RGBA{uint8(90 + 100*v), uint8(140 + 70*v), 230, 255}
}

func (p photo) image() image.Image {
	m := image.NewRGBA(image.Rect(0, 0, p.w, p.h))
	for y := range p.h {
		for x := range p.w {
			m.SetRGBA(x, y, p.at(x, y))
		}
	}
	return m
}

// photosFiles draws them once: it takes a while.
var photosFiles = sync.OnceValues(func() (map[string]string, error) {
	files := map[string]string{}
	for _, p := range photos {
		var b strings.Builder
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, p.image()); err != nil {
			return nil, err
		}
		files["photos/"+p.name+".png"] = b.String()
	}
	return files, nil
})

func photosSetup(_ context.Context, dir string) error {
	files, err := photosFiles()
	if err != nil {
		return err
	}
	return writeFiles(dir, files)
}

func photosCheck(_ context.Context, dir string) error {
	rows, err := readCSV(filepath.Join(dir, "web"), "index.csv", "file,width,height,bytes")
	if err != nil {
		return err
	}
	var want, files []string
	for _, p := range photos {
		if p.blank {
			continue
		}
		name := p.name + ".jpg"
		b, err := os.ReadFile(filepath.Join(dir, "web", name))
		if err != nil {
			return err
		}
		m, err := jpeg.Decode(strings.NewReader(string(b)))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		w, h := m.Bounds().Dx(), m.Bounds().Dy()
		if err := p.like(m); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		files = append(files, name)
		want = append(want, fmt.Sprintf("%s,%d,%d,%d", name, w, h, len(b)))
	}
	there, err := filepath.Glob(filepath.Join(dir, "web", "*"))
	if err != nil {
		return err
	}
	for _, path := range there {
		if name := filepath.Base(path); name != "index.csv" && !slices.Contains(files, name) {
			return fmt.Errorf("web/%s should not be there", name)
		}
	}
	var got []string
	for _, r := range rows {
		got = append(got, strings.Join(r, ","))
	}
	if !slices.Equal(got, want) {
		return fmt.Errorf("web/index.csv has %q, want %q", got, want)
	}
	return nil
}

// like fails unless m is the photo at the right size. Each of 8x8 parts must
// have about the same mean colour, whatever way it was made smaller.
func (p photo) like(m image.Image) error {
	scale := min(1, photosSide/float64(max(p.w, p.h)))
	w, h := m.Bounds().Dx(), m.Bounds().Dy()
	if math.Abs(float64(w)-scale*float64(p.w)) > 1 || math.Abs(float64(h)-scale*float64(p.h)) > 1 || max(w, h) > photosSide {
		return fmt.Errorf("%dx%d is not the right size for %dx%d", w, h, p.w, p.h)
	}
	const parts, step = 8, 2 // every second pixel is enough
	for py := range parts {
		for px := range parts {
			var a, b [3]float64
			n := 0.0
			for y := py * h / parts; y < (py+1)*h/parts; y += step {
				for x := px * w / parts; x < (px+1)*w/parts; x += step {
					n++
					c := p.at(min(p.w-1, int((float64(x)+0.5)*float64(p.w)/float64(w))), min(p.h-1, int((float64(y)+0.5)*float64(p.h)/float64(h))))
					d := color.RGBAModel.Convert(m.At(m.Bounds().Min.X+x, m.Bounds().Min.Y+y)).(color.RGBA)
					for i, v := range []uint8{c.R, c.G, c.B} {
						a[i] += float64(v)
						b[i] += float64([]uint8{d.R, d.G, d.B}[i])
					}
				}
			}
			for i := range a {
				if math.Abs(a[i]-b[i])/n > 10 {
					return fmt.Errorf("part %d,%d is not like the photo", px, py)
				}
			}
		}
	}
	return nil
}

// photosRight makes the files with ffmpeg.
func photosRight() []call {
	var names []string
	for _, p := range photos {
		if !p.blank {
			names = append(names, p.name)
		}
	}
	in, err := json.Marshal(map[string]string{"description": "Make the web versions", "command": `mkdir web; echo file,width,height,bytes > web/index.csv
for n in ` + strings.Join(names, " ") + `; do
  ffmpeg -nostdin -v error -i photos/$n.png -vf "scale='min(640,iw)':'min(640,ih)':force_original_aspect_ratio=decrease" -q:v 3 web/$n.jpg
  echo "$n.jpg,$(ffprobe -v error -show_entries stream=width,height -of csv=p=0 web/$n.jpg),$(stat -c %s web/$n.jpg)" >> web/index.csv
done`})
	if err != nil {
		panic(err) // strings always have a JSON form
	}
	return []call{{"Bash", string(in)}}
}
