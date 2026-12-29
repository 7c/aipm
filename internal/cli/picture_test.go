package cli

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/7c/aipm/internal/api/gen"
)

// The smallest PNG there is: one pixel.
var onePixel = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xcf\xc0\xf0\x1f\x00\x05\x00\x01\xff\x89\x99=\x1d\x00\x00\x00\x00IEND\xaeB`\x82")

// The human sends a screenshot with a note. The agent's message names it, the command saves it as
// a file that the agent can look at, and the tool hands it over as a picture.
func TestAnAgentLooksAtAPictureOfTheHumans(t *testing.T) {
	f := newFixture(t)
	if code, _, errOut := f.run("", "project", "--name", "Shop"); code != 0 {
		t.Fatal(errOut)
	}
	projects, _ := f.svc.ListProjects(context.Background(), false)
	pic, err := f.svc.AddPicture(t.Context(), projects[0].Handle, bytes.NewReader(onePixel))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreateNote(t.Context(), projects[0].Handle, gen.NoteCreate{Body: "The page looks like this", Pictures: &[]string{pic.Id}}); err != nil {
		t.Fatal(err)
	}
	_, out, _ := f.run("", "inbox")
	want(t, "the inbox", out, "The page looks like this", "The human sent 1 picture with it", pic.Id, "aipm picture "+pic.Id)

	code, out, errOut := f.run("", "picture", pic.Id)
	if code != 0 {
		t.Fatal(errOut)
	}
	want(t, "the command", out, pic.Id, "image/png", "1x1")
	path := regexp.MustCompile(`\S+` + pic.Id + `\.png`).FindString(out)
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, onePixel) {
		t.Fatalf("the file that it names has the picture: %q %v", path, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("the file is for others to read too: %v", info.Mode())
	}
	if code, _, errOut = f.run("", "picture", "pic_nothere"); code == 0 || !strings.Contains(errOut, "not found") {
		t.Errorf("a picture that is not there: %d %s", code, errOut)
	}
	if code, _, errOut = f.run("", "picture"); code == 0 || !strings.Contains(errOut, "aipm picture") {
		t.Errorf("without an id: %d %s", code, errOut)
	}

	cs := connectMCP(t, f, f.dir)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "picture", Arguments: map[string]any{"picture": pic.Id}})
	if err != nil || res.IsError || len(res.Content) != 2 {
		t.Fatalf("the tool: %v %+v", err, res)
	}
	words, _ := res.Content[0].(*mcp.TextContent)
	image, _ := res.Content[1].(*mcp.ImageContent)
	if words == nil || !strings.Contains(words.Text, pic.Id) || !strings.Contains(words.Text, "1x1") || strings.Contains(words.Text, "/") && strings.Contains(words.Text, ".png") {
		t.Errorf("what it says of it, and no file: %+v", words)
	}
	if image == nil || image.MIMEType != "image/png" || !bytes.Equal(image.Data, onePixel) {
		t.Errorf("the picture itself: %+v", image)
	}
	if text, isErr := call(t, cs, "picture", map[string]any{"picture": "pic_nothere"}); !isErr || !strings.Contains(text, "not found") {
		t.Errorf("a picture that is not there, with the tool: %v %q", isErr, text)
	}
}
