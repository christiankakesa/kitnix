// SPDX-License-Identifier: Apache-2.0

package ws

import (
	"encoding/json"
	"fmt"
	"sync/atomic"

	"github.com/christiankakesa/kitnix/internal/core"
)

// turns is the order of --wait: a message is sent when the reply to the one
// before it is there. The goroutine that sends calls send and, but for the last
// message, wait; the one that receives calls got with each message.
type turns struct {
	ids     []any         // of the messages to send: a string, a json.Number, or nil for none
	open    atomic.Int64  // the message whose reply is not there yet, or -1
	replied chan struct{} // the reply to the message sent is there
	quit    chan struct{} // closed when nothing more is to be sent
	refused string        // the error reply that ended the turns, or ""
}

func newTurns(send []string) (*turns, error) {
	t := &turns{ids: make([]any, len(send)), replied: make(chan struct{}, 1), quit: make(chan struct{})}
	t.open.Store(-1)
	some := false
	for i, s := range send {
		v, _ := decode(message{data: []byte(s)})
		t.ids[i] = idOf(v)
		some = some || t.ids[i] != nil
	}
	if !some {
		return nil, core.UsageErr(`give the messages an id, e.g. -s '{"id":1,"method":"…"}'; the reply is the message with the same id`, "--wait needs a --send with an id")
	}
	return t, nil
}

// idOf returns the id of a decoded message that is an object with one, or nil.
func idOf(v any) any {
	o, _ := v.(map[string]any)
	switch id := o["id"].(type) {
	case string, json.Number:
		return id
	}
	return nil
}

func (t *turns) last() int { return len(t.ids) - 1 }

// send notes that message i goes out now.
func (t *turns) send(i int) {
	if t.ids[i] != nil {
		t.open.Store(int64(i))
	}
}

// wait returns when the message after i can be sent; false: never.
func (t *turns) wait(i int) bool {
	if t.ids[i] == nil {
		return true
	}
	select {
	case <-t.replied:
		return true
	case <-t.quit:
		return false
	}
}

// got looks at a message received, and reports whether the turns end with it:
// it is the last reply, or an error that the next message must not follow.
// Value decodes m.
func (t *turns) got(m message, value func() (any, bool)) bool {
	i := int(t.open.Load())
	if i < 0 {
		return false
	}
	v, _ := value()
	if idOf(v) != t.ids[i] {
		return false
	}
	o, _ := v.(map[string]any)
	if _, call := o["method"]; call {
		return false // a request of the server, which counts its own ids
	}
	t.open.Store(-1)
	if i == t.last() {
		return true
	}
	if isError(o["error"]) {
		t.refused = fmt.Sprintf("the reply to %s is an error: %s", t.name(i), core.ClipLine(m.text(), core.MaxLineRunes))
		return true
	}
	t.replied <- struct{}{}
	return false
}

// isError reports whether the error of a reply says there was one: some
// servers always send the key, with an empty value or 0.
func isError(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case json.Number:
		return v != "0"
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}

// missing names the reply that did not come; "" if none is open.
func (t *turns) missing() string {
	i := int(t.open.Load())
	if i < 0 {
		return ""
	}
	return "the reply to " + t.name(i)
}

func (t *turns) name(i int) string {
	return fmt.Sprintf("--send %d (id %v)", i+1, t.ids[i])
}
