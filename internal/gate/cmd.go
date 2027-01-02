// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"bytes"
	"errors"
	"os/exec"
)

// Cmd is an exec.Cmd whose Cancel also ends what the program has started. What it leaves
// running when it ends by itself stays. All the methods of exec.Cmd that start it or wait for it
// are here: those below would not have this.
type Cmd struct {
	*exec.Cmd
	tree *tree // nil: Cancel ends the program only
}

// Start is exec.Cmd.Start.
func (c *Cmd) Start() error {
	if c.tree == nil {
		return c.Cmd.Start()
	}
	return c.tree.start(c.Cmd)
}

// Wait is exec.Cmd.Wait.
func (c *Cmd) Wait() error {
	err := c.Cmd.Wait()
	if c.tree != nil {
		c.tree.close()
	}
	return err
}

// LeftBehind reports whether the program has ended well, and err, which is from Wait or Run, only
// says that something it had started still held its output after WaitDelay.
func (c *Cmd) LeftBehind(err error) bool { return errors.Is(err, exec.ErrWaitDelay) }

// Run is exec.Cmd.Run.
func (c *Cmd) Run() error {
	if err := c.Start(); err != nil {
		return err
	}
	return c.Wait()
}

// Output is exec.Cmd.Output, without the standard error in the error. It takes the place of a
// Stdout that is already set.
func (c *Cmd) Output() ([]byte, error) {
	var out bytes.Buffer
	c.Stdout = &out
	err := c.Run()
	return out.Bytes(), err
}

// CombinedOutput is exec.Cmd.CombinedOutput. It takes the place of what is already set.
func (c *Cmd) CombinedOutput() ([]byte, error) {
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	return out.Bytes(), err
}
