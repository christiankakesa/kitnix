// SPDX-License-Identifier: Apache-2.0

package ws

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/query"
)

// turns is the order of --wait: a message is sent when the one before it is
// done, which is when its reply is there and, with --wait-for, a message that
// its condition is true for. The goroutine that sends calls send and, but for
// the last message, wait; the one that receives calls got with each message.
type turns struct {
	ids     []any         // of the messages to send: a string, a json.Number, or nil for none
	conds   []*condition  // of --wait-for, or nil for none
	open    atomic.Int64  // the message sent that is not done yet, or -1
	done    chan struct{} // the message sent is done
	quit    chan struct{} // closed when nothing more is to be sent
	refused string        // the error reply that ended the turns, or ""

	// What came for the message seen. Only the goroutine that receives uses it.
	seen         int
	replied, met bool
}

// condition is the jq condition of one --wait-for.
type condition struct {
	src string
	met func(context.Context, any) bool
}

// newTurns checks the messages of --wait and the values of --wait-for.
func newTurns(send, waitFor []string) (*turns, error) {
	t := &turns{ids: make([]any, len(send)), conds: make([]*condition, len(send)), done: make(chan struct{}, 1), quit: make(chan struct{}), seen: -1}
	t.open.Store(-1)
	for _, v := range waitFor {
		n, src, _ := strings.Cut(v, "=")
		i, err := strconv.Atoi(strings.TrimSpace(n))
		switch {
		case err != nil || strings.TrimSpace(src) == "":
			return nil, core.UsageErr(`start with the number of the --send, e.g. --wait-for '2=.method == "Page.loadEventFired"'`, "bad --wait-for %s", core.Quote(v))
		case i < 1 || i > len(send):
			return nil, core.UsageErr("the first --send is number 1", "--wait-for %s: there is no --send %d", core.Quote(v), i)
		case t.conds[i-1] != nil:
			return nil, core.UsageErr("give one for each --send; jq has and, or", "--send %d has two --wait-for", i)
		}
		met, err := query.Matcher(src)
		if err != nil {
			return nil, err
		}
		t.conds[i-1] = &condition{src: src, met: met}
	}
	some := len(waitFor) > 0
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

// awaited reports whether something must come before message i is done.
func (t *turns) awaited(i int) bool { return t.ids[i] != nil || t.conds[i] != nil }

// send notes that message i goes out now.
func (t *turns) send(i int) {
	if t.awaited(i) {
		t.open.Store(int64(i))
	}
}

// wait returns when the message after i can be sent; false: never.
func (t *turns) wait(i int) bool {
	if !t.awaited(i) {
		return true
	}
	select {
	case <-t.done:
		return true
	case <-t.quit:
		return false
	}
}

// got looks at a message received, and reports whether the turns end with it:
// the last message is done, or a reply is an error that nothing must follow.
// Value decodes m.
func (t *turns) got(ctx context.Context, m message, value func() (any, bool)) bool {
	i := int(t.open.Load())
	if i < 0 {
		return false
	}
	if i != t.seen {
		t.seen, t.replied, t.met = i, t.ids[i] == nil, t.conds[i] == nil
	}
	v, ok := value()
	if !t.met && ok { // the event may come before the reply
		t.met = t.conds[i].met(ctx, v)
	}
	if !t.replied && isReply(v, t.ids[i]) {
		t.replied = true
		o, _ := v.(map[string]any)
		// To the last message, an error is an answer, unless more is awaited.
		if isError(o["error"]) && (i < t.last() || t.conds[i] != nil) {
			t.open.Store(-1)
			t.refused = fmt.Sprintf("the reply to %s is an error: %s", t.name(i), core.ClipLine(m.text(), core.MaxLineRunes))
			return true
		}
	}
	if !t.replied || !t.met {
		return false
	}
	t.open.Store(-1)
	if i == t.last() {
		return true
	}
	t.done <- struct{}{}
	return false
}

// isReply reports whether v answers the message with this id. One with a
// method is a request of the server, which counts its own ids.
func isReply(v, id any) bool {
	o, _ := v.(map[string]any)
	_, call := o["method"]
	return !call && idOf(v) == id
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

// missing names what did not come for the message that is open; "" if none is.
func (t *turns) missing() string {
	i := int(t.open.Load())
	if i < 0 {
		return ""
	}
	fresh := i != t.seen // nothing came since it was sent
	var what []string
	if t.ids[i] != nil && (fresh || !t.replied) {
		what = append(what, "the reply to "+t.name(i))
	}
	if t.conds[i] != nil && (fresh || !t.met) {
		what = append(what, "a message matching --wait-for "+core.Quote(fmt.Sprintf("%d=%s", i+1, t.conds[i].src)))
	}
	return strings.Join(what, " and ")
}

func (t *turns) name(i int) string {
	return fmt.Sprintf("--send %d (id %v)", i+1, t.ids[i])
}
