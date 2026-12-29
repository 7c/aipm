package core

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// aPNG is a small picture, of a size and a colour of its own.
func aPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		for y := range height {
			img.Set(x, y, color.RGBA{uint8(40 * x), uint8(60 * y), 200, 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func addPicture(t *testing.T, s *Service, project string, data []byte) gen.Picture {
	t.Helper()
	p, err := s.AddPicture(ctx, project, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The human sends a screenshot with what they write. The server keeps it and hands it out again
// as it came.
func TestAPictureIsKeptAndHandedOut(t *testing.T) {
	s, _ := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	data := aPNG(t, 3, 2)
	pic := addPicture(t, s, p.Handle, data)
	if !strings.HasPrefix(pic.Id, "pic_") || pic.Type != "image/png" || pic.Bytes != len(data) || deref(pic.Width, 0) != 3 || deref(pic.Height, 0) != 2 {
		t.Fatalf("kept: %+v", pic)
	}
	got, body, err := s.GetPicture(ctx, pic.Id)
	if err != nil || got.Id != pic.Id || got.Type != "image/png" || !bytes.Equal(body, data) {
		t.Fatalf("handed out as it came: %v %+v, %d bytes", err, got, len(body))
	}
	if files, _ := os.ReadDir(filepath.Join(s.DataDir, "pictures")); len(files) != 1 {
		t.Errorf("one file beside the server's other data: %v", files)
	}
	if _, _, err := s.GetPicture(ctx, "pic_none"); err == nil {
		t.Error("a picture that is not there")
	}
	if _, _, err := s.GetPicture(ctx, "../aipm.db"); err == nil {
		t.Error("an id that is a path")
	}

	// Only pictures, of a size that can be looked at, and nothing that a browser would run.
	for name, bad := range map[string][]byte{
		"nothing":          {},
		"words":            []byte("just some words, no picture"),
		"a page":           []byte("<!DOCTYPE html><html><script>alert(1)</script></html>"),
		"a drawing in XML": []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"a program":        append([]byte{0x7f, 'E', 'L', 'F'}, make([]byte, 600)...),
	} {
		if _, err := s.AddPicture(ctx, p.Handle, bytes.NewReader(bad)); err == nil || !strings.Contains(err.Error(), "PNG, JPEG, WebP or GIF") {
			t.Errorf("%s is taken as a picture: %v", name, err)
		}
	}
	big := append(aPNG(t, 2, 2), make([]byte, maxPictureBytes)...)
	if _, err := s.AddPicture(ctx, p.Handle, bytes.NewReader(big)); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("a picture of more than 8 MB: %v", err)
	}
	if _, err := s.AddPicture(ctx, "0xnone", bytes.NewReader(data)); err == nil {
		t.Error("a picture for a project that is not there")
	}
	if files, _ := os.ReadDir(filepath.Join(s.DataDir, "pictures")); len(files) != 1 {
		t.Errorf("what was refused left a file: %v", files)
	}
}

// Pictures go with an answer, a request for a revision, a reply on a todo and a note. The agent's
// message names them, and the board shows them where the words are.
func TestPicturesGoWithWhatTheHumanWrites(t *testing.T) {
	s, clock, p, _, todos := waitingShop(t)
	clock.advance(time.Minute)
	d := askWith(t, s, p.Handle, askSpec{question: "Keep v1 webhooks?", blocking: true, recommended: []string{"drop"}})
	one, two := addPicture(t, s, p.Handle, aPNG(t, 4, 3)), addPicture(t, s, p.Handle, aPNG(t, 5, 5))

	asked, err := s.AskRevision(ctx, d.Id, gen.DecisionRevisionAsk{Text: "Which of these two do you mean?", Pictures: &[]string{one.Id, two.Id}})
	if err != nil {
		t.Fatal(err)
	}
	if got := deref(asked.Revision.Pictures, nil); len(got) != 2 || got[0].Id != one.Id || got[1].Id != two.Id || deref(got[1].Width, 0) != 5 {
		t.Fatalf("with the request for a revision, in their order: %+v", got)
	}
	told := messagesOf(t, s, p.Handle, gen.MessageKindRevision)
	if len(told) != 1 || len(deref(told[0].Pictures, nil)) != 2 {
		t.Fatalf("the message has them: %+v", told)
	}
	mustSay(t, told[0].Text, "The human sent 2 pictures with it", one.Id+" (image/png, 4x3)", two.Id+" (image/png, 5x5)", "the picture tool", "aipm picture "+one.Id)
	if !strings.HasSuffix(strings.TrimSpace(told[0].Text), messageFooter(told[0].Id)) {
		t.Errorf("how to acknowledge it still comes last:\n%s", told[0].Text)
	}

	// Each is sent once, by who may, with what is of this project.
	other := mustProject(t, s, "/opt/blog")
	theirs := addPicture(t, s, other.Handle, aPNG(t, 2, 2))
	for name, ids := range map[string][]string{
		"one that was sent already": {one.Id},
		"one of another project":    {theirs.Id},
		"one that is not there":     {"pic_none"},
		"more than eight":           {"a", "b", "c", "d", "e", "f", "g", "h", "i"},
	} {
		if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("drop"), Pictures: &ids}); err == nil {
			t.Errorf("%s goes with an answer", name)
		}
	}
	if got := decision(t, s, d.Id); got.Status != gen.Open {
		t.Fatalf("an answer that was refused for its pictures counted: %+v", got)
	}

	three := addPicture(t, s, p.Handle, aPNG(t, 6, 1))
	ans, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("drop"), Text: ptr("as in the picture"), Pictures: &[]string{three.Id, three.Id}})
	if err != nil || len(deref(ans.AnswerPictures, nil)) != 1 || (*ans.AnswerPictures)[0].Id != three.Id {
		t.Fatalf("with the answer, once: %v %+v", err, ans.AnswerPictures)
	}
	answers := messagesOf(t, s, p.Handle, gen.MessageKindAnswer)
	mustSay(t, answers[0].Text, "The human sent 1 picture with it", three.Id+" (image/png, 6x1)")

	four := addPicture(t, s, p.Handle, aPNG(t, 7, 7))
	td := answerTodo(t, s, todos["T2"].Id, gen.TodoPatch{Reply: ptr("It looks like this here"), Pictures: &[]string{four.Id}}, asHuman)
	if got := deref(td.Replies[0].Pictures, nil); len(got) != 1 || got[0].Id != four.Id {
		t.Errorf("with a reply on a todo: %+v", td.Replies[0])
	}
	if _, err := s.UpdateTodo(ctx, todos["T2"].Id, gen.TodoPatch{Reply: ptr("mine too"), Pictures: &[]string{addPicture(t, s, p.Handle, aPNG(t, 1, 1)).Id}}, asAgentA); err == nil {
		t.Error("an agent sends a picture as the human's")
	}
	if _, err := s.UpdateTodo(ctx, todos["T2"].Id, gen.TodoPatch{Done: ptr(true), Pictures: &[]string{addPicture(t, s, p.Handle, aPNG(t, 1, 2)).Id}}, asHuman); err == nil {
		t.Error("pictures without words go nowhere, and are taken")
	}

	five := addPicture(t, s, p.Handle, aPNG(t, 8, 2))
	note, err := s.CreateNote(ctx, p.Handle, gen.NoteCreate{Body: "The page looks broken, see", Pictures: &[]string{five.Id}})
	if err != nil || len(deref(note.Pictures, nil)) != 1 || !strings.Contains(note.Text, five.Id) {
		t.Errorf("with a note: %v %+v", err, note)
	}
}

