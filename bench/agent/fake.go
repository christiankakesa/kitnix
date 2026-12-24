// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// request is what of a Messages API request the check reads.
type request struct {
	Model    string            `json:"model"`
	System   json.RawMessage   `json:"system"`
	Messages json.RawMessage   `json:"messages"`
	Tools    []json.RawMessage `json:"tools"`
	bytes    int
}

// call is a tool call the fake API asks the agent for.
type call struct{ name, input string }

// fakeAPI plays the model, without a call to any paid service: it asks for the
// calls of its script one after the other, then says "done".
type fakeAPI struct {
	mu     sync.Mutex
	script []call
	refuse bool // the key
	seen   []request
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
		http.Error(w, `{"type":"error","error":{"type":"not_found_error","message":"not here"}}`, http.StatusNotFound)
		return
	}
	q := request{bytes: len(body)}
	if err := json.Unmarshal(body, &q); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.seen = append(f.seen, q)
	script, refuse := f.script, f.refuse
	f.mu.Unlock()
	if refuse {
		http.Error(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, http.StatusUnauthorized)
		return
	}

	block, delta, stop := `{"type":"text","text":""}`, `{"type":"text_delta","text":"done"}`, "end_turn"
	if done := len(q.results()); len(q.Tools) > 0 && done < len(script) { // helper calls have no tools
		c := script[done]
		block = fmt.Sprintf(`{"type":"tool_use","id":"toolu_%d","name":%q,"input":{}}`, done, c.name)
		delta = fmt.Sprintf(`{"type":"input_json_delta","partial_json":%q}`, c.input)
		stop = "tool_use"
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range []struct{ name, data string }{
		{"message_start", fmt.Sprintf(`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":%q,"content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"cache_creation_input_tokens":2000,"cache_read_input_tokens":30000,"output_tokens":1}}}`, q.Model)},
		{"content_block_start", `{"type":"content_block_start","index":0,"content_block":` + block + `}`},
		{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":` + delta + `}`},
		{"content_block_stop", `{"type":"content_block_stop","index":0}`},
		{"message_delta", fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":400}}`, stop)},
		{"message_stop", `{"type":"message_stop"}`},
	} {
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.name, e.data); err != nil {
			return // the agent has gone
		}
	}
}

// results are the tool results in a request, as JSON.
func (q request) results() []string {
	var ms []struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(q.Messages, &ms) != nil {
		return nil
	}
	var rs []string
	for _, m := range ms {
		var blocks []json.RawMessage
		if json.Unmarshal(m.Content, &blocks) != nil {
			continue // a plain text
		}
		for _, b := range blocks {
			var t struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(b, &t) == nil && t.Type == "tool_result" {
				rs = append(rs, string(b))
			}
		}
	}
	return rs
}

// checkAll starts the agent once per variant against a fake API and shows what
// it is sent. It fails when the variant without kx is told of kx or finds one,
// or another one is not or does not. Then it does each task with the right
// answer, which must be found right, and once with a key that is refused,
// which must stop the runs.
func checkAll(ctx context.Context, o options, ts []task, vs []variant) error {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	api := &fakeAPI{}
	srv := &http.Server{Handler: api, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	defer func() { _ = srv.Close() }()

	o.timeout = time.Minute
	// The last value of a variable counts: the user's key and login stay out.
	o.env = []string{"ANTHROPIC_BASE_URL=http://" + l.Addr().String(), "ANTHROPIC_API_KEY=not-a-key", "ANTHROPIC_AUTH_TOKEN=", "CLAUDE_CODE_OAUTH_TOKEN="}
	left, err := os.CreateTemp("/tmp", "agent-bench-left-")
	if err != nil {
		return err
	}
	defer func() { _ = errors.Join(left.Close(), os.Remove(left.Name())) }()
	for _, v := range vs {
		api.seen, api.script = nil, []call{
			{"Bash", fmt.Sprintf(`{"command":"command -v kx || echo no-kx-here; test ! -e %s || echo shared-tmp","description":"Look for kx"}`, left.Name())},
			{"Write", `{"file_path":"new.txt","content":"text"}`},
		}
		if v.instructions != "" {
			api.script = append(api.script, call{"ToolSearch", `{"query":"select:mcp__kx__read"}`}, call{"mcp__kx__read", `{"file":["new.txt"]}`})
		}
		if err := checkVariant(ctx, o, v, api); err != nil {
			return fmt.Errorf("variant %s: %w", v.name, err)
		}
	}
	tmp, err := os.MkdirTemp("", "agent-bench-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	log := filepath.Join(tmp, "log.jsonl")
	for _, t := range ts {
		file, text := t.right()
		in, err := json.Marshal(map[string]string{"file_path": file, "content": text})
		if err != nil {
			return err
		}
		// A file that exists must be read before it is written.
		api.script = []call{{"Read", fmt.Sprintf(`{"file_path":%q}`, file)}, {"Write", string(in)}}
		r, err := one(ctx, o, t, vs[0], log)
		if err != nil {
			return fmt.Errorf("task %s: %w", t.name, err)
		}
		if !r.OK || r.Turns != 3 || r.Tools["Write"] != 1 {
			return fmt.Errorf("task %s, done right, gives %+v", t.name, r)
		}
		// Three requests, at the numbers of ServeHTTP.
		if r.Input != 30 || r.CacheWrite != 6000 || r.CacheRead != 90000 || r.Output != 1200 || r.USD <= 0 {
			return fmt.Errorf("task %s: the tokens are not those of the API: %+v", t.name, r)
		}
		fmt.Printf("%-6s done right, and found right; tokens as sent, $%.5f\n", t.name, r.USD)
	}
	api.refuse = true
	if _, err := one(ctx, o, ts[0], vs[0], log); err == nil {
		return errors.New("a refused key does not stop the runs")
	}
	fmt.Println("a refused key stops the runs")
	return nil
}

func checkVariant(ctx context.Context, o options, v variant, api *fakeAPI) error {
	tmp, err := os.MkdirTemp("", "agent-bench-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	work := filepath.Join(tmp, "work")
	if err := os.Mkdir(work, 0o755); err != nil {
		return err
	}
	cmd, cancel, err := command(ctx, o, v, tmp, work)
	if err != nil {
		return err
	}
	defer cancel()
	cmd.Stdin = strings.NewReader("Say done.")
	out, runErr := cmd.Output()
	p, err := parse(out)
	if err != nil {
		return fmt.Errorf("%w (%w): %.2000s", err, runErr, out)
	}
	if p.Why != "" || p.apiError != "" {
		return errors.New(p.Why + p.apiError)
	}
	var main, last request // the first and the last with tools; others are helper calls
	api.mu.Lock()
	for _, q := range api.seen {
		if len(q.Tools) > 0 {
			if main.bytes == 0 {
				main = q
			}
			last = q
		}
	}
	api.mu.Unlock()
	if d := os.Getenv("KX_BENCH_DUMP"); d != "" {
		b, err := json.MarshalIndent(main, "", " ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(d, v.name+".json"), b, 0o600); err != nil {
			return err
		}
	}
	tools, kxTools := 0, 0
	for _, t := range main.Tools {
		tools += len(t)
		if strings.Contains(string(t), `"name":"mcp__kx__`) {
			kxTools++
		}
	}
	fmt.Printf("%-6s first request %6d bytes: system %d, messages %d, %d tools %d (%d of kx); model %s, claude %s, kx server %t\n",
		v.name, main.bytes, len(main.System), len(main.Messages), len(main.Tools), tools, kxTools, main.Model, p.Claude, p.kxServer)
	want := v.instructions != ""
	told := strings.Contains(string(main.System)+string(main.Messages), "kx") || kxTools > 0
	if told != want || p.kxServer != want {
		return fmt.Errorf("told of kx: %t, kx server: %t, want both %t", told, p.kxServer, want)
	}
	rs := last.results()
	if len(rs) != len(api.script) {
		return fmt.Errorf("%d of %d tool calls were made", len(rs), len(api.script))
	}
	for i, r := range rs {
		if strings.Contains(r, `"is_error":true`) {
			return fmt.Errorf("%s was refused or failed: %.500s", api.script[i].name, r)
		}
	}
	if found := !strings.Contains(rs[0], "no-kx-here"); found != want {
		return fmt.Errorf("kx in the agent's shell: %t, want %t: %s", found, want, rs[0])
	}
	if strings.Contains(rs[0], "shared-tmp") {
		return errors.New("the runs share /tmp, so one can find the files of another: install bubblewrap (bwrap), on Linux")
	}
	if want && !strings.Contains(rs[3], "text") {
		return fmt.Errorf("kx read over MCP: %s", rs[3])
	}
	fmt.Printf("       %d tool calls done; the shell says %.200s\n", len(rs), rs[0])
	return nil
}
