package driver

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// resp speaks the protocol of Redis, version 2, as far as the vault needs it: one question, one
// answer. Whatever the server sends has its limits.
type resp struct {
	ctx  context.Context
	conn net.Conn
	in   *bufio.Reader
	stop func() bool
}

const (
	respMostText  = 16 << 20 // of one text
	respMostItems = 1 << 16  // of one answer, with all that is in it
	respMostDepth = 8
	respMostLine  = 4096
)

// redisError is what the server says instead of an answer: a word, and a sentence for people.
type redisError struct{ code, text string }

func (e redisError) Error() string { return OneLine(e.text) }

var errNoRedis = errors.New("whatever answers there cannot be understood: it does not speak as Redis does. If it wants encryption, choose that its certificate is checked")

func newResp(ctx context.Context, conn net.Conn) *resp {
	r := &resp{ctx: ctx, conn: conn, in: bufio.NewReaderSize(conn, respMostLine)}
	r.stop = context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	return r
}

func (r *resp) close() {
	r.stop()
	r.conn.Close()
}

func (r *resp) wait(d time.Duration) error {
	select {
	case <-r.ctx.Done():
		return r.ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// call asks one thing. The answer is a string, an int64, nothing, or a list of these.
func (r *resp) call(words ...string) (any, error) {
	var out strings.Builder
	fmt.Fprintf(&out, "*%d\r\n", len(words))
	for _, w := range words {
		fmt.Fprintf(&out, "$%d\r\n%s\r\n", len(w), w)
	}
	_, err := io.WriteString(r.conn, out.String())
	var answer any
	if err == nil {
		left := respMostItems
		answer, err = r.read(0, &left)
	}
	if err != nil && r.ctx.Err() != nil {
		return nil, r.ctx.Err()
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, errors.New("the server ended the connection")
	}
	return answer, err
}

func (r *resp) do(words ...string) error {
	answer, err := r.call(words...)
	if err == nil && answer != "OK" {
		err = errNoRedis
	}
	return err
}

func (r *resp) text(words ...string) (string, error) {
	answer, err := r.call(words...)
	text, ok := answer.(string)
	if err == nil && !ok {
		err = errNoRedis
	}
	return text, err
}

func (r *resp) list(words ...string) ([]string, error) {
	answer, err := r.call(words...)
	if err != nil {
		return nil, err
	}
	all, ok := answer.([]any)
	out := make([]string, len(all))
	for i, one := range all {
		if out[i], ok = one.(string); !ok {
			break
		}
	}
	if !ok {
		return nil, errNoRedis
	}
	return out, nil
}

func (r *resp) line() (string, error) {
	raw, err := r.in.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) || err == nil && len(raw) < 3 {
		return "", errNoRedis
	} else if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(raw[:len(raw)-1]), "\r"), nil
}

func (r *resp) read(depth int, left *int) (any, error) {
	if *left--; *left < 0 || depth > respMostDepth {
		return nil, errors.New("the server answered with more than it can have to say")
	}
	line, err := r.line()
	if err != nil {
		return nil, err
	}
	n, number := strconv.ParseInt(line[1:], 10, 64)
	switch line[0] {
	case '+':
		return line[1:], nil
	case '-':
		code, _, _ := strings.Cut(line[1:], " ")
		return nil, redisError{code, line[1:]}
	case ':':
		if number == nil {
			return n, nil
		}
	case '$':
		if number != nil || n < -1 {
			break
		}
		if n == -1 {
			return nil, nil
		}
		if n > respMostText {
			return nil, errors.New("the server answered with more than it can have to say")
		}
		text, err := io.ReadAll(io.LimitReader(r.in, n+2)) // it takes only as much memory as comes
		if err != nil {
			return nil, err
		}
		if int64(len(text)) != n+2 {
			return nil, io.ErrUnexpectedEOF
		}
		return string(text[:n]), nil
	case '*':
		if number != nil || n < -1 {
			break
		}
		var out []any
		for range max(n, 0) {
			one, err := r.read(depth+1, left)
			if err != nil {
				return nil, err
			}
			out = append(out, one)
		}
		return out, nil
	}
	return nil, errNoRedis
}
