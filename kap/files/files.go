// SPDX-License-Identifier: Apache-2.0

// Package files has the tools for text files: read, search, tree, edit and diff.
package files

import (
	"github.com/christiankakesa/kitnix/internal/aspect"
	"github.com/christiankakesa/kitnix/internal/diff"
	"github.com/christiankakesa/kitnix/internal/edit"
	"github.com/christiankakesa/kitnix/internal/read"
	"github.com/christiankakesa/kitnix/internal/search"
	"github.com/christiankakesa/kitnix/internal/tree"
	"github.com/christiankakesa/kitnix/kap"
)

// All returns read, search, tree, edit and diff. Only edit writes files.
func All() kap.Aspect {
	return aspect.New(read.Command(), search.Command(), tree.Command(), edit.Command(), diff.Command()).(kap.Aspect)
}
