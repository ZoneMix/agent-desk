package keyword

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQuote(t *testing.T) {
	for in, want := range map[string]string{
		"ultracode":                    "`ultracode`",
		"Turn Ultracode on, ULTRACODE": "Turn `Ultracode` on, `ULTRACODE`",
		"/effort ultracode on":         "/effort `ultracode` on",
		"already `ultracode` here":     "already `ultracode` here",
		"ultracodes and ultracode_x":   "ultracodes and ultracode_x",
		"nothing to see":               "nothing to see",
	} {
		if got := Quote(in); got != want {
			t.Errorf("Quote(%q) = %q, want %q", in, got, want)
		}
		if Bare(Quote(in)) {
			t.Errorf("Quote(%q) still has a bare trigger word", in)
		}
	}
	if !Bare("say ultracode") || Bare("say `ultracode`") || Bare("") {
		t.Error("Bare is wrong")
	}
}

// Every text Agent Desk itself sends to an agent lives in its source: no
// Go, JavaScript, Lua or script file may hold the bare trigger word. This
// package, which names the word, and tests are the exceptions.
func TestSourceHasNoBareTrigger(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, top := range []string{"internal", "cmd", "rex", "scripts", "mac"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "keyword" || d.Name() == "testdata" || d.Name() == "node_modules" || d.Name() == ".build" || d.Name() == "vendor" {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, ".test.mjs") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if Bare(string(data)) {
				t.Errorf("%s holds the bare trigger word; wrap it in backticks", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
