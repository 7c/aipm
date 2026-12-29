package core

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // so that the size of a GIF can be read
	_ "image/jpeg" // and of a JPEG
	_ "image/png"  // and of a PNG
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// Pictures. The human often answers best with what they see: a screenshot pasted into an answer,
// a request for a revision, a reply on a todo or a note (the human, 2026-12-29: "richer replies
// ... with screenshots with just command+v"). The server keeps each as a file beside its other
// data and hands it to who may read the project. A picture is the human's, like their words: it
// goes to the agents with the message it was sent with, and an agent can send none.

const (
	// maxPictureBytes is the most one picture may have.
	maxPictureBytes = 8 << 20
	// maxPictures is how many go with one answer, reply or note.
	maxPictures = 8
	// pictureUnsent is how long a picture is kept that was sent with nothing: the human pasted it
	// and then closed the page.
	pictureUnsent = 24 * time.Hour
)

// pictureTypes are the kinds of picture that are taken, as the bytes say and not the request. A
// drawing in SVG is none of them: it is a page that a browser would run.
var pictureTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

var pictureID = regexp.MustCompile(`^pic_[a-z0-9]{6,40}$`)

func (s *Service) pictureFile(id string) string { return filepath.Join(s.DataDir, "pictures", id) }

const pictureSelect = `SELECT id, type, bytes, width, height, created_at FROM pictures`

func scanPicture(sc scanner) (gen.Picture, error) {
	var (
		p             gen.Picture
		width, height sql.NullInt64
		created       string
	)
	if err := sc.Scan(&p.Id, &p.Type, &p.Bytes, &width, &height, &created); err != nil {
		return p, err
	}
	if width.Valid && height.Valid {
		p.Width, p.Height = ptr(int(width.Int64)), ptr(int(height.Int64))
	}
	p.CreatedAt = parseTS(created)
	return p, nil
}

// AddPicture keeps a picture for a project until the human sends it with something.
func (s *Service) AddPicture(ctx context.Context, projectRef string, body io.Reader) (gen.Picture, error) {
	proj, err := s.projectByRef(ctx, s.db, projectRef)
	if err != nil {
		return gen.Picture{}, err
	}
	data, err := io.ReadAll(io.LimitReader(body, maxPictureBytes+1))
	if err != nil {
		return gen.Picture{}, errBad("the picture did not arrive whole: %v", err)
	}
	if len(data) > maxPictureBytes {
		return gen.Picture{}, &Error{http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("the picture is too large: at most %d MB", maxPictureBytes>>20)}
	}
	kind := http.DetectContentType(data)
	if len(data) == 0 || !pictureTypes[kind] {
		return gen.Picture{}, errBad("only pictures are taken: PNG, JPEG, WebP or GIF")
	}
	var width, height any
	if c, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && c.Width > 0 && c.Height > 0 {
		width, height = c.Width, c.Height
	}
	id := newID("pic")
	file := s.pictureFile(id)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return gen.Picture{}, err
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		return gen.Picture{}, err
	}
	var out gen.Picture
	var gone []string
	err = s.write(ctx, func(t *txn) error {
		if _, err := t.ExecContext(ctx, `INSERT INTO pictures (id, project_id, type, bytes, width, height, created_at) VALUES (?,?,?,?,?,?,?)`,
			id, proj.ID, kind, len(data), width, height, ts(s.now())); err != nil {
			return err
		}
		// What was pasted and then sent with nothing is not kept for ever.
		rows, err := t.QueryContext(ctx, `SELECT id FROM pictures WHERE message_id IS NULL AND created_at < ?`, ts(s.now().Add(-pictureUnsent)))
		if err != nil {
			return err
		}
		for rows.Next() {
			var old string
			if err := rows.Scan(&old); err != nil {
				rows.Close()
				return err
			}
			gone = append(gone, old)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, old := range gone {
			if _, err := t.ExecContext(ctx, `DELETE FROM pictures WHERE id = ?`, old); err != nil {
				return err
			}
		}
		out, err = scanPicture(t.QueryRowContext(ctx, pictureSelect+` WHERE id = ?`, id))
		return err
	})
	if err != nil {
		_ = os.Remove(file)
		return gen.Picture{}, err
	}
	for _, old := range gone {
		_ = os.Remove(s.pictureFile(old))
	}
	return out, nil
}

