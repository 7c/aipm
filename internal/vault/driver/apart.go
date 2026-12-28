package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"time"
)

// Apart runs what a driver does at a service in a program of its own, one for each call. What
// answers there is a machine of somebody else, and it may be in the wrong hands: whatever it sends,
// it can bring down only this one program, which has one admin login and never the vault's key.
type Apart struct {
	Driver
	// Program is how to start it: it has to run Serve on its input and output.
	Program func() *exec.Cmd
}

// ErrNoAnswer is that a service did not answer in time. Others would not get an answer either.
var ErrNoAnswer = errors.New("it did not answer in time")

// mostAnswer is how much a call may answer with, in bytes.
const mostAnswer = 4 << 20

type call struct {
	Kind, Do string
	Target   Target
	Account  string
	Rights   Values
	Until    time.Time
	Next     Values // the login with the new password
	Given    map[string]Values
	// Within is how long the program has.
	Within time.Duration
}

type answer struct {
	Login    Values            `json:",omitempty"`
	Accounts []Account         `json:",omitempty"`
	Rights   []Right           `json:",omitempty"`
	Restored map[string]string `json:",omitempty"`
	Problem  string            `json:",omitempty"`
	Late     bool              `json:",omitempty"`
	Left     bool              `json:",omitempty"` // the problem is what stays of an account that is gone
}

func (a Apart) do(ctx context.Context, c call) (answer, error) {
	var out answer
	if err := ctx.Err(); err != nil {
		return out, late(err)
	}
	ctx, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	end, _ := ctx.Deadline()
	c.Kind, c.Within = a.Kind(), time.Until(end)*9/10 // so that it can still say what went wrong
	in, err := json.Marshal(c)
	if err != nil {
		return out, err
	}
	defer clear(in)
	program := a.Program()
	said := &limited{left: mostAnswer}
	program.Stdin, program.Stdout = bytes.NewReader(in), said
	if err := program.Start(); err != nil {
		return out, fmt.Errorf("the program that speaks to the service cannot be started: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- program.Wait() }()
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = program.Process.Kill()
		<-done
		return out, late(ctx.Err())
	}
	defer clear(said.Bytes())
	if err != nil || json.Unmarshal(said.Bytes(), &out) != nil {
		return answer{}, errors.New("the service answered with something that made the program stop which speaks to it")
	}
	if out.Late {
		return answer{}, ErrNoAnswer
	}
	if out.Left && c.Do == "end" {
		return answer{}, Left(OneLine(out.Problem))
	}
	if out.Problem != "" {
		return answer{}, errors.New(OneLine(out.Problem))
	}
	return out, nil
}

func late(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrNoAnswer
	}
	return err
}

// limited keeps what is written to it up to a limit.
type limited struct {
	kept bytes.Buffer // a field, for what it offers otherwise is written past the limit
	left int
}

func (l *limited) Bytes() []byte { return l.kept.Bytes() }

func (l *limited) Write(p []byte) (int, error) {
	if l.left -= len(p); l.left < 0 {
		return 0, errors.New("too long an answer")
	}
	return l.kept.Write(p)
}

func (a Apart) Check(ctx context.Context, t Target) error {
	_, err := a.do(ctx, call{Do: "check", Target: t})
	return err
}

func (a Apart) Renew(ctx context.Context, t Target, next Values) error {
	_, err := a.do(ctx, call{Do: "renew", Target: t, Next: next})
	return err
}

func (a Apart) Create(ctx context.Context, t Target, account string, rights Values, until time.Time) (Values, error) {
	out, err := a.do(ctx, call{Do: "create", Target: t, Account: account, Rights: rights, Until: until})
	return out.Login, err
}

func (a Apart) End(ctx context.Context, t Target, account string, rights Values) error {
	_, err := a.do(ctx, call{Do: "end", Target: t, Account: account, Rights: rights})
	return err
}

func (a Apart) List(ctx context.Context, t Target) ([]Account, error) {
	out, err := a.do(ctx, call{Do: "list", Target: t})
	return out.Accounts, err
}

// Others and Restore ask only a kind of service where accounts can pass on what they may do.
func (a Apart) Others(ctx context.Context, t Target, rights Values) ([]Right, error) {
	if _, ok := a.Driver.(Shares); !ok {
		return nil, nil
	}
	out, err := a.do(ctx, call{Do: "others", Target: t, Rights: rights})
	return out.Rights, err
}

func (a Apart) Restore(ctx context.Context, t Target, given map[string]Values) (map[string]string, error) {
	if _, ok := a.Driver.(Shares); !ok || len(given) == 0 {
		return nil, nil
	}
	out, err := a.do(ctx, call{Do: "restore", Target: t, Given: given})
	return out.Restored, err
}

// Serve does the one call that comes in, and writes its answer.
func Serve(in io.Reader, out io.Writer, drivers ...Driver) error {
	var c call
	if err := json.NewDecoder(in).Decode(&c); err != nil {
		return errors.New("this program is started by the vault, for one call to a service")
	}
	for _, d := range drivers {
		if d.Kind() == c.Kind {
			return json.NewEncoder(out).Encode(serve(d, c))
		}
	}
	return json.NewEncoder(out).Encode(answer{Problem: fmt.Sprintf("the kind of service %q is not known", c.Kind)})
}

func serve(d Driver, c call) (out answer) {
	ctx, stop := context.WithTimeout(context.Background(), c.Within)
	defer stop()
	defer func() {
		if r := recover(); r != nil {
			out = answer{Problem: "the service answered with something that cannot be understood"}
			if e, ok := r.(runtime.Error); ok {
				out.Problem += " (" + e.Error() + ")"
			}
		}
	}()
	var err error
	shares, _ := d.(Shares)
	switch c.Do {
	case "check":
		err = d.Check(ctx, c.Target)
	case "renew":
		err = d.Renew(ctx, c.Target, c.Next)
	case "create":
		out.Login, err = d.Create(ctx, c.Target, c.Account, c.Rights, c.Until)
	case "end":
		err = d.End(ctx, c.Target, c.Account, c.Rights)
	case "list":
		out.Accounts, err = d.List(ctx, c.Target)
	case "others":
		out.Rights, err = shares.Others(ctx, c.Target, c.Rights)
	case "restore":
		out.Restored, err = shares.Restore(ctx, c.Target, c.Given)
	default:
		err = fmt.Errorf("%q is not known", c.Do)
	}
	if left := Left(""); errors.As(err, &left) {
		return answer{Problem: string(left), Left: true}
	}
	if err != nil {
		return answer{Problem: err.Error(), Late: ctx.Err() != nil}
	}
	return out
}
