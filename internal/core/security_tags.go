package core

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/7c/aipm/internal/api/gen"
)

// Tags on findings (the human, 2026-12-31: "in /security - we will introduce tagging from tokens,
// if a securit-area-token has write permission, it can crud tags"). A tag is a word or two that
// say how far the checking of a finding is, or what it belongs to: confirmed, not reproduced,
// fixed upstream. Whoever changes the list sets and takes off tags: the human, and the holder of
// a token with write. Whoever reads the list reads them.
//
// A tag is a word on the side. It does not make a finding wait for the human, it writes no line
// into the thread, and the event that says a finding was tagged does not name the tag.

const (
	securityTagLength = 40 // characters of a tag
	securityTagsMost  = 12 // tags on one finding
)

// fullWidth folds the wide forms of letters, digits and signs onto the plain ones, and the wide
// space onto a space: two tags that look alike are then one.
func fullWidth(r rune) rune {
	switch {
	case r >= 0xFF01 && r <= 0xFF5E:
		return r - 0xFEE0
	case r == 0x3000:
		return ' '
	}
	return r
}

// tagName is a tag as it is kept: on one line, in small letters, with single spaces. It has a
// letter or a digit in it: signs alone are no word, and "." and ".." would be read as parts of
// an address where a tag stands in one. What cannot be seen is no part of a tag: with it two
// tags would look the same and be two.
func tagName(given string) (string, error) {
	// Not returned as it comes: a nil *Error would be an error that is not nil.
	tag, err := shortWord(given, "tag", "such as confirmed, not reproduced or fixed upstream", securityTagLength)
	if err != nil {
		return "", err
	}
	return tag, nil
}

// shortWord is a word or two that is put on something, as it is kept: a tag on a finding, a label
// on a feedback. what names it in what is said of one that does not fit, such is an example.
func shortWord(given, what, such string, most int) (string, *Error) {
	if strings.ContainsAny(given, "\n\r") {
		return "", errBad("a %s is one line", what)
	}
	tag := tagAsked(given)
	switch n := utf8.RuneCountInString(tag); {
	case n == 0:
		return "", errBad("a %s needs a word: %s", what, such)
	case n > most:
		return "", errBad("a %s has at most %d characters, not %d: a word or two", what, most, n)
	}
	word := false
	for _, r := range tag {
		switch {
		case unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector, unicode.Bidi_Control, unicode.Join_Control):
			return "", errBad("a %s is made of what can be seen: it has a sign in it that cannot (U+%04X)", what, r)
		case unicode.IsLetter(r), unicode.IsDigit(r):
			word = true
		case !strings.ContainsRune(" -_.:+#", r):
			return "", errBad("a %s is made of letters, digits, spaces and - _ . : + #, not %q", what, string(r))
		}
	}
	if !word {
		return "", errBad("a %s needs a letter or a digit: %q is signs alone", what, tag)
	}
	return tag, nil
}

// tagAsked is the name of a tag as it is looked for: written as a tag is kept, whether or not it
// could be one. What could not be one is on no finding.
func tagAsked(given string) string {
	return strings.ToLower(singleLine(strings.Map(fullWidth, given)))
}

// tagNames puts a list of tags in order: each one once, as it is kept.
func tagNames(given []string) ([]string, error) {
	out := []string{}
	for _, raw := range given {
		tag, err := tagName(raw)
		if err != nil {
			return nil, err
		}
		if !containsString(out, tag) {
			out = append(out, tag)
		}
	}
	if len(out) > securityTagsMost {
		return nil, errBad("a finding has at most %d tags, not %d", securityTagsMost, len(out))
	}
	return out, nil
}

// asSeenBy is a finding as a caller gets it back after changing it: the human whole, the holder
// of a token as a token reads it, and one that may not read with its code and how it stands.
func asSeenBy(f gen.SecurityFinding, who Caller) gen.SecurityFinding {
	switch {
	case who.Human:
		return f
	case who.Token != nil && who.Token.Read:
		return forToken(f)
	}
	return gen.SecurityFinding{Id: f.Id, Code: f.Code, State: f.State, Stack: []gen.StackPart{}, Advisories: []string{}, Links: []string{}, Tags: []gen.SecurityTag{}, Words: []gen.SecurityWord{}}
}