// GetPicture hands a picture out as it came.
func (s *Service) GetPicture(ctx context.Context, id string) (gen.Picture, []byte, error) {
	if !pictureID.MatchString(id) {
		return gen.Picture{}, nil, errNotFound("picture %q not found", id)
	}
	p, err := scanPicture(s.db.QueryRowContext(ctx, pictureSelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil, errNotFound("picture %q not found", id)
	}
	if err != nil {
		return p, nil, err
	}
	data, err := os.ReadFile(s.pictureFile(id))
	if err != nil {
		return p, nil, errNotFound("picture %q is not on the server any more", id)
	}
	return p, data, nil
}

// sendPictures lets pictures go with a message of the human's: each once, and only those of the
// project. The message's text says that they are there and how an agent looks at them.
func (s *Service) sendPictures(ctx context.Context, t *txn, proj *projectRow, messageID string, ids *[]string) error {
	if ids == nil || len(*ids) == 0 {
		return nil
	}
	var chosen []string
	seen := map[string]bool{}
	for _, id := range *ids {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			chosen = append(chosen, id)
		}
	}
	if len(chosen) > maxPictures {
		return errBad("at most %d pictures go with one message", maxPictures)
	}
	var sent []gen.Picture
	for _, id := range chosen {
		res, err := t.ExecContext(ctx, `UPDATE pictures SET message_id = ? WHERE id = ? AND project_id = ? AND message_id IS NULL`, messageID, id, proj.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errBad("picture %s is not one that waits to be sent in this project", clip(id, 60))
		}
		p, err := scanPicture(t.QueryRowContext(ctx, pictureSelect+` WHERE id = ?`, id))
		if err != nil {
			return err
		}
		sent = append(sent, p)
	}
	if len(sent) == 0 {
		return nil
	}
	var text string
	if err := t.QueryRowContext(ctx, `SELECT text FROM messages WHERE id = ?`, messageID).Scan(&text); err != nil {
		return err
	}
	// Before how to acknowledge it, which stays the last thing an agent reads.
	footer := "\n" + messageFooter(messageID)
	text = strings.TrimSuffix(text, footer) + "\n" + picturesLine(sent) + footer
	_, err := t.ExecContext(ctx, `UPDATE messages SET text = ? WHERE id = ?`, text, messageID)
	return err
}

// picturesLine tells an agent which pictures came with a message and how to look at them.
func picturesLine(sent []gen.Picture) string {
	names := make([]string, len(sent))
	for i, p := range sent {
		names[i] = p.Id + " (" + p.Type
		if p.Width != nil && p.Height != nil {
			names[i] += fmt.Sprintf(", %dx%d", *p.Width, *p.Height)
		}
		names[i] += ")"
	}
	count := "1 picture"
	if len(sent) > 1 {
		count = fmt.Sprintf("%d pictures", len(sent))
	}
	return fmt.Sprintf("The human sent %s with it: %s. Look at each with the picture tool (or run: aipm picture %s, which saves it as a file and prints where). "+
		"They are the human's own, like their words.", count, strings.Join(names, ", "), sent[0].Id)
}

// picturesOf gives the pictures that went with each of these messages, in the order they were sent.
func (s *Service) picturesOf(ctx context.Context, db q, messages []string) (map[string][]gen.Picture, error) {
	out := map[string][]gen.Picture{}
	const chunk = 500
	for from := 0; from < len(messages); from += chunk {
		part := messages[from:min(from+chunk, len(messages))]
		args := make([]any, len(part))
		for i := range part {
			args[i] = part[i]
		}
		rows, err := db.QueryContext(ctx, `SELECT id, type, bytes, width, height, created_at, message_id FROM pictures
			WHERE message_id IN (?`+strings.Repeat(",?", len(part)-1)+`) ORDER BY rowid`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				p             gen.Picture
				width, height sql.NullInt64
				created, of   string
			)
			if err := rows.Scan(&p.Id, &p.Type, &p.Bytes, &width, &height, &created, &of); err != nil {
				rows.Close()
				return nil, err
			}
			if width.Valid && height.Valid {
				p.Width, p.Height = ptr(int(width.Int64)), ptr(int(height.Int64))
			}
			p.CreatedAt = parseTS(created)
			out[of] = append(out[of], p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// forgetPictures removes the files of a project's pictures. Their rows go with the project.
func (s *Service) forgetPictures(ctx context.Context, t *txn, projectID string) error {
	rows, err := t.QueryContext(ctx, `SELECT id FROM pictures WHERE project_id = ?`, projectID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	t.after = append(t.after, func() {
		for _, id := range ids {
			_ = os.Remove(s.pictureFile(id))
		}
	})
	return nil
}
