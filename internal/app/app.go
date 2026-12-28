// SPDX-License-Identifier: Apache-2.0

// Package app assembles the kx command registry shared by all three modes.
package app

import (
	"github.com/christiankakesa/kitnix/internal/audio"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/diff"
	"github.com/christiankakesa/kitnix/internal/doctor"
	"github.com/christiankakesa/kitnix/internal/edit"
	"github.com/christiankakesa/kitnix/internal/httpget"
	"github.com/christiankakesa/kitnix/internal/img"
	"github.com/christiankakesa/kitnix/internal/mcpserver"
	"github.com/christiankakesa/kitnix/internal/pdf"
	"github.com/christiankakesa/kitnix/internal/psd"
	"github.com/christiankakesa/kitnix/internal/query"
	"github.com/christiankakesa/kitnix/internal/read"
	"github.com/christiankakesa/kitnix/internal/run"
	"github.com/christiankakesa/kitnix/internal/script"
	"github.com/christiankakesa/kitnix/internal/search"
	"github.com/christiankakesa/kitnix/internal/svg"
	"github.com/christiankakesa/kitnix/internal/symbols"
	"github.com/christiankakesa/kitnix/internal/tree"
	"github.com/christiankakesa/kitnix/internal/video"
	"github.com/christiankakesa/kitnix/internal/ws"
)

// Registry returns every kx command, in help order.
func Registry() *core.Registry {
	reg := core.NewRegistry(
		read.Command(),
		search.Command(),
		tree.Command(),
		edit.Command(),
		diff.Command(),
		symbols.Command(),
		query.JSONCommand(),
		query.YAMLCommand(),
		query.CSVCommand(),
		pdf.Command(),
		httpget.Command(),
		ws.Command(),
		img.Command(),
		psd.Command(),
		video.Command(),
		audio.Command(),
		svg.Command(),
		run.Command(),
		doctor.Command(),
	)
	reg.Add(script.Command(reg))
	reg.Add(mcpserver.Command(reg))
	return reg
}
