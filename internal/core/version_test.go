// SPDX-License-Identifier: Apache-2.0

package core

import (
	"runtime/debug"
	"testing"
)

func TestModuleVersion(t *testing.T) {
	host := debug.Module{Path: "example.com/host", Version: "v3.2.1"}
	for _, tt := range []struct {
		name string
		info debug.BuildInfo
		want string
	}{
		{"moduleVersion_kx_is_that_of_the_program", debug.BuildInfo{Main: debug.Module{Path: modulePath, Version: "v0.9.0"}}, "v0.9.0"},
		{"moduleVersion_kx_built_in_its_folder_is_unknown", debug.BuildInfo{Main: debug.Module{Path: modulePath, Version: "(devel)"}}, ""},
		{"moduleVersion_in_a_host_is_that_of_the_module", debug.BuildInfo{Main: host, Deps: []*debug.Module{
			{Path: "example.com/other", Version: "v1.0.0"}, {Path: modulePath, Version: "v0.10.0"}}}, "v0.10.0"},
		{"moduleVersion_of_a_replaced_module", debug.BuildInfo{Main: host, Deps: []*debug.Module{
			{Path: modulePath, Version: "v0.10.0", Replace: &debug.Module{Path: "example.com/fork", Version: "v0.10.1"}}}}, "v0.10.1"},
		{"moduleVersion_of_a_local_copy_is_unknown", debug.BuildInfo{Main: host, Deps: []*debug.Module{
			{Path: modulePath, Version: "v0.10.0", Replace: &debug.Module{Path: "../kitnix"}}}}, ""},
		{"moduleVersion_without_the_module_is_unknown", debug.BuildInfo{Main: host}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := moduleVersion(&tt.info); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
