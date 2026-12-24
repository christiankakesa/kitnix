// SPDX-License-Identifier: Apache-2.0

package search

import (
	"os"
	"testing"
	"time"
)

// A pipe that another reader waits on does not hold up a search.
func TestGivesTextWhileRead(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan struct{})
	go func() {
		defer close(read)
		_, _ = r.Read(make([]byte, 1))
	}()
	time.Sleep(200 * time.Millisecond) // for the read to wait
	start := time.Now()
	if givesText(r) {
		t.Error("an empty pipe has text")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("it took %s", took)
	}
	_ = w.Close()
	<-read
	_ = r.Close()
}
