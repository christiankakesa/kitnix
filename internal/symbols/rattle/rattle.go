// SPDX-License-Identifier: Apache-2.0

// Package rattle is the tree-sitter grammar of the Rattle language
// (https://github.com/anthropics/rattle), which gotreesitter does not ship.
//
// The parse tables (rattle.bin, lexstates_gen.go) come from
// https://github.com/fakhrul62/tree-sitter-rattle, Apache-2.0, Copyright 2026
// Md. Fakhrul Alam Shuvo, which is built on tree-sitter-rust, MIT, Copyright
// (c) 2017 Maxim Sokolov (see LICENSE, NOTICE and LICENSE.rust).
// `make rattle-grammar` rebuilds them from the commit pinned in
// ci/rattle-grammar.sh.
package rattle

import (
	_ "embed"
	"fmt"
	"sync"

	ts "github.com/odvcencio/gotreesitter"
	grammarruntime "github.com/odvcencio/gotreesitter/grammars/runtime"
)

//go:embed rattle.bin
var blob []byte

var load = sync.OnceValue(func() *ts.Language {
	// Not ts.LoadLanguage: it leaves out repairs of the tables that comments need.
	l, err := grammarruntime.LoadLanguage("rattle", blob)
	if err != nil {
		panic(fmt.Sprintf("kx bug: Rattle grammar: %v", err))
	}
	// Rattle's scanner is that of Rust, unchanged.
	l.ExternalScanner = grammarruntime.RustExternalScanner{}.ExternalScannerForLanguage(l)
	l.ExternalLexStates = externalLexStates
	return l
})

// Language returns the grammar, loaded on first use.
func Language() *ts.Language { return load() }
