// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	_ "embed" // for the glyph list
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// glyphList is Adobe's list of the names of glyphs with what they stand for.
// Its licence, BSD-3-Clause, is in its header.
//
//go:embed glyphs/glyphlist.txt
var glyphList string

// dingbatList is the same for the font Zapf Dingbats, whose names are numbers.
//
//go:embed glyphs/zapfdingbats.txt
var dingbatList string

var dingbatNames = sync.OnceValue(func() map[string]string { return readNames(dingbatList) })

func readNames(list string) map[string]string {
	m := make(map[string]string, 4400)
	for line := range strings.Lines(list) {
		name, codes, ok := strings.Cut(strings.TrimSpace(line), ";")
		if !ok || strings.HasPrefix(name, "#") {
			continue
		}
		var s strings.Builder
		for c := range strings.FieldsSeq(codes) {
			if v, err := strconv.ParseUint(c, 16, 32); err == nil {
				s.WriteRune(rune(v))
			}
		}
		m[name] = s.String()
	}
	return m
}

var glyphNames = sync.OnceValue(func() map[string]string {
	m := readNames(glyphList)
	// Names of TeX that the list does not have.
	for name, s := range map[string]string{
		"dotlessj": "ȷ", "visiblespace": "␣", "mapsto": "↦", "angbracketleft": "⟨", "angbracketright": "⟩", "bardbl": "‖",
		"epsilon1": "ϵ", "rho1": "ϱ", "lscript": "ℓ", "star": "⋆", "openbullet": "◦", "nabla": "∇", "similarequal": "≃",
		"lessmuch": "≪", "greatermuch": "≫", "backslashbig": "\\", "slashbig": "/", "triangleright": "▷", "triangleleft": "◁",
		"parenleftbig": "(", "parenrightbig": ")", "bracketleftbig": "[", "bracketrightbig": "]", "summationdisplay": "∑",
		"summationtext": "∑", "integraldisplay": "∫", "integraltext": "∫", "productdisplay": "∏", "producttext": "∏",
		"perthousandzero": "0", "arrowhookright": "↪", "compwordmark": "", "cwm": "", ".notdef": "",
	} {
		if _, ok := m[name]; !ok {
			m[name] = s
		}
	}
	return m
})

// glyphText is what a glyph of that name stands for. ok is false if its name
// does not say so.
func glyphText(name string) (s string, ok bool) {
	names := glyphNames()
	if s, ok := names[name]; ok {
		return s, true
	}
	base, _, _ := strings.Cut(name, ".") // "a.alt"
	if base == "" {
		return "", false
	}
	for part := range strings.SplitSeq(base, "_") { // "f_i"
		v, ok := names[part]
		if !ok {
			v, ok = codedName(part)
		}
		if !ok {
			return "", false
		}
		s += v
	}
	return s, true
}

// codedName reads names such as uni20AC and u1F600.
func codedName(name string) (string, bool) {
	if rest, ok := strings.CutPrefix(name, "uni"); ok && len(rest) >= 4 && len(rest)%4 == 0 {
		var units []uint16
		for ; rest != ""; rest = rest[4:] {
			v, err := strconv.ParseUint(rest[:4], 16, 16)
			if err != nil {
				return "", false
			}
			units = append(units, uint16(v))
		}
		if s := utf16Text(units); !strings.ContainsRune(s, utf8.RuneError) {
			return s, true
		}
		return "", false
	}
	if rest, ok := strings.CutPrefix(name, "u"); ok && len(rest) >= 4 && len(rest) <= 6 {
		if v, err := strconv.ParseUint(rest, 16, 32); err == nil && utf8.ValidRune(rune(v)) {
			return string(rune(v)), true
		}
	}
	return "", false
}

// numberedName reads names such as a65 and c66, which some programs give to
// letters that are drawn: the number is the code of the letter. It is no more
// than a guess, as a font of symbols has such names too. In g67 the number often
// is the place in the font, which says nothing.
func numberedName(name string) (string, bool) {
	if len(name) < 3 || !strings.ContainsAny(name[:1], "aAcC") {
		return "", false
	}
	v, err := strconv.Atoi(name[1:])
	switch {
	case err != nil:
		return "", false
	case v > ' ' && v < 127:
		return string(rune(v)), true
	case v >= 0xc0 && v <= 0xfe && v != 0xd7 && v != 0xdf && v != 0xf7: // where the encodings in use agree
		return string(rune(v)), true
	}
	return "", false
}

// encoding is what each code of a font with one byte per letter stands for.
type encoding [256]string

// set gives the codes from first on a rune each. "\x00" is a
// code that stands for nothing.
func (e *encoding) set(first int, runes string) {
	for _, r := range runes {
		if r != 0 {
			e[first] = string(r)
		}
		first++
	}
}

func ascii() *encoding {
	var e encoding
	for c := ' '; c <= '~'; c++ {
		e[c] = string(c)
	}
	return &e
}

const no = "\x00"

