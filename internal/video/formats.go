// SPDX-License-Identifier: Apache-2.0

package video

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// oneFileFormats are the readers of ffmpeg that open no file but the one that they are given. It
// goes by what is in a file, and not by its name: a text with the name a.mp4 can be a list of others.
// Those that are left out, found in the source of libavformat on 2027-01-01 at c6fb622:
//
//   - hls, dash, concat and imf are lists of other files. On Windows, one of these can be on another
//     computer, which then gets the name and a hash of the password of the user.
//   - vobsub and mlv look for more files beside the first. So does image2 for a file .y: see moreBeside.
//   - avisynth and vapoursynth run scripts.
//   - rtp, rtsp, sap and sdp connect to servers; dvdvideo, lavfi and the devices read no file.
//   - webm_dash_manifest is a part of dash.
//
// mov can name other files, too, and does not open them without an option. A reader that is not in this
// list, since it is newer, is not used for a held call: see Probe.
var oneFileFormats = strings.Join(strings.Fields(`
	3dostr 4xm aa aac aax ac3 ac4 ace acm act adf adp ads adx aea afc aiff aix alaw alias_pix alp amr amrnb amrwb anm apac apc ape
	apm apng aptx aptx_hd apv aqtitle argo_asf argo_brp argo_cvg asf asf_o ass ast astc au av1 avi avr avs avs2 avs3 bethsoftvid bfi
	bfstm bin bink binka bit bitpacked bmp_pipe bmv boa bonk brender_pix brstm c93 caf cavsvideo cdg cdxl cine codec2 codec2raw
	cri_pipe data daud dcstr dds_pipe derf dfa dfpwm dhav dirac dnxhd dpx_pipe dra ds2 dsf dsicin dss dts dtshd dv dvbsub dvbtxt dxa
	ea ea_cdata eac3 epaf evc exr_pipe f32be f32le f64be f64le ffmetadata film_cpk filmstrip fits flac flic flv frm fsb fwse g722
	g723_1 g726 g726le g728 g729 gdv gem_pipe genh gif gif_pipe gsm gxf h261 h263 h264 hca hcom hdr_pipe hevc hnm hxvs iamf ico idcin
	idf iff ifv ilbc image2 image2pipe ingenient ipmovie ipu ircam iss iv8 ivf ivr j2k_pipe jacosub jpeg_mpf jpeg_pipe jpegls_pipe
	jpegxl_anim jpegxl_pipe jpegxs_pipe jv ktx kux kvag laf lc3 lcevc libgme libmodplug libopenmpt live_flv lmlm4 loas lrc luodat lvf lxf
	m4v matroska mca mcc mgsts microdvd mjpeg mjpeg_2000 mlp mm mmf mods moflex mov mp3 mpc mpc8 mpeg mpegts mpegtsraw mpegvideo
	mpjpeg mpl2 mpsub msf msnwctcp msp mtaf mtv mulaw musx mv mvi mvr mxf mxg nc nistsphere nsp nsv nut nuv obu ogg oma osq paf
	pam_pipe pbm_pipe pcx_pipe pdv pfm_pipe pgm_pipe pgmyuv_pipe pgx_pipe phm_pipe photocd_pipe pictor_pipe pjs pmp png_pipe pp_bnk
	ppm_pipe psd_pipe psxstr pva pvf qcp qdraw_pipe qoa qoi_pipe r3d rawvideo rcwt rdt realtext redspark rka rl2 rm roq rpl rsd rso rw2_pipe
	s16be s16le s24be s24le s32be s32le s337m s8 sacd sami sbc sbg scc scd sdns sdr2 sds sdx ser sga sgi_pipe shn siff simbiosis_imx
	sln smjpeg smk smush sol sox spdif srt stl subviewer subviewer1 sunrast_pipe sup svag svg_pipe svs swf tak tedcaptions thp
	tiertexseq tiff_pipe tmv truehd tta tty txd ty u16be u16le u24be u24le u32be u32le u8 usm v210 v210x vag vbn_pipe vc1 vc1test
	vidc vividas vivo vmd voc vpk vplayer vqf vvc w64 wady wav wavarc wc3movie webp_anim webp_pipe webvtt wsaud wsd wsvqa wtv wv wve
	xa xbin xbm_pipe xmd xmv xpm_pipe xvag xwd_pipe xwma yop yuv4mpegpipe
`), ",")

// notOneFile is what ffmpeg says when the list does not have the reader for a file. It has the beginning
// of the list, since the name of a file can be in the same output.
var notOneFile = "Format not on whitelist '" + oneFileFormats[:40]

var errNotOneFile = errors.New("ffmpeg takes this for a format that can open other files")

// Refusal returns the error for what ffmpeg or ffprobe has said, if it was held to the one file and that is of
// a kind for which it can open more. Otherwise it is nil. display is empty if the file is not known.
func Refusal(g *gate.Gate, display, said string) error {
	if !g.Held() || !strings.Contains(said, notOneFile) {
		return nil
	}
	if display == "" {
		display = "the file"
	}
	return &core.Error{Code: core.ExitPrecondition, Msg: display + ": it is a playlist, or of another kind for which ffmpeg can open more files",
		Next: "name the media files themselves", Err: errNotOneFile}
}

// moreBeside reports whether ffmpeg takes the file for one part of a picture, and opens those beside
// it: a.U and a.V for a.Y.
func moreBeside(path string) bool { return strings.EqualFold(filepath.Ext(path), ".y") }

// onlyThis adds the option that holds ffmpeg to the file in input, for a call that is held to what it has named.
func onlyThis(input []string) []string {
	return append([]string{"-format_whitelist", oneFileFormats}, input...)
}
