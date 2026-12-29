// SPDX-License-Identifier: Apache-2.0 AND MIT

// A Go port of src/scanner.c of tree-sitter-blood, Copyright (c) 2026 Anomaly
// (MIT, see LICENSE). Keep it in step with the commit pinned in ci/blood-grammar.sh.

package blood

import ts "github.com/odvcencio/gotreesitter"

// The external tokens, in the order of the grammar's "externals".
const (
	stringContent = iota // text of "...", up to `"`, `\` or `$`
	rawString            // r"...", r#"..."#
	noNLLBracket         // `[` on the same line as what it indexes
	noNLLParen           // `(` on the same line as what it calls
	memberDot            // `.` that continues a path
	noPostfixOpen        // never emitted: after `assert`, `fail`, `try`, `defer`
	noDetachedDot        // never emitted: after `assert` and `fail`
	noMemberDot          // never emitted: after `try`
	errorSentinel        // never emitted: valid only during error recovery
)

// scanner keeps no state between tokens.
type scanner struct{ symbols []ts.Symbol }

func (scanner) Create() any               { return nil } // any-ok: ts.ExternalScanner
func (scanner) Destroy(any)               {}             // any-ok: ts.ExternalScanner
func (scanner) Serialize(any, []byte) int { return 0 }   // any-ok: ts.ExternalScanner
func (scanner) Deserialize(any, []byte)   {}             // any-ok: ts.ExternalScanner

// any-ok: ts.ExternalScanner
func (s scanner) Scan(_ any, l *ts.ExternalLexer, valid []bool) bool {
	if valid[errorSentinel] {
		return false
	}
	if valid[stringContent] {
		if l.EOF() || isStringStop(l.Lookahead()) {
			return false
		}
		for !l.EOF() && !isStringStop(l.Lookahead()) {
			l.Advance(false)
		}
		return s.emit(l, stringContent)
	}
	if !valid[rawString] && !valid[noNLLBracket] && !valid[noNLLParen] && !valid[memberDot] {
		return false
	}

	newline, space := false, false
	for !l.EOF() && (isNewline(l.Lookahead()) || isSpace(l.Lookahead())) {
		if isNewline(l.Lookahead()) {
			newline = true
		} else {
			space = true
		}
		l.Advance(true)
	}
	if l.EOF() {
		return false
	}

	next := l.Lookahead()
	switch {
	case valid[rawString] && next == 'r':
		return s.scanRaw(l)
	case next == '[' && valid[noNLLBracket] && !valid[noPostfixOpen] && !newline:
		l.Advance(false)
		return s.emit(l, noNLLBracket)
	case next == '(' && valid[noNLLParen] && !valid[noPostfixOpen] && !newline:
		l.Advance(false)
		return s.emit(l, noNLLParen)
	case next == '.' && valid[memberDot] && !valid[noMemberDot] && (!valid[noDetachedDot] || !space):
		l.Advance(false)
		l.MarkEnd()
		if !l.EOF() && l.Lookahead() == '.' {
			return false // `..`, `..=`, `...`
		}
		// On a new line, `.Some` and `.{` start an expression of their own.
		if newline {
			if c := peekToken(l); c >= 'A' && c <= 'Z' || c == '{' {
				return false
			}
		}
		l.SetResultSymbol(s.symbols[memberDot])
		return true
	}
	return false
}

// emit ends the token here.
func (s scanner) emit(l *ts.ExternalLexer, token int) bool {
	l.MarkEnd()
	l.SetResultSymbol(s.symbols[token])
	return true
}

func (s scanner) scanRaw(l *ts.ExternalLexer) bool {
	l.Advance(false) // r
	hashes := 0
	for !l.EOF() && l.Lookahead() == '#' {
		hashes++
		l.Advance(false)
	}
	if l.EOF() || l.Lookahead() != '"' {
		return false
	}
	l.Advance(false)
	for !l.EOF() {
		if l.Lookahead() != '"' {
			l.Advance(false)
			continue
		}
		l.Advance(false)
		n := 0
		for n < hashes && !l.EOF() && l.Lookahead() == '#' {
			n++
			l.Advance(false)
		}
		if n == hashes {
			return s.emit(l, rawString)
		}
	}
	return false
}

// peekToken returns the first character after blanks and line comments, or 0
// at the end of the file. The token's end must already be marked.
func peekToken(l *ts.ExternalLexer) rune {
	for !l.EOF() {
		switch c := l.Lookahead(); {
		case isSpace(c) || isNewline(c):
			l.Advance(false)
		case c == '/':
			l.Advance(false)
			if l.EOF() || l.Lookahead() != '/' {
				return '/'
			}
			for !l.EOF() && !isNewline(l.Lookahead()) {
				l.Advance(false)
			}
		default:
			return c
		}
	}
	return 0
}

func isNewline(c rune) bool { return c == '\n' || c == '\r' }

func isSpace(c rune) bool {
	switch c {
	case ' ', '\t', '\v', '\f', 0xFEFF, 0x2060, 0x200B:
		return true
	}
	return false
}

func isStringStop(c rune) bool { return c == '"' || c == '\\' || c == '$' }
