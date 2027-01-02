// SPDX-License-Identifier: Apache-2.0

package video

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Info is what ffprobe says about a media file.
type Info struct {
	Path     string   `json:"path"`
	Format   string   `json:"format"` // ffprobe's long name, e.g. "QuickTime / MOV"
	Duration float64  `json:"duration_s"`
	Bytes    int64    `json:"bytes"`
	BitRate  int64    `json:"bit_rate,omitempty"`
	Streams  []Stream `json:"streams"`

	demuxer string // the names that ffmpeg has for the format, such as "matroska,webm"
	held    bool   // the call is held to the files that it has named
}

// Stream is one audio, video or subtitle stream.
type Stream struct {
	Index      int     `json:"index"`
	Type       string  `json:"type"`
	Codec      string  `json:"codec"`
	Profile    string  `json:"profile,omitempty"`
	Width      int     `json:"width,omitempty"`
	Height     int     `json:"height,omitempty"`
	FPS        float64 `json:"fps,omitempty"`
	PixFmt     string  `json:"pix_fmt,omitempty"`
	Rotation   int     `json:"rotation,omitempty"` // degrees; players turn the picture
	SampleRate int     `json:"sample_rate,omitempty"`
	Channels   int     `json:"channels,omitempty"`
	Layout     string  `json:"layout,omitempty"`
	BitRate    int64   `json:"bit_rate,omitempty"`
	Language   string  `json:"language,omitempty"`
	Duration   float64 `json:"duration_s,omitempty"`
}

// ffprobe's JSON, the fields kx uses.
type probeJSON struct {
	Streams []struct {
		Index        int    `json:"index"`
		CodecName    string `json:"codec_name"`
		CodecType    string `json:"codec_type"`
		Profile      string `json:"profile"`
		Width        int    `json:"width"`
		Height       int    `json:"height"`
		PixFmt       string `json:"pix_fmt"`
		AvgFrameRate string `json:"avg_frame_rate"`
		RFrameRate   string `json:"r_frame_rate"`
		SampleRate   string `json:"sample_rate"`
		Channels     int    `json:"channels"`
		Layout       string `json:"channel_layout"`
		BitRate      string `json:"bit_rate"`
		Duration     string `json:"duration"`
		Tags         struct {
			Language string `json:"language"`
			Rotate   string `json:"rotate"`
		} `json:"tags"`
		SideData []struct {
			Rotation *float64 `json:"rotation"`
		} `json:"side_data_list"`
		Disposition struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
	} `json:"streams"`
	Format struct {
		FormatName string `json:"format_name"`
		FormatLong string `json:"format_long_name"`
		Duration   string `json:"duration"`
		Size       string `json:"size"`
		BitRate    string `json:"bit_rate"`
	} `json:"format"`
}

// Probe runs ffprobe on path. display is the name used in messages. For a gate that holds, a list of
// other files is an error, such as a playlist: nobody was told of what is in it.
func Probe(ctx context.Context, g *gate.Gate, path, display string) (*Info, error) {
	ffprobe, err := findTool(g, exttool.FFprobe)
	if err != nil {
		return nil, err
	}
	if path, err = g.PathFor(path); err != nil {
		return nil, core.PathErr(display, err)
	}
	input := probeArgs(path)
	if len(input) > 2 && len(fileArg(path)) > maxPattern {
		return nil, core.Errf(core.ExitPrecondition, "copy it to a shorter path, or to one without %", "%s: the path is too long for ffmpeg, which takes the %% in it for a pattern", display)
	}
	args := input
	if g.Held() {
		if moreBeside(path) {
			return nil, core.Errf(core.ExitPrecondition, "give it another extension", "%s: ffmpeg would open other files beside it, because of its name", display)
		}
		args = onlyThis(input)
	}
	out, err := runTool(ctx, g, ffprobe, 30*time.Second, json.Valid, append([]string{"-v", "error", "-of", "json", "-show_format", "-show_streams"}, args...)...)
	if errors.Is(err, errNotOneFile) {
		return nil, Refusal(g, display, notOneFile)
	}
	if err != nil {
		var ke *core.Error
		if errors.As(err, &ke) && ke.Code == core.ExitFailed {
			why := strings.TrimPrefix(ke.Msg, filepath.Base(ffprobe)+" failed: ")
			why = strings.TrimPrefix(why, fileArg(path)+": ") // the path is already in the message
			return nil, core.Errf(core.ExitPrecondition, "", "%s: not a media file ffprobe can read (%s)", display, why)
		}
		return nil, err
	}
	info, err := parseProbe(out, display)
	if err == nil {
		info.held = g.Held()
	}
	if err == nil && len(input) > 2 && info.demuxer == "image2" && (info.Video() == nil || info.Video().Width == 0) {
		// With a pattern in the path, ffprobe goes by the extension only. ffmpeg would then read
		// the file as that kind of picture: version 6 takes all memory for a wrong .jxl.
		return nil, core.Errf(core.ExitPrecondition, "give it the extension of what it is, or a path without %", "%s: ffprobe finds no size, so it is not the kind of picture that its extension says, or one that this ffmpeg cannot read", display)
	}
	return info, err
}

