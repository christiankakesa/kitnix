// SPDX-License-Identifier: Apache-2.0

package svg_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func TestGolden(t *testing.T) {
	dir := testutil.Copy(t, "svg")
	if err := os.WriteFile(filepath.Join(dir, "page.html"), []byte("<html><body>hi</body></html>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.svg"), []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"><g></svg>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "huge.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="90000" height="90000"/>`), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []testutil.Case{
		{Name: "render", Args: []string{"svg", "render", "chart.svg"}},
		{Name: "render_width", Args: []string{"svg", "render", "graphviz_cluster.svg", "--width", "300", "-o", "g.png"}},
		{Name: "render_box", Args: []string{"svg", "render", "chart.svg", "--width", "200", "--height", "200", "-o", "box.webp"}},
		{Name: "render_jpg", Args: []string{"svg", "render", "gradients.svg", "-o", "g.jpg", "--height", "60"}},
		{Name: "render_notes", Args: []string{"svg", "render", "unsupported.svg", "fallback_fonts.svg", "foreign.svg"}},
		{Name: "render_json", Args: []string{"svg", "render", "unsupported.svg", "-o", "u.png", "--force", "--json"}},
		{Name: "render_background", Args: []string{"svg", "render", "css.svg", "-o", "c.png", "--background", "#fffbe6"}},
		{Name: "exists", Args: []string{"svg", "render", "chart.svg"}},
		{Name: "exists_force", Args: []string{"svg", "render", "chart.svg", "--force", "--width", "100"}},
		{Name: "batch_mixed", Args: []string{"svg", "render", "paths.svg", "gone.svg", "page.html", "--width", "50"}},
		{Name: "not_svg", Args: []string{"svg", "render", "page.html"}},
		{Name: "broken_xml", Args: []string{"svg", "render", "broken.svg"}},
		{Name: "too_big", Args: []string{"svg", "render", "huge.svg"}},
		{Name: "missing", Args: []string{"svg", "render", "gone.svg"}},
		{Name: "directory", Args: []string{"svg", "render", "ref"}},
		{Name: "bad_ext", Args: []string{"svg", "render", "chart.svg", "-o", "chart.bmp"}},
		{Name: "out_with_many", Args: []string{"svg", "render", "chart.svg", "css.svg", "-o", "x.png"}},
		{Name: "bad_color", Args: []string{"svg", "render", "chart.svg", "-o", "x.png", "--background", "nope"}},
		{Name: "unknown_action", Args: []string{"svg", "show", "chart.svg"}},
	}
	testutil.RunGolden(t, app.Registry(), dir, cases, nil)
}
