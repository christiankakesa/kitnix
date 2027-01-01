// SPDX-License-Identifier: Apache-2.0

// Package data has the tools for data, in files and on the web: json, yaml, csv, pdf, http and ws.
package data

import (
	"github.com/christiankakesa/kitnix/internal/aspect"
	"github.com/christiankakesa/kitnix/internal/httpget"
	"github.com/christiankakesa/kitnix/internal/pdf"
	"github.com/christiankakesa/kitnix/internal/query"
	"github.com/christiankakesa/kitnix/internal/ws"
	"github.com/christiankakesa/kitnix/kap"
)

// All returns json, yaml, csv, pdf, http and ws. The last two connect to the servers that the
// Check of the host allows: read in the documentation of kap what it can know of them.
func All() kap.Aspect {
	return aspect.New(query.JSONCommand(), query.YAMLCommand(), query.CSVCommand(), pdf.Command(), httpget.Command(), ws.Command()).(kap.Aspect)
}
