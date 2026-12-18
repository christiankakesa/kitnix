// SPDX-License-Identifier: Apache-2.0

// Package app assembles the kx command registry shared by all three modes.
package app

import (
	"github.com/christiankakesa/kx/internal/audio"
	"github.com/christiankakesa/kx/internal/core"
	"github.com/christiankakesa/kx/internal/doctor"
	"github.com/christiankakesa/kx/internal/edit"
	"github.com/christiankakesa/kx/internal/httpget"
	"github.com/christiankakesa/kx/internal/img"
	"github.com/christiankakesa/kx/internal/mcpserver"
	"github.com/christiankakesa/kx/internal/query"
	"github.com/christiankakesa/kx/internal/read"
	"github.com/christiankakesa/kx/internal/run"
	"github.com/christiankakesa/kx/internal/script"
	"github.com/christiankakesa/kx/internal/search"
	"github.com/christiankakesa/kx/internal/svg"
	"github.com/christiankakesa/kx/internal/symbols"
	"github.com/christiankakesa/kx/internal/tree"
	"github.com/christiankakesa/kx/internal/video"
)

// Registry returns every kx command, in help order.
func Registry() *core.Registry {
	reg := core.NewRegistry(
		read.Command(),
		search.Command(),
		tree.Command(),
		edit.Command(),
		symbols.Command(),
		query.JSONCommand(),
		query.YAMLCommand(),
		query.CSVCommand(),
		httpget.Command(),
		img.Command(),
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
