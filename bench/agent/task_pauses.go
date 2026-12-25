// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Media: the long pauses of a recording with some background noise.

const pausesPrompt = `interview.wav is a recording of someone who speaks, with a little noise in the background.

Write pauses.csv with the header start,end and one row for each pause of more than 0.7 seconds, in order: when it starts and ends, in seconds, to a tenth of a second.`

const (
	pausesRate  = 16000
	pausesClose = 0.15 // seconds a right time may be off
)

type pause struct{ start, end float64 }

// speech is when the voice is there, from and to in seconds. The gaps between
// two are at most 0.45 s, or 1 s and more.
func speech() (parts []pause, length float64) {
	rng := rand.New(rand.NewSource(20261227))
	at := 0.6
	for range 60 {
		end := at + 0.8 + 2.6*rng.Float64()
		parts = append(parts, pause{at, end})
		if at = end + 0.15 + 0.3*rng.Float64(); rng.Intn(4) == 0 {
			at = end + 1 + 2*rng.Float64()
		}
	}
	return parts, parts[len(parts)-1].end + 0.5
}

func pauses() (ps []pause) {
	parts, _ := speech()
	for i, p := range parts[1:] {
		if gap := (pause{parts[i].end, p.start}); gap.end-gap.start > 0.7 {
			ps = append(ps, gap)
		}
	}
	return ps
}

func pausesCSV(ps []pause) string {
	var b strings.Builder
	b.WriteString("start,end\n")
	for _, p := range ps {
		fmt.Fprintf(&b, "%.2f,%.2f\n", p.start, p.end)
	}
	return b.String()
}

// pausesSetup writes syllables of a buzzing voice, at about -20 dBFS, over a
// noise with peaks of -43 dBFS. That is above the limit below which tools take a
// sound for silence when they are not told one (ffmpeg: -60 dB, kx: -50 dB).
// Higher peaks are cut off: a tool that looks at single samples would find them
// in a pause and split it.
func pausesSetup(_ context.Context, dir string) error {
	parts, length := speech()
	rng := rand.New(rand.NewSource(1))
	n := int(length * pausesRate)
	b := make([]byte, 44, 44+2*n)
	k, phase := 0, 0.0
	for i := range n {
		t := float64(i) / pausesRate
		for k < len(parts) && t > parts[k].end {
			k++
		}
		v := 0.0033 * max(-2.2, min(2.2, rng.NormFloat64()))
		if k < len(parts) && t >= parts[k].start {
			in := t - parts[k].start
			phase += 2 * math.Pi * (120 + 25*math.Sin(2*in)) / pausesRate
			loud := 0.18 + 0.1*math.Sin(2*math.Pi*4*in) // four syllables a second
			v += loud * (math.Sin(phase) + 0.5*math.Sin(2*phase) + 0.4*math.Sin(5*phase))
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(32767*max(-1, min(1, v)))))
	}
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1) // PCM
	binary.LittleEndian.PutUint16(b[22:], 1) // mono
	binary.LittleEndian.PutUint32(b[24:], pausesRate)
	binary.LittleEndian.PutUint32(b[28:], 2*pausesRate)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(len(b)-44))
	return os.WriteFile(filepath.Join(dir, "interview.wav"), b, 0o644)
}

func pausesCheck(_ context.Context, dir string) error {
	rows, err := readCSV(dir, "pauses.csv", "start,end")
	if err != nil {
		return err
	}
	want := pauses()
	if len(rows) != len(want) {
		return fmt.Errorf("%d pauses, want %d", len(rows), len(want))
	}
	for i, r := range rows {
		start, err1 := strconv.ParseFloat(strings.TrimSpace(r[0]), 64)
		end, err2 := strconv.ParseFloat(strings.TrimSpace(r[1]), 64)
		if err1 != nil || err2 != nil || !(math.Abs(start-want[i].start) <= pausesClose) || !(math.Abs(end-want[i].end) <= pausesClose) {
			return fmt.Errorf("pause %d is %q, want %.2f,%.2f", i+1, r, want[i].start, want[i].end)
		}
	}
	return nil
}