// taggable finds a finding that a caller may tag: the human any, the holder of a token with write
// any that was not removed.
func (s *Service) taggable(ctx context.Context, t *txn, ref string, who Caller) (securityRef, error) {
	var f securityRef
	if err := changesSecurity(who); err != nil {
		return f, err
	}
	f, err := s.findingByRef(ctx, t, ref)
	if err != nil {
		return f, err
	}
	var state string
	if err := t.QueryRowContext(ctx, `SELECT state FROM security_findings WHERE id = ?`, f.id).Scan(&state); err != nil {
		return f, err
	}
	if !who.Human && state == string(gen.SecurityRemoved) {
		return f, errNotFound("there is no security finding %s", clip(ref, 60))
	}
	return f, nil
}

// tagged is what follows a change of the tags of a finding: the event, which names no tag, and
// the finding as the caller gets it back.
func (s *Service) tagged(ctx context.Context, t *txn, f securityRef, who Caller) (gen.SecurityFinding, error) {
	summary := fmt.Sprintf("The human changed the tags of a security finding (%s)", f.code)
	if who.Token != nil {
		summary = fmt.Sprintf("The holder of the token %s changed the tags of a security finding (%s)", who.Token.Name, f.code)
	}
	if err := t.emit(ctx, evt{Type: "security.tagged", Actor: who.Name(), Summary: summary, Data: map[string]any{"finding_id": f.id, "code": f.code}}); err != nil {
		return gen.SecurityFinding{}, err
	}
	list, err := s.securityWhere(ctx, t, `f.id = ?`, f.id)
	if err != nil {
		return gen.SecurityFinding{}, err
	}
	return asSeenBy(list[0], who), nil
}

// setTags makes the tags of a finding what is given: what is not named is taken off, what is new
// is set by the caller, and what stays keeps who set it and when. It says whether anything changed.
func (s *Service) setTags(ctx context.Context, t *txn, findingID string, tags []string, who Caller) (bool, error) {
	rows, err := t.QueryContext(ctx, `SELECT tag FROM security_tags WHERE finding_id = ?`, findingID)
	if err != nil {
		return false, err
	}
	var have []string
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			rows.Close()
			return false, err
		}
		have = append(have, tag)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	changed, now := false, ts(s.now())
	for _, tag := range have {
		if !containsString(tags, tag) {
			changed = true
			if _, err := t.ExecContext(ctx, `DELETE FROM security_tags WHERE finding_id = ? AND tag = ?`, findingID, tag); err != nil {
				return false, err
			}
		}
	}
	for _, tag := range tags {
		if !containsString(have, tag) {
			changed = true
			if _, err := t.ExecContext(ctx, `INSERT INTO security_tags (finding_id, tag, by, created_at) VALUES (?,?,?,?)`, findingID, tag, who.Name(), now); err != nil {
				return false, err
			}
		}
	}
	return changed, nil
}

// AddSecurityTag puts a tag on a finding. One that is there stays as it is.
func (s *Service) AddSecurityTag(ctx context.Context, ref, tag string, who Caller) (gen.SecurityFinding, error) {
	var out gen.SecurityFinding
	if err := changesSecurity(who); err != nil {
		return out, err
	}
	name, err := tagName(tag)
	if err != nil {
		return out, err
	}
	err = s.write(ctx, func(t *txn) error {
		f, err := s.taggable(ctx, t, ref, who)
		if err != nil {
			return err
		}
		var has, all int
		if err := t.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE tag = ?), COUNT(*) FROM security_tags WHERE finding_id = ?`, name, f.id).Scan(&has, &all); err != nil {
			return err
		}
		switch {
		case has > 0:
			list, err := s.securityWhere(ctx, t, `f.id = ?`, f.id)
			if err != nil {
				return err
			}
			out = asSeenBy(list[0], who)
			return nil
		case all >= securityTagsMost:
			return errBad("%s has %d tags already (at most %d): take one off first", named(f, who), all, securityTagsMost)
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO security_tags (finding_id, tag, by, created_at) VALUES (?,?,?,?)`, f.id, name, who.Name(), ts(s.now())); err != nil {
			return err
		}
		out, err = s.tagged(ctx, t, f, who)
		return err
	})
	return out, err
}

// RemoveSecurityTag takes a tag off a finding.
func (s *Service) RemoveSecurityTag(ctx context.Context, ref, tag string, who Caller) (gen.SecurityFinding, error) {
	var out gen.SecurityFinding
	if err := changesSecurity(who); err != nil {
		return out, err
	}
	name := tagAsked(tag)
	err := s.write(ctx, func(t *txn) error {
		f, err := s.taggable(ctx, t, ref, who)
		if err != nil {
			return err
		}
		res, err := t.ExecContext(ctx, `DELETE FROM security_tags WHERE finding_id = ? AND tag = ?`, f.id, name)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNotFound("%s has no tag %q", named(f, who), clip(name, securityTagLength))
		}
		out, err = s.tagged(ctx, t, f, who)
		return err
	})
	return out, err
}