var standardEncoding = sync.OnceValue(func() *encoding {
	e := ascii()
	e['\''], e['`'] = "’", "‘"
	e.set(0xa1, "¡¢£⁄¥ƒ§¤'“«‹›ﬁﬂ"+no+"–†‡·"+no+"¶•‚„”»…‰"+no+"¿"+no+"`´ˆ˜¯˘˙¨"+no+"˚¸"+no+"˝˛ˇ—")
	e.set(0xe1, "Æ"+no+"ª"+no+no+no+no+"ŁØŒº")
	e.set(0xf1, "æ"+no+no+no+"ı"+no+no+"łøœß")
	return e
})

var winEncoding = sync.OnceValue(func() *encoding {
	e := ascii()
	e.set(0x7f, "•€•‚ƒ„…†‡ˆ‰Š‹Œ•Ž••‘’“”•–—˜™š›œ•žŸ")
	for c := 0xa0; c < 256; c++ {
		e[c] = string(rune(c))
	}
	return e
})

var macEncoding = sync.OnceValue(func() *encoding {
	e := ascii()
	e.set(0x80, "ÄÅÇÉÑÖÜáàâäãåçéèêëíìîïñóòôöõúùûü†°¢£§•¶ß®©™´¨≠ÆØ∞±≤≥¥µ∂∑∏π∫ªºΩæø¿¡¬√ƒ≈∆«»…\u00a0ÀÃÕŒœ–—“”‘’÷◊ÿŸ⁄¤‹›ﬁﬂ‡·‚„‰ÂÊÁËÈÍÎÏÌÓÔ"+no+"ÒÚÛÙıˆ˜¯˘˙˚¸˝˛ˇ")
	return e
})

var symbolEncoding = sync.OnceValue(func() *encoding {
	var e encoding
	e.set(0x20, " !∀#∃%&∋()∗+,−./0123456789:;<=>?≅ΑΒΧΔΕΦΓΗΙϑΚΛΜΝΟΠΘΡΣΤΥςΩΞΨΖ[∴]⊥_"+no+"αβχδεφγηιϕκλμνοπθρστυϖωξψζ{|}∼")
	e.set(0xa0, "€ϒ′≤⁄∞ƒ♣♦♥♠↔←↑→↓°±″≥×∝∂•÷≠≡≈…│─↵ℵℑℜ℘⊗⊕∅∩∪⊃⊇⊄⊂⊆∈∉∠∇®©™∏√⋅¬∧∨⇔⇐⇑⇒⇓◊⟨®©™∑"+no+no+no+no+no+no+no+no+no+no+no+"⟩∫")
	return &e
})

var dingbatEncoding = sync.OnceValue(func() *encoding {
	var e encoding
	e[' '] = " "
	for c := 0x21; c < 0x7f; c++ {
		e[c] = string(rune(0x2700 + c - 0x20))
	}
	for c, r := range map[int]rune{0x25: '☎', 0x2a: '☛', 0x2b: '☞', 0x48: '★', 0x6c: '●', 0x6e: '■', 0x73: '▲', 0x74: '▼', 0x75: '◆', 0x77: '◗'} {
		e[c] = string(r)
	}
	e.set(0xa1, "❡❢❣❤❥❦❧♣♦♥♠①②③④⑤⑥⑦⑧⑨⑩❶❷❸❹❺❻❼❽❾❿➀➁➂➃➄➅➆➇➈➉➊➋➌➍➎➏➐➑➒➓➔→↔↕➘➙➚➛➜➝➞➟➠➡➢➣➤➥➦➧➨➩➪➫➬➭➮➯"+no+"➱➲➳➴➵➶➷➸➹➺➻➼➽➾")
	return &e
})

// cffStrings are the glyphs that a compact font names by a number alone, from
// number 1 on.
var cffStrings = sync.OnceValue(func() []string {
	out := []string{""}
	std := standardEncoding()
	for c := range 256 {
		if std[c] != "" {
			out = append(out, std[c])
		}
	}
	for _, r := range "¹¬µ™Ð½±Þ¼÷¦°þ¾²®−ð×³©ÁÂÄÀÅÃÇÉÊËÈÍÎÏÌÑÓÔÖÒÕŠÚÛÜÙÝŸŽáâäàåãçéêëèíîïìñóôöòõšúûüùýÿž" {
		out = append(out, string(r))
	}
	// Those of expert fonts: small capitals and figures of many kinds.
	return append(out, strings.Split("!|ˆ|$|$|&|´|(|)|‥|․|0|1|2|3|4|5|6|7|8|9|,|—|.|?|a|b|¢|d|e|i|l|m|n|o|r|s|t|ff|ffi|ffl|(|)|ˆ|-|`|"+
		"A|B|C|D|E|F|G|H|I|J|K|L|M|N|O|P|Q|R|S|T|U|V|W|X|Y|Z|₡|1|Rp|˜|¡|¢|Ł|Š|Ž|¨|˘|ˇ|˙|¯|‒|-|˛|˚|¸|¿|⅛|⅜|⅝|⅞|⅓|⅔|0|4|5|6|7|8|9|"+
		"0|1|2|3|4|5|6|7|8|9|¢|$|.|,|À|Á|Â|Ã|Ä|Å|Æ|Ç|È|É|Ê|Ë|Ì|Í|Î|Ï|Ð|Ñ|Ò|Ó|Ô|Õ|Ö|Œ|Ø|Ù|Ú|Û|Ü|Ý|Þ|Ÿ", "|")...)
})
