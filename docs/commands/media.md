# Media: images, PSD, video, audio and SVG

`img`, `psd`, `svg` and most of `audio` need nothing else installed. `video` needs
ffmpeg: see [doctor](run.md#doctor).

## img

```sh
kx img info photo.jpg assets/                    # size, format, animation
kx img resize photo.jpg --max 1024 -o small.webp
kx img crop shot.png --rect 100,50,640,360 -o part.png
kx img convert logo.png -o logo.jpg
kx img stack a.png b.png c.png --cols 3 --max 1500 -o all.png
kx img compare before.png after.png -o diff.png
kx img sample shot.png --at 645,490 --rect 636,166,648,648
```

```console
$ kx img resize photo.jpg --max 30 -o small.png
ok small.png: PNG 20x30, 755 B
resized from photo.jpg: JPEG 60x40, YCbCr, EXIF orientation 6 (shown rotated 90° CW: 40x60), 1.0 KB
note: auto-rotated (EXIF orientation 6)
```

PNG, JPEG, GIF and WebP, both ways; the extension of `-o` picks the format.

- **JPEG:** the EXIF orientation is applied. Outputs carry no metadata (EXIF, ICC
  profiles).
- **WebP:** lossy by default (`-q`, transparency kept), or `--lossless`.
- **Animations:** a GIF keeps all its frames as GIF or WebP; PNG and JPEG get the
  first one. Animated WebP is read too, and written lossless.
- **stack:** images keep their own size, unless `--max` scales the whole result
  down. The space beside smaller images is transparent, or white in a JPEG.
- **Existing output:** unlike the other media commands, `img` replaces an existing
  `-o` file without asking. It needs `--force` only when `-o` is an input file.
- **Sizes for `resize`:** one of `--max N`, `--scale 0.5`, and `--width` or
  `--height`; with both of those, the image fits inside the box.

### compare: how much two images differ

```console
$ kx img compare a.png b.png --tolerance 2 -o diff.png
1 of 2400 pixels differs by more than 2 (under 0.1%), all inside 50,30,1,1
largest: R 223, G 207, B 191 (of 255), at 50,30
mean: R 0.26, G 0.0862, B 0.163; second - first: R +0.26, G +0.0862, B -0.00375
ok diff.png: PNG 60x40, 166 B (red: differs)
```

- The exit code is 0 when the images are the same and 1 when they differ.
- `--at x,y` says where the second image is in the first, as for a part of a
  screenshot. Without it, both must have the same size.
- `--rect` compares only that region, and `--outside` everything but one. All
  places are `x,y` or `x,y,width,height` in the first image.
- `--ignore '#FFFFFF'` skips the pixels that have exactly this colour in the
  second image, such as its background.
- `--tolerance N` counts a pixel only if a channel differs by more than N. Largest
  and mean are those of all compared pixels.
- `-o` writes a picture of the size of the first image: what differs is red, the
  rest a pale grey, paler still where nothing was compared.
- Transparency counts as a fourth channel, A, and a colour counts as much as its
  pixel is opaque: a colour that nobody sees makes no difference.
- Channels are compared with 8 bits, and a note says so for images with 16. Of an
  animation, only the first frame is compared.

### sample: the colours of one image

```console
$ kx img sample a.png --at 12,6 --rect 0,5,20,10 --rect '0,0,60,40=#1699B6'
a.png: PNG 60x40
12,6       #1699B6
0,5,20,10  mean #1B657B, saturation 69.0%, brightness 48.2%, luminance 14.6%
0,0,60,40  8.3% like #1699B6 (hue ±15°)
```

- `--at` and `--rect` can be repeated. With neither, the whole image is measured.
- Saturation and brightness are the mean of those of each pixel (HSV). Luminance
  is the light it gives off, from 0% for black to 100% for white, as in the
  contrast rules of WCAG.
- `=#RRGGBB` after a region gives the share of pixels like that colour, by the
  same rules as [video sample](#sample-a-region-over-time).
- In a mean, a pixel counts as much as it is opaque, and the opacity is named when
  it is not 100%. For the share of a colour, a pixel must be at least half opaque.

## psd

```sh
kx psd info hero.psd                             # the layers, back first
kx psd export hero.psd -o hero.png               # all visible layers
kx psd export hero.psd --layers 12,14:20 --crop -o head.png
```

```console
$ kx psd info hero.psd
hero.psd: 40x30, RGB, 8 bit, 6 layers in 1 group
1  Sketch  40x30 at 0,0  hidden
2  Body
3    Paint Layer 1  8x8 at 10,10
4    old eye  1x1 at 12,12  hidden
5    shade  8x4 at 10,10  multiply  60%
7  tail  20x5 at 30,20
8  glow  6x6 at 2,2  effects
note: kx does not draw: effects (layer 8)
```

- **Numbers:** a layer is chosen by its number, as names are often used twice. They
  are the places in the file, counted from the back. A group takes two, one at each
  end, so one number is missing after its last layer.
- **`--layers`:** a number alone means that layer, even a hidden one, or everything
  visible in that group. A range means the visible layers with these numbers, and
  nothing else. The output names the hidden ones that were left out.
- **What is chosen looks as if all other layers were hidden:** the opacity and the
  blend mode of its groups count, and a multiply layer alone looks like a normal
  one.
- **The canvas:** the picture has its size, unless `--crop` cuts it to what is
  painted. Then the output says where that was.
- **Checked:** when all visible layers are merged, the result is compared with the
  finished picture that the file stores. A note says how much differs, or that the
  file has none.
- An existing `-o` file is replaced only with `--force`. After a minute it stops;
  `--timeout` changes that.

It reads files with 8 bits per channel in RGB or greyscale, and draws the modes
normal, pass through, multiply, screen, overlay and colour dodge. Text, shapes and
smart objects come as the pixels stored for them. What it does not draw, it names:
effects, masks, clipping, adjustments and other blend modes, which are drawn as
normal.

### cut: a painting into named parts

```sh
kx psd cut hero.psd --guide strokes.txt --preview look.png          # look first
kx psd cut hero.psd --guide strokes.txt --preview look.png --rect 260,180,120,120 --force
kx psd cut hero.psd --guide strokes.txt -o parts/
kx psd cut hero.psd --guide guide.png --part 'tail=#0000FF' --part 'head=#FF0000' -o parts/
```

It merges the visible layers, or those of `--layers`, and gives each painted pixel to
one part: a mark on some of its pixels is enough. A part becomes a PNG of the size of
the canvas, named after it. The parts laid together are the merged picture again,
which kx checks each time. What was hidden behind another part stays empty.

**The guide** is one of these:

- **A text of strokes.** A stroke is a part, a width in pixels, and points in canvas
  coordinates:

  ```text
  parts tail chest head       # all parts, back first
  tail 12 807,171 814,357 786,571
  head 10 336,186 330,262     # the snout
  ```

- **A picture** of the size of the canvas, with a `--part name=#RRGGBB` for each part,
  back first. Only pixels of exactly that colour are marks, so soft edges and the
  painting under the marks do no harm.
- **A mask for a part**, with or without a guide: `--part head=head.png`. What is
  painted in it is the mark, or what is light if nothing in it is transparent.

**Which part gets a pixel:** the one whose mark is nearest on a way through the
painting. Crossing a painted line, or leaving one of the painter's groups, counts as a
longer way. The line between two parts goes to the one in front, so the order of the
parts matters.

**Working on it:** start with `--preview`, which shows each part in its colour. `--rect`
enlarges a region and adds coordinates, white borders and the strokes. Then correct the
strokes and look again. The notes name strokes that cross another part's, strokes with
no paint under them, and islands of paint that have no mark.

- **Small parts, such as an eye, need a mark of their own.**
- The files are written together or not at all. Existing ones are replaced only with
  `--force`.
- The canvas can have up to 16 megapixels.

### write: a PSD from pictures

```sh
kx psd write hero-parts.psd parts/tail.png parts/chest.png parts/head.png
```

The new file comes first, then the pictures, back first. Each becomes a layer that is
named after its file. This is for looking at the parts of a cut in a painting tool,
and for tools that import PSD only.

- **Order:** name the pictures one by one, as `parts/*.png` gives them by name. The
  output lists the layers back first.
- **Size:** all pictures have the size of the canvas, as `cut` writes them. A layer
  keeps only its painted part, at its place.
- **Exact:** `kx psd export` gives the same pixels again, for each layer and for all of
  them together. Pictures with 16 bits per channel are read as 8, and a note says so.
- The layers are plain: 8 bits per channel, RGB with transparency, no groups. Colour
  profiles are left out.
- An existing file is replaced only with `--force`, and never if it is one of the
  pictures.
- It stops after a minute, or after `--timeout`, but not in the middle of reading a
  picture.

## video

```sh
kx video probe talk.mp4                          # duration, streams, codecs
kx video sheet talk.mp4 -o sheet.jpg             # labelled frames in one image
kx video sheet talk.mp4 --from 1:30 --to 1:35 --every 250ms -o part.jpg
kx video sheet game.mp4 --count 6 --rect 0,0,240,60 -o bar.png  # a close-up
kx video frames talk.mp4 --every 5s -o frames/
kx video sample game.mp4 --every 250ms --rect 666,413,3,134=#1699B6 -o bar.csv
kx video cut talk.mp4 --from 1:00 --to 2:00 -o part.mp4
kx video convert screen.mov --max 720 -o small.mp4
kx video audio-extract talk.mp4                  # the track as it is, here talk.m4a
```

An agent cannot watch a video, but it can look at a `sheet`.

- **cut** copies the streams: fast and lossless, but it starts at the keyframe at
  or before `--from`, and says how much earlier. For an exact start, use
  `convert --from --to`, which encodes again. It writes one video or audio file: not
  `.m3u8` or `.mpd`, for which ffmpeg writes many, and not a picture.
- **convert** picks the codecs from the extension and from what your ffmpeg has:
  h264 through libx264, else mpeg4; VP9 or VP8 for `.webm`; one palette per GIF;
  audio to `.mp3`, `.wav`, `.flac`, `.ogg`, `.opus` or `.m4a`.
- **audio-extract** copies the first audio track into the format that holds it:
  AAC and ALAC in `.m4a`, MP3, Opus, Vorbis in `.ogg`, FLAC, PCM in `.wav`, the
  rest in `.mka`. If the format of `-o` cannot hold the track, it encodes again
  and says so. With several tracks, it names the one it took.
- **frames** and **sheet** take the first frame at or after each time, 200 frames
  at most per call. With `--rect x,y,w,h` they show only that part, cut from the
  full picture and enlarged a whole number of times to fit `--max`, so that
  every pixel stays sharp. A part larger than `--max` is reduced. The answer says
  which, and the sizes.

### sample: a region over time

`sample` measures parts of the picture at every step, in one pass, without
writing frames: how full a bar is, when a light turns on, when a screen
changes.

```console
$ kx video sample flip.mkv --every 250ms --rect '0,0,32,48=#FF0000' --rect 31,0,3,48
flip.mkv 64x48: 8 samples every 0.25s, 0:00.000 to 0:01.750
A 0,0,32,48: % of pixels like #FF0000 (hue ±15°)
B 31,0,3,48: mean colour
time               A       B
0:00.000        100% #FFAAAA
…
0:01.000          0% #AAAAFF
```

- `--rect x,y,w,h` is in the video's own pixels, as displayed. A frame from
  `frames --max` set to the video's width shows them; the default 640 px does not.
- `=#RRGGBB` gives the share of pixels like that colour: the same hue within 15°
  (`~N` changes it), and at least 60% of its saturation and brightness. A grey,
  white or black colour is matched on its RGB values, within 32 (`~N`).
  Without a colour, the region's mean colour is shown.
- Each sample is the first frame at or after its time, as in `frames --at`.
- Up to 100,000 samples and 26 regions per call. `-o samples.csv` writes every
  row once; then query it with `kx csv`. Without `-o`, each page decodes the
  video again.

`video`, `audio` and `svg` replace an existing output file only with `--force`.

## audio

```sh
kx audio info memo.mp3 sounds/                   # format, bit rate, duration, size
kx audio silence memo.mp3 --min 0.2
kx audio wave memo.mp3                           # levels as text
kx audio wave memo.mp3 -o wave.png               # or as an image
kx audio spectro memo.mp3 -o spectro.png
kx audio transcribe memo.mp3 --model ggml-base.bin --lang en
```

```console
$ kx audio wave memo.mp3 --size 48x2
memo.mp3: MP3, 129 kb/s, 44100 Hz, mono, 5.80 s, 91.9 KB
peak -6.5 dBFS, RMS -11.1 dBFS, loudness -10.8 LUFS
0:00.000 █████████████████························███████
0:02.900 ███████████████████████████····█████████████████
each mark is 60.4 ms of peak level: ▁ -60 dBFS to █ 0 dBFS, · quieter
```

- **Formats:** WAV, MP3, FLAC, Ogg Vorbis and Ogg Opus are decoded by kx. The
  others (AAC, M4A, WMA, audio in video files) go through ffmpeg, and the output
  says so.
- **info** lists the audio files below a folder by the end of their names, those that
  need ffmpeg too. Files that `.gitignore` covers are left out: name them one by one. So
  are [links that lead out](files.md#links) of the folder.
- **transcribe** runs whisper.cpp (`whisper-cli`), from any input. kx does not
  download models: pass `--model` or set `KX_WHISPER_MODEL`. For a long
  recording use `--from` and `--to`, because `--offset` runs whisper again.

## svg

```sh
kx svg render graph.svg --width 1200             # writes graph.png
kx svg render chart.svg -o chart.webp --background white
```

```console
$ kx svg render graph.svg --width 1200
ok graph.png: 1200x2973, 203.3 KB (from graph.svg, 150.67 x 373.33 px, scale 7.96)
```

kx draws SVG itself, with embedded fonts, so the result is the same on every
machine. What it could not draw is named in a `note:` line.

## Limits in detail

### Images

- Stills up to 100 megapixels, GIF input up to 400 megapixels of frames,
  animated WebP output up to 100 megapixels in all.
- `img info` reads only headers and block structure. It does not decode pixels.
- GIF output stores only what changed between frames, with each frame's exact
  colors when it has at most 255: GIF to GIF without resizing is pixel-exact
  (checked on 496 real GIFs). Files can still be larger than the source, because
  Go's LZW encoder is plain.
- Past 255 colors (after resizing), pixels map to the nearest color of the
  source palette, or, from a true-color image, to a fixed palette with dithering.
- WebP pictures, also those inside SVGs, are decoded with go-webp, whose colors
  match libwebp exactly. Animated WebP is pixel-identical to libwebp's decoder
  on the test files, partial transparency included.
- Frames are streamed and resized on all cores. On the development machine, a
  1200x700 recording of 628 frames takes 2 s, and a 640x360 animated WebP of 200
  frames becomes a GIF in 3.7 s.

### Video

- Each frame is one ffmpeg process, run in parallel. More than 200 frames is
  exit 8; a missing ffmpeg is exit 5.
- 10 minutes of AAC take 0.3 s with `audio-extract`, and 1.5 s with
  `convert -o x.mp3`.
- Paths go to ffmpeg as `file:` URLs, so names with `-`, `:` or `%` are plain
  files. Outputs are written under a temporary name, then renamed.

### Audio

- WAV can be PCM of 8, 16, 24 or 32 bits, float, or extensible.
- The Opus decoder is a port of libopus's fixed-point one; all 12 RFC conformance
  vectors pass. Surround up to 7.1 is read, ambisonics with a demixing matrix is
  not.
- MP3 times are exact when the file has a LAME or Xing header. Without one, the
  duration is an estimate from the bit rate ("about").
- Files are streamed, so length is not limited by memory. MP3 files are read
  whole, up to 1 GB.
- `silence` works on 10 ms windows: one is silent when its peak is under
  `--threshold`. Results match ffmpeg's silencedetect within 10 ms.
- Loudness is BS.1770-4 integrated (LUFS) and equals ffmpeg's ebur128 to the
  0.1 LU it prints. A full-scale 1 kHz sine reads -3.01 LUFS at any sample rate.
- The spectrogram has a logarithmic frequency axis and a 90 dB range.
- On the development machine, a 30-minute MP3 takes 1.4 s for `silence`, 2.1 s for
  `wave`, 2.8 s for `spectro`, and 2.7 s to prepare whisper's input. A 2-hour
  Opus file takes 10 s for `silence`.
- `transcribe` was checked with whisper.cpp 1.9.6 and ggml-base.bin: an 11 s
  sample takes about 1 s.

### SVG

- **Drawn:** paths, shapes, strokes (joins, caps, dashes, `vector-effect`),
  transforms, nested viewports, `use` and `symbol`, markers, linear and radial
  gradients, patterns, clip paths, masks, opacity groups, `data:` images.
- **CSS:** `<style>` with type, class, id, attribute, `:first-child` and
  `:last-child` selectors, combinators and `!important`.
- **Text:** `tspan`, `textPath`, `text-anchor`, baselines, `textLength`, kerning,
  decorations, letter and word spacing.
- **Filters:** blur, offset, flood, merge, composite, blend, color matrix and drop
  shadow.
- **Not drawn, and named in a `note:`:** `feTurbulence`, lighting and other filter
  primitives (the filter is skipped), CSS `filter:` functions, external images
  and files, SVG inside `<image>`, animation (the static frame is drawn), marker
  clipping, blend modes, vertical text, rotated glyphs. HTML in `foreignObject` becomes centered plain text, enough for
  Mermaid labels, else it is skipped.
- **Fonts:** three embedded families (serif, sans, mono, from Liberation Fonts),
  regular and bold; italic is slanted. Installed fonts are not used, and the
  `note:` (`fonts_replaced` with `--json`) names the fonts replaced by one with
  other letter widths. Scripts beyond Latin, Greek and Cyrillic,
  right-to-left text and complex shaping are not supported: missing characters
  are drawn as boxes and counted.
- **Accuracy:** Graphviz, Mermaid and chart-library output, icons and logos render
  as in resvg, the reference. Of 3,546 SVGs, drawn 160 px wide, 3,512 differ in
  under 1% of pixels and 2 in over 5% (a badge that looks the same, and an icon
  whose Arial text resvg sets in serif). A pixel counts as different when no
  resvg pixel within 1 px is within 40/255 per channel.
- **Size:** 25 megapixels of output, one million shapes drawn, one million
  characters in a text, two million dashes in a shape, 4000 elements and
  references inside each other (exit 8 past that) and 64 MB of input.
  `--timeout` is 1 minute by default (exit 6).
- **Memory:** about 35 bytes per output pixel, plus 16 for each group with opacity,
  a clip or a mask being drawn: about 900 MB at 25 megapixels. A 600-node
  Graphviz graph drawn 4000 px wide takes 1.4 s and 530 MB.