// parseProbe reads `ffprobe -of json -show_format -show_streams` output.
func parseProbe(out []byte, display string) (*Info, error) {
	var pj probeJSON
	if err := json.Unmarshal(out, &pj); err != nil {
		return nil, core.Errf(core.ExitInternal, "", "cannot read ffprobe output: %v", err)
	}
	if pj.Format.FormatLong == "" && len(pj.Streams) == 0 {
		return nil, core.Errf(core.ExitPrecondition, "", "%s: not a media file ffprobe can read", display)
	}
	info := &Info{Path: display, Format: pj.Format.FormatLong, Duration: atof(pj.Format.Duration),
		Bytes: int64(atof(pj.Format.Size)), BitRate: int64(atof(pj.Format.BitRate)), demuxer: pj.Format.FormatName}
	for _, s := range pj.Streams {
		st := Stream{Index: s.Index, Type: s.CodecType, Codec: s.CodecName, BitRate: int64(atof(s.BitRate)),
			Language: s.Tags.Language, Duration: atof(s.Duration)}
		if st.Language == "und" {
			st.Language = ""
		}
		if s.Profile != "" && !strings.EqualFold(s.Profile, "unknown") {
			st.Profile = s.Profile
		}
		switch s.CodecType {
		case "video":
			if s.Disposition.AttachedPic == 1 {
				st.Type = "cover"
			}
			st.Width, st.Height, st.PixFmt = s.Width, s.Height, s.PixFmt
			st.FPS = rate(s.AvgFrameRate)
			if st.FPS == 0 {
				st.FPS = rate(s.RFrameRate)
			}
			for _, sd := range s.SideData {
				if sd.Rotation != nil {
					st.Rotation = int(*sd.Rotation)
				}
			}
			if st.Rotation == 0 && s.Tags.Rotate != "" {
				st.Rotation, _ = strconv.Atoi(s.Tags.Rotate)
			}
		case "audio":
			st.SampleRate, _ = strconv.Atoi(s.SampleRate)
			st.Channels, st.Layout = s.Channels, s.Layout
		}
		info.Streams = append(info.Streams, st)
	}
	return info, nil
}

func atof(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

// rate reads "30000/1001" as 29.97.
func rate(s string) float64 {
	a, b, ok := strings.Cut(s, "/")
	if !ok {
		return atof(s)
	}
	if d := atof(b); d != 0 {
		return atof(a) / d
	}
	return 0
}

// Video returns the first real video stream (not cover art).
func (in *Info) Video() *Stream {
	for i := range in.Streams {
		if in.Streams[i].Type == "video" {
			return &in.Streams[i]
		}
	}
	return nil
}

// displayed is the size of the picture as players show it, turned if the
// stream says so; 0, 0 if it is not known.
func (in *Info) displayed() (w, h int) {
	v := in.Video()
	if v == nil {
		return 0, 0
	}
	if v.Rotation%180 != 0 {
		return v.Height, v.Width
	}
	return v.Width, v.Height
}

// Audio returns the first audio stream.
func (in *Info) Audio() *Stream {
	for i := range in.Streams {
		if in.Streams[i].Type == "audio" {
			return &in.Streams[i]
		}
	}
	return nil
}

func (in *Info) count(typ string) int {
	n := 0
	for _, s := range in.Streams {
		if s.Type == typ {
			n++
		}
	}
	return n
}

// HasAudio reports an audio stream.
func (in *Info) HasAudio() bool {
	for _, s := range in.Streams {
		if s.Type == "audio" {
			return true
		}
	}
	return false
}

// Lines describes the file in one line plus one per stream.
func (in *Info) Lines() []string {
	head := fmt.Sprintf("%s: %s, %s, %s", in.Path, in.Format, seconds(in.Duration), fsx.HumanSize(in.Bytes))
	if in.BitRate > 0 {
		head += ", " + kbps(in.BitRate)
	}
	lines := []string{head}
	for _, s := range in.Streams {
		lines = append(lines, "  "+s.line())
	}
	return lines
}

func (s Stream) line() string {
	parts := []string{fmt.Sprintf("#%d %s %s", s.Index, s.Type, s.Codec)}
	if s.Profile != "" {
		parts[0] += " (" + s.Profile + ")"
	}
	switch s.Type {
	case "video", "cover":
		if s.Width > 0 {
			parts[0] += fmt.Sprintf(" %dx%d", s.Width, s.Height)
		}
		if s.FPS > 0 && s.Type == "video" {
			parts = append(parts, strconv.FormatFloat(math.Round(s.FPS*100)/100, 'f', -1, 64)+" fps")
		}
		if s.PixFmt != "" {
			parts = append(parts, s.PixFmt)
		}
		if s.Rotation != 0 {
			parts = append(parts, fmt.Sprintf("rotated %d° (players turn it)", s.Rotation))
		}
	case "audio":
		if s.SampleRate > 0 {
			parts = append(parts, fmt.Sprintf("%d Hz", s.SampleRate))
		}
		if s.Layout != "" {
			parts = append(parts, s.Layout)
		} else if s.Channels > 0 {
			parts = append(parts, fmt.Sprintf("%d ch", s.Channels))
		}
	}
	if s.BitRate > 0 {
		parts = append(parts, kbps(s.BitRate))
	}
	if s.Language != "" {
		parts = append(parts, "lang "+s.Language)
	}
	return strings.Join(parts, ", ")
}

func seconds(s float64) string {
	if s >= 60 {
		return fmt.Sprintf("%.2f s (%s)", s, clock(s))
	}
	return fmt.Sprintf("%.2f s", s)
}

func kbps(b int64) string { return fmt.Sprintf("%d kb/s", (b+500)/1000) }
