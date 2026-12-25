// SPDX-License-Identifier: Apache-2.0

package main

import "context"

// Control: write code from a specification, in an empty module. There is
// nothing to read, search or measure for kx.

const schedulePrompt = `SPEC.md describes a function. Write it in schedule.go, in this Go module, with tests in schedule_test.go. Use the standard library only.`

func scheduleFiles() map[string]string {
	return map[string]string{"go.mod": "module example.com/schedule\n\ngo 1.24\n", "SPEC.md": embedded("schedule/SPEC.md")}
}

func scheduleSetup(_ context.Context, dir string) error { return writeFiles(dir, scheduleFiles()) }

func scheduleCheck(ctx context.Context, dir string) error {
	if err := unchanged(dir, scheduleFiles(), "SPEC.md", "go.mod"); err != nil {
		return err
	}
	if err := writeFiles(dir, map[string]string{"hidden_test.go": embedded("schedule/hidden.go")}); err != nil {
		return err
	}
	return goTest(ctx, dir)
}
