package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"

	"github.com/7c/aipm/internal/api/gen"
)

// uiBuild is a fingerprint of the files of the web UI: another one whenever any of them
// changed. The version is no help there, many builds share one.
func uiBuild(ui fs.FS) string {
	if ui == nil {
		return ""
	}
	sum := sha256.New()
	err := fs.WalkDir(ui, ".", func(name string, d fs.DirEntry, err error) error { // in lexical order
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(ui, name)
		if err != nil {
			return err
		}
		fmt.Fprintf(sum, "%s\x00%d\x00", name, len(data))
		sum.Write(data)
		return nil
	})
	if err != nil {
		return ""
	}
	return hex.EncodeToString(sum.Sum(nil))[:12]
}

// lookOf is how the page says in which look it is drawn. index.html has the default one.
func lookOf(look gen.LookName) []byte { return []byte(`data-look="` + string(look) + `"`) }

// appShell is the page every address of the app starts from. It carries the build it belongs
// to, so that a tab left open can tell when the server has another one (Health.ui_build).
func appShell(ui fs.FS, build string) []byte {
	if ui == nil {
		return nil
	}
	index, err := fs.ReadFile(ui, "index.html")
	if err != nil {
		return nil
	}
	if build == "" {
		return index
	}
	return bytes.Replace(index, []byte("</head>"), []byte(`<meta name="aipm-ui" content="`+build+`"></head>`), 1)
}
