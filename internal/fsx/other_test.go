// SPDX-License-Identifier: Apache-2.0

package fsx

import "testing"

func TestOtherComputer(t *testing.T) {
	t.Parallel()
	for volume, want := range map[string]bool{
		``: false, `C:`: false, `z:`: false, `\\?\C:`: false, `//?/C:`: false, `\\.\C:`: false, `\??\C:`: false,
		`\\?\Volume{26a21bda-a627-11d7-9931-806e6f6e6963}`: false, `\\.\NUL`: false, `\\.\nul`: false, `\\.\pipe`: false,
		`\\server\share`: true, `//server/share`: true, `\/server\share`: true, `\\localhost\C$`: true, `\\wsl.localhost\Ubuntu`: true,
		`\\?\UNC\server\share`: true, `//?/unc/server/share`: true, `\\.\UNC\server\share`: true, `\??\UNC\server\share`: true,
		`\\?\GLOBALROOT`: true, `\\.\Global`: true, `\\?\`: true, `\\.\C`: true, `\\.\CD`: true, `\\`: true,
	} {
		if got := OtherComputer(volume); got != want {
			t.Errorf("%s: %v, want %v", volume, got, want)
		}
	}
	if !SameVolume(`\\Server\Share`, `//server/share`) || SameVolume(`\\server\share`, `\\server\share2`) {
		t.Error("SameVolume")
	}
}
