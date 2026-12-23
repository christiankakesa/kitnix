// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package fsx

// Links is the number of names of a file, which is not looked up here.
func Links(string) int { return 1 }