// A picture that is sent with nothing within a day goes, and so do those of a project that is deleted.
func TestPicturesThatNobodyNeedsGo(t *testing.T) {
	s, clock := newTestService(t)
	p := mustProject(t, s, "/opt/shop")
	d := askWith(t, s, p.Handle, askSpec{question: "Keep v1 webhooks?", blocking: true})
	sent, unsent := addPicture(t, s, p.Handle, aPNG(t, 2, 2)), addPicture(t, s, p.Handle, aPNG(t, 3, 3))
	if _, err := s.AnswerDecision(ctx, d.Id, gen.DecisionAnswer{Option: ptr("keep"), Pictures: &[]string{sent.Id}}); err != nil {
		t.Fatal(err)
	}
	files := func() int {
		all, _ := os.ReadDir(filepath.Join(s.DataDir, "pictures"))
		return len(all)
	}
	clock.advance(25 * time.Hour)
	later := addPicture(t, s, p.Handle, aPNG(t, 4, 4))
	if _, _, err := s.GetPicture(ctx, unsent.Id); err == nil {
		t.Error("one that was sent with nothing for a day is still there")
	}
	if _, _, err := s.GetPicture(ctx, sent.Id); err != nil {
		t.Errorf("one that was sent is gone: %v", err)
	}
	if n := files(); n != 2 {
		t.Errorf("%d files, for the one that was sent and the new one", n)
	}
	if err := s.DeleteProject(ctx, p.Handle); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.GetPicture(ctx, later.Id); err == nil || files() != 0 {
		t.Errorf("the pictures of a deleted project are still there: %v, %d files", err, files())
	}
}
