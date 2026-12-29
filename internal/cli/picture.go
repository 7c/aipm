package cli

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"  // so that the size of a GIF can be told
	_ "image/jpeg" // and of a JPEG
	_ "image/png"  // and of a PNG
	"os"
	"path/filepath"
	"strings"

	"github.com/7c/aipm/internal/api/gen"
	"github.com/7c/aipm/internal/client"
)

// Pictures that the human sent with what they wrote. A message names them; an agent looks at one
// with `aipm picture`, which saves it as a file, or with the picture tool, which hands it over.

const pictureUsage = `aipm picture <id> [-o FILE]     save a picture that the human sent with a message, and say where it is`

// tooLargeToHand is from where on a picture is not handed over by the tool: what takes the tool's
// answer may refuse so much at once.
const tooLargeToHand = 4 << 20

func (a *app) cmdPicture(args []string) error {
	flags, pos := parse(args, "o", "project")
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return usageError(pictureUsage)
	}
	var got client.Raw
	p, err := a.picture(pos[0], &got)
	if err != nil {
		return err
	}
	path := first(flags, "o")
	if path == "" {
		dir := filepath.Join(os.TempDir(), "aipm-pictures")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		path = filepath.Join(dir, p.Id+"."+strings.TrimPrefix(p.Type, "image/"))
	}
	// Only for who runs this: a screenshot can show what is nobody else's business.
	if err := os.WriteFile(path, got.Data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	st := a.look()
	a.done("Picture %s is in %s\n", pictureWords(p), st.bold(path))
	fmt.Fprintln(a.Stdout, st.prose("Open that file to look at it. It is the human's own, like their words."))
	return nil
}

// picture fetches a picture of the project and what the server knows of it.
func (a *app) picture(id string, into *client.Raw) (gen.Picture, error) {
	ctx := context.Background()
	id = strings.TrimSpace(id)
	if err := a.c.Do(ctx, "GET", "/api/v1/pictures/"+id, nil, into); err != nil {
		return gen.Picture{}, err
	}
	p := gen.Picture{Id: id, Type: strings.TrimSpace(strings.Split(into.Type, ";")[0]), Bytes: len(into.Data)}
	if w, h, ok := pictureSize(into.Data); ok {
		p.Width, p.Height = &w, &h
	}
	return p, nil
}

func pictureWords(p gen.Picture) string {
	words := p.Id + " (" + p.Type
	if p.Width != nil && p.Height != nil {
		words += fmt.Sprintf(", %dx%d", *p.Width, *p.Height)
	}
	return words + fmt.Sprintf(", %s)", sizeWords(p.Bytes))
}

func sizeWords(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d kB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// pictureSize is how wide and high a picture is, where that can be read.
func pictureSize(data []byte) (width, height int, ok bool) {
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	return c.Width, c.Height, err == nil && c.Width > 0 && c.Height > 0
}
