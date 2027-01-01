// SPDX-License-Identifier: Apache-2.0

// Package run has the tool that starts programs.
package run

import (
	"github.com/christiankakesa/kitnix/internal/aspect"
	"github.com/christiankakesa/kitnix/internal/run"
	"github.com/christiankakesa/kitnix/kap"
)

// All returns run. It starts any program that the Check of the host allows, with the
// environment in kap.Options: read there what the Check can know of a program, and what not.
func All() kap.Aspect { return aspect.New(run.Command()).(kap.Aspect) }
