package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// byteOrderMark stands before what PowerShell writes into a file. Nobody sees it, and it is no part of the text.
const byteOrderMark = "\ufeff"

// readJSONFile reads the JSON file a command was given (- is the standard input) into into, a
// pointer to a struct. What does not fit is refused and said in plain words: a key that is only
// ignored loses what stands under it, and nobody is told. what names the content in a sentence
// ("the plan"), shape shows how it should look.
func (a *app) readJSONFile(file, what, shape string, into any) error {
	var raw []byte
	var err error
	name := file
	if file == "-" {
		name = "the input"
		raw, err = io.ReadAll(a.Stdin)
	} else {
		if !filepath.IsAbs(file) {
			file = filepath.Join(a.Cwd, file)
		}
		raw, err = os.ReadFile(file)
	}
	if err != nil {
		return err
	}
	raw = bytes.TrimPrefix(raw, []byte(byteOrderMark))
	expected := "Expected for " + what + ": " + shape
	if len(bytes.TrimSpace(raw)) == 0 {
		return fmt.Errorf("%s is empty. %s", name, expected)
	}
	var content any
	if err := json.Unmarshal(raw, &content); err == nil { // for the one mistake a Decoder misses: more text after the value
		numbers := json.NewDecoder(bytes.NewReader(raw))
		numbers.UseNumber() // as they are written: 1.0 is no whole number to Go
		_ = numbers.Decode(&content)
	} else {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			line := 1 + bytes.Count(raw[:min(int(syntax.Offset), len(raw))], []byte("\n"))
			err = fmt.Errorf("line %d: %w", line, err)
		}
		return fmt.Errorf("%s is not JSON (%w). %s", name, err, expected)
	}
	if _, ok := content.(map[string]any); !ok {
		return fmt.Errorf("%s must be a JSON object, not %s. %s", name, jsonKind(content), expected)
	}
	if err := checkJSON(content, reflect.TypeOf(into).Elem(), "", what); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("%s cannot be read: %w", what, err)
	}
	return nil
}

// jsonKind is what a person calls a JSON value.
func jsonKind(v any) string {
	switch v.(type) {
	case map[string]any:
		return "an object"
	case []any:
		return "a list"
	case string:
		return "text"
	case json.Number:
		return "a number"
	case bool:
		return "true or false"
	}
	return "null"
}

var timeType = reflect.TypeFor[time.Time]()

// checkJSON compares a JSON value with the type it is meant for. at is its place in the file,
// such as items[0].children[1], and empty for the whole.
func checkJSON(v any, t reflect.Type, at, what string) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if v == nil {
		return nil // the same as leaving it out
	}
	must := func(kind string) error { return fmt.Errorf("%s must be %s, not %s", at, kind, jsonKind(v)) }
	if t == timeType {
		s, ok := v.(string)
		if _, err := time.Parse(time.RFC3339, s); !ok || err != nil {
			return fmt.Errorf("%s must be a time such as 2030-01-31T09:00:00Z", at)
		}
		return nil
	}
	switch t.Kind() {
	case reflect.Struct:
		object, ok := v.(map[string]any)
		if !ok {
			return must("an object")
		}
		return checkJSONObject(object, t, at, what)
	case reflect.Map:
		object, ok := v.(map[string]any)
		if !ok {
			return must("an object")
		}
		for _, key := range sortedKeys(object) {
			if err := checkJSON(object[key], t.Elem(), at+"."+key, what); err != nil {
				return err
			}
		}
	case reflect.Slice:
		list, ok := v.([]any)
		if !ok {
			return must("a list")
		}
		for i := range list {
			if err := checkJSON(list[i], t.Elem(), at+"["+strconv.Itoa(i)+"]", what); err != nil {
				return err
			}
		}
	case reflect.String:
		if _, ok := v.(string); !ok {
			return must("text")
		}
	case reflect.Bool:
		if _, ok := v.(bool); !ok {
			return must("true or false")
		}
	case reflect.Int:
		n, _ := v.(json.Number)
		if _, err := strconv.Atoi(n.String()); err != nil {
			return fmt.Errorf("%s must be a whole number such as 2", at)
		}
	}
	return nil
}

// checkJSONObject looks for keys the type does not have, then into the ones it has.
func checkJSONObject(object map[string]any, t reflect.Type, at, what string) error {
	var possible []string
	types := map[string]reflect.Type{}
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		possible = append(possible, name)
		types[name] = t.Field(i).Type
	}
	var unknown []string
	known := map[string]string{} // the key in the file and the name of its field: "Title" counts as "title"
	for _, key := range sortedKeys(object) {
		i := slices.IndexFunc(possible, func(name string) bool { return strings.EqualFold(name, key) })
		if i < 0 {
			unknown = append(unknown, strconv.Quote(key))
			continue
		}
		known[key] = possible[i]
	}
	if len(unknown) > 0 {
		keys, where := "key", what
		if len(unknown) > 1 {
			keys = "keys"
		}
		if at != "" {
			where = at + " of " + what
			// The title finds the place faster than counting does.
			ref, _ := object["ref"].(string)
			title, _ := object["title"].(string)
			switch {
			case title != "" && ref != "":
				where = fmt.Sprintf("%s, %q (%s), of %s", at, title, ref, what)
			case ref != "":
				where = at + " (" + ref + ") of " + what
			}
		}
		return fmt.Errorf("unknown %s %s in %s. Possible there: %s", keys, strings.Join(unknown, ", "), where, strings.Join(possible, ", "))
	}
	for _, key := range sortedKeys(object) {
		place := known[key]
		if at != "" {
			place = at + "." + place
		}
		if err := checkJSON(object[key], types[known[key]], place, what); err != nil {
			return err
		}
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
