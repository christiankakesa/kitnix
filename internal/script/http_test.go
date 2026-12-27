// SPDX-License-Identifier: Apache-2.0

package script_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
)

// The error of a page that is not there has the status, not the whole page,
// which is in the text returned.
func TestDoHTTPErrorIsShort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, "page one\npage two\n")
	}))
	defer srv.Close()
	src := fmt.Sprintf(`out, err := kx.Do("http", %q); fmt.Println("ERR:", err); fmt.Println("OUT:", out)`, srv.URL)
	got := core.Exec(context.Background(), app.Registry(), []string{"eval", src}, core.Env{Dir: t.TempDir()})
	msg, page, ok := strings.Cut(got.Stdout, "OUT:")
	if !ok || !strings.HasPrefix(msg, "ERR: kx http: exit 7: 404 Not Found, text/plain") || strings.Contains(msg, "page") {
		t.Errorf("error %q; stderr %q", msg, got.Stderr)
	}
	if !strings.Contains(page, "page one\npage two") {
		t.Errorf("text returned %q", page)
	}
}