// tagCounts are the tags that findings have, each with how many have it: the most used first.
// The holder of a token is not told of what was removed.
func (s *Service) tagCounts(ctx context.Context, db q, who Caller) ([]gen.SecurityTagCount, error) {
	rows, err := db.QueryContext(ctx, `SELECT g.tag, COUNT(*) FROM security_tags g JOIN security_findings f ON f.id = g.finding_id WHERE f.state != ?
		GROUP BY g.tag ORDER BY COUNT(*) DESC, g.tag`, notFor(who))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []gen.SecurityTagCount{}
	for rows.Next() {
		var c gen.SecurityTagCount
		if err := rows.Scan(&c.Tag, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListSecurityTags are the tags that findings have, for the human and for the holder of a token
// with read.
func (s *Service) ListSecurityTags(ctx context.Context, who Caller) ([]gen.SecurityTagCount, error) {
	if err := readsSecurity(who); err != nil {
		return nil, err
	}
	return s.tagCounts(ctx, s.db, who)
}

// everywhere is what follows a change of a tag on every finding that has it: the event, and the
// tags there are then, for a caller that may read them.
func (s *Service) everywhere(ctx context.Context, t *txn, did string, who Caller) ([]gen.SecurityTagCount, error) {
	summary := fmt.Sprintf("The human %s a tag of the Security list", did)
	if who.Token != nil {
		summary = fmt.Sprintf("The holder of the token %s %s a tag of the Security list", who.Token.Name, did)
	}
	if err := t.emit(ctx, evt{Type: "security.tagged", Actor: who.Name(), Summary: summary}); err != nil {
		return nil, err
	}
	if readsSecurity(who) != nil {
		return []gen.SecurityTagCount{}, nil
	}
	return s.tagCounts(ctx, t, who)
}

// notFor is the state of findings that a caller does not reach: what was removed is gone for the
// holder of a token, with its tags. The human reaches everything.
func notFor(who Caller) string {
	if who.Human {
		return ""
	}
	return string(gen.SecurityRemoved)
}

// RenameSecurityTag calls a tag something else on every finding that has it and that the caller
// reaches. A finding that has both keeps the new one, once. Whoever renames a tag has set it:
// it says so from then on.
func (s *Service) RenameSecurityTag(ctx context.Context, tag string, in gen.SecurityTagRename, who Caller) ([]gen.SecurityTagCount, error) {
	if err := changesSecurity(who); err != nil {
		return nil, err
	}
	to, err := tagName(in.Name)
	if err != nil {
		return nil, err
	}
	from := tagAsked(tag)
	const reached = `finding_id IN (SELECT id FROM security_findings WHERE state != ?)`
	var out []gen.SecurityTagCount
	err = s.write(ctx, func(t *txn) error {
		var n int
		if err := t.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_tags WHERE tag = ? AND `+reached, from, notFor(who)).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return errNotFound("no finding has the tag %q", clip(from, securityTagLength))
		}
		if from != to {
			// Where both are there, the old one goes; everywhere else it gets the new name.
			if _, err := t.ExecContext(ctx, `DELETE FROM security_tags WHERE tag = ? AND finding_id IN (SELECT finding_id FROM security_tags WHERE tag = ?) AND `+reached, from, to, notFor(who)); err != nil {
				return err
			}
			if _, err := t.ExecContext(ctx, `UPDATE security_tags SET tag = ?, by = ?, created_at = ? WHERE tag = ? AND `+reached, to, who.Name(), ts(s.now()), from, notFor(who)); err != nil {
				return err
			}
		}
		out, err = s.everywhere(ctx, t, "renamed", who)
		return err
	})
	return out, err
}

// DeleteSecurityTag takes a tag off every finding that has it and that the caller reaches.
func (s *Service) DeleteSecurityTag(ctx context.Context, tag string, who Caller) ([]gen.SecurityTagCount, error) {
	if err := changesSecurity(who); err != nil {
		return nil, err
	}
	name := tagAsked(tag)
	var out []gen.SecurityTagCount
	err := s.write(ctx, func(t *txn) error {
		res, err := t.ExecContext(ctx, `DELETE FROM security_tags WHERE tag = ? AND finding_id IN (SELECT id FROM security_findings WHERE state != ?)`, name, notFor(who))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNotFound("no finding has the tag %q", clip(name, securityTagLength))
		}
		out, err = s.everywhere(ctx, t, "removed", who)
		return err
	})
	return out, err
}
