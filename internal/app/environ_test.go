// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/net/websocket"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// A call with an environment of its own takes nothing from that of the process: not for the
// programs that it starts, and not for its own settings.
func TestEnvironOfACall(t *testing.T) {
	dir := t.TempDir()
	wav := "RIFF\x2c\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x08\x00\x00\x00\x00\x00\x01\x00\x02\x00\x03\x00"
	for name, text := range map[string]string{"a.json": "[1,2]", "a.wav": wav, "a.mp4": "x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" {
			websocket.Server{Handler: func(c *websocket.Conn) {
				_, _ = c.Write([]byte(`{"proxy":"` + r.URL.Host + `"}`))
				_, _ = io.Copy(io.Discard, c) // to close it with a message unread breaks the connection
			}}.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/json" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"a":1}`))
			return
		}
		_, _ = w.Write([]byte("the proxy got " + r.URL.String()))
	}))
	defer proxy.Close()
	tool := filepath.Join(dir, "tool")
	if runtime.GOOS == "windows" {
		tool += ".exe"
	}
	if err := os.WriteFile(tool, nil, 0o755); err != nil { //nolint:gosec // it stands for a program
		t.Fatal(err)
	}
	for name, value := range map[string]string{"KX_TEST_SECRET": "hidden", "KX_MAX_MEMORY": "wrong", "KX_WHISPER_MODEL": "process.bin",
		"KX_WHISPER": tool, "KX_FFMPEG": tool, "KX_FFPROBE": tool, "HTTP_PROXY": "http://127.0.0.1:1"} {
		t.Setenv(name, value)
	}
	env := []string{"run", `{"cmd":["env"]}`}
	if runtime.GOOS == "windows" {
		env[1] = `{"cmd":["cmd","/c","set"]}`
	}
	path := "PATH=" + os.Getenv("PATH")
	by, mine := "HTTP_PROXY="+proxy.URL, "KX_MAX_MEMORY=mine"
	for _, tt := range []struct {
		name, command, args string
		e                   gate.Environ
		code                int
		has                 string
	}{
		{"program_gets_what_is_given", env[0], env[1], gate.Environ{path, "KX_TEST_GIVEN=yes"}, 0, "KX_TEST_GIVEN=yes"},
		{"program_is_looked_up_in_the_path_given", env[0], env[1], gate.Environ{"PATH=" + dir}, core.ExitNotFound, "command not found"},
		{"memory_limit_of_the_process_does_not_count", "json", `{"file":"a.json","query":"length"}`, gate.Environ{}, 0, "2"},
		{"memory_limit_that_is_given_counts", "json", `{"file":"a.json","query":"length"}`, gate.Environ{mine}, core.ExitUsage, `"mine"`},
		{"memory_limit_of_http", "http", `{"method":"get","url":"http://a.example/json","jq":".a"}`, gate.Environ{by}, 0, "1"},
		{"memory_limit_of_http_that_is_given", "http", `{"method":"get","url":"http://a.example/json","jq":".a"}`, gate.Environ{by, mine}, core.ExitUsage, `"mine"`},
		{"memory_limit_of_ws", "ws", `{"url":"ws://a.example/","count":1,"jq":".proxy"}`, gate.Environ{by}, 0, "a.example"},
		{"memory_limit_of_ws_that_is_given", "ws", `{"url":"ws://a.example/","count":1,"jq":".proxy"}`, gate.Environ{by, mine}, core.ExitFailed, `"mine"`},
		{"memory_limit_of_a_message", "ws", `{"url":"ws://a.example/","send":["$x"],"rawfile":["x=a.json"]}`, gate.Environ{by}, 0, "a.example"},
		{"memory_limit_of_a_message_that_is_given", "ws", `{"url":"ws://a.example/","send":["$x"],"rawfile":["x=a.json"]}`, gate.Environ{by, mine}, core.ExitUsage, `"mine"`},
		{"no_ffprobe", "video", `{"action":"probe","file":["a.mp4"]}`, gate.Environ{}, core.ExitToolMissing, "ffprobe not found"},
		{"ffprobe_that_is_given", "video", `{"action":"probe","file":["a.mp4"]}`, gate.Environ{"KX_FFPROBE=" + dir}, core.ExitToolMissing, "KX_FFPROBE=" + dir},
		{"ffprobe_by_a_relative_path", "video", `{"action":"probe","file":["a.mp4"]}`, gate.Environ{"KX_FFPROBE=tool"}, core.ExitToolMissing, "KX_FFPROBE=tool is not an absolute path"},
		{"no_model", "audio", `{"action":"transcribe","file":["a.wav"]}`, gate.Environ{}, core.ExitPrecondition, "needs a whisper.cpp model"},
		{"model_that_is_given", "audio", `{"action":"transcribe","file":["a.wav"]}`, gate.Environ{"KX_WHISPER_MODEL=" + filepath.Join(dir, "mine.bin")}, core.ExitNotFound, "no model file at " + filepath.Join(dir, "mine.bin")},
		{"model_by_a_relative_path", "audio", `{"action":"transcribe","file":["a.wav"]}`, gate.Environ{"KX_WHISPER_MODEL=a.json"}, core.ExitNotFound, "a.json is not an absolute path"},
		{"proxy_that_is_given", "http", `{"method":"get","url":"http://a.example/x"}`, gate.Environ{by}, 0, "the proxy got http://a.example/x"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if !json.Valid([]byte(tt.args)) {
				t.Fatal("bad arguments")
			}
			o := core.RunJSON(t.Context(), app.Registry().Get(tt.command), []byte(tt.args), 200, core.Env{Dir: dir, Mode: core.ModeMCP, Settings: gate.Settings{Environ: tt.e},
				Check: func(context.Context, *gate.Gate) error {
					for i := range tt.e { // this comes too late to change the call
						tt.e[i] = "KX_TEST_LATE=hidden"
					}
					return nil
				}})
			text := o.Stdout + o.Stderr
			if o.Code != tt.code || !strings.Contains(text, tt.has) || strings.Contains(text, "hidden") || strings.Contains(text, "process.bin") {
				t.Errorf("exit %d, want %d with %q:\n%s", o.Code, tt.code, tt.has, text)
			}
		})
	}
}
