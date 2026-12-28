package driver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Own is a driver that somebody wrote for a kind of service which the vault does not know. It is a
// program in a folder that the vault was started with, and each call starts it once: one question on
// its input, one answer on its output, both JSON. It says once what it is for. From that the vault
// makes the forms, the ceiling and the sentences by itself, so that a mistake in the program cannot
// let through more than the owner has allowed.
//
// It runs as the vault's user and gets the admin login. So it is trusted like the vault itself, and
// only who may change the vault may put one there: see onlyOurs.
type Own struct {
	file   string
	is     description
	stderr io.Writer // what the program says beside its answers; a vault throws it away
}

// Protocol is the version of what the vault and such a program say to each other.
const Protocol = 1

// How long a program may think about what it is.
const describeTime = 10 * time.Second

type ownQuestion struct {
	Protocol int            `json:"protocol"`
	Do       string         `json:"do"`
	Seconds  int            `json:"seconds"` // how long it has
	Address  string         `json:"address,omitempty"`
	Login    Values         `json:"login,omitempty"`
	Account  string         `json:"account,omitempty"`
	Password string         `json:"password,omitempty"`
	Rights   map[string]any `json:"rights,omitempty"`
	Until    string         `json:"until,omitempty"`
}

type ownAnswer struct {
	Problem  string     `json:"problem"`
	Login    Values     `json:"login"`
	Accounts []ownThere `json:"accounts"`
	Stays    string     `json:"stays"` // what the driver could not clear away of an account that is gone
}

type ownThere struct {
	Name        string `json:"name"`
	Connections int    `json:"connections"`
}

type description struct {
	Problem  string     `json:"problem"`
	Protocol int        `json:"protocol"`
	Kind     string     `json:"kind"`
	Title    string     `json:"title"`
	Address  string     `json:"address"`
	Connects string     `json:"connects"`
	Login    []ownField `json:"login"`
	Rights   []ownField `json:"rights"`
	Gives    string     `json:"gives"`
	Renews   bool       `json:"renews"`
}

type ownField struct {
	Name     string      `json:"name"`
	Title    string      `json:"title"`
	Help     string      `json:"help"`
	Required bool        `json:"required"`
	Secret   bool        `json:"secret"`
	Long     bool        `json:"long"`
	Patterns bool        `json:"patterns"`
	Choices  []ownChoice `json:"choices"`
}

type ownChoice struct {
	Value string `json:"value"`
	Title string `json:"title"`
}

var (
	ownKind  = regexp.MustCompile(`^[a-z][a-z0-9_]{1,30}$`)
	ownName  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)
	ownValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,60}$`)
	// What can stand in a list of names. None begins with a minus sign, since a program may hand it
	// on as an argument.
	ownListed = regexp.MustCompile(`^([A-Za-z0-9_.:/@#][A-Za-z0-9_.:/@#=+-]{0,199}\*?|\*)$`)
	ownPath   = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)*$`)
)

/* ---- finding them ---- */

// OwnDrivers asks each program in a folder what it is for. It returns those that can be used, and
// why others cannot. No one of them keeps the vault from starting: it still has accounts to remove.
func OwnDrivers(ctx context.Context, folder string, known ...Driver) ([]Own, []error, error) {
	folder, err := filepath.Abs(folder)
	if err == nil {
		folder, err = filepath.EvalSymlinks(folder)
	}
	if err != nil {
		return nil, nil, err
	}
	all, err := os.ReadDir(folder)
	if err != nil {
		return nil, nil, err
	}
	if err := onlyOurs(folder); err != nil {
		return nil, nil, err
	}
	taken := map[string]string{ByHand: "the vault itself"}
	for _, d := range known {
		taken[d.Kind()] = "the vault itself"
	}
	var found []Own
	var problems []error
	for _, one := range all {
		file := filepath.Join(folder, one.Name())
		switch {
		case strings.HasPrefix(one.Name(), "."):
			continue
		case !isProgram(file):
			if isScript(file) {
				problems = append(problems, fmt.Errorf("%s may not be executed, so it is no driver: chmod +x makes it one", file))
			}
			continue
		}
		d, err := NewOwn(ctx, file, nil)
		if err == nil && taken[d.is.Kind] != "" {
			err = fmt.Errorf("%s: %s does the kind %q already", file, taken[d.is.Kind], d.is.Kind)
		}
		if err != nil {
			problems = append(problems, err)
			continue
		}
		taken[d.is.Kind] = one.Name()
		found = append(found, d)
	}
	return found, problems, nil
}

func isProgram(file string) bool {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return slices.Contains([]string{".exe", ".cmd", ".bat"}, strings.ToLower(filepath.Ext(file)))
	}
	return info.Mode().Perm()&0o111 != 0
}

func isScript(file string) bool {
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	start, _ := bufio.NewReader(f).Peek(2)
	return string(start) == "#!"
}

// NewOwn asks one program what it is for. What it says beside its answers goes to stderr, for
// whoever writes one.
func NewOwn(ctx context.Context, file string, stderr io.Writer) (Own, error) {
	file, err := filepath.Abs(file)
	if err == nil {
		file, err = filepath.EvalSymlinks(file)
	}
	if err != nil {
		return Own{}, err
	}
	if !isProgram(file) {
		return Own{}, fmt.Errorf("%s is no program that may be executed", file)
	}
	if err := onlyOurs(file); err != nil {
		return Own{}, err
	}
	d := Own{file: file, stderr: stderr}
	ctx, stop := context.WithTimeout(ctx, describeTime)
	defer stop()
	if err = d.ask(ctx, ownQuestion{Do: "describe"}, &d.is); err == nil && d.is.Problem != "" {
		err = errors.New(OneLine(d.is.Problem))
	}
	if err == nil {
		err = d.is.check()
	}
	if err != nil {
		return Own{}, fmt.Errorf("%s: %w", file, err)
	}
	return d, nil
}

// check refuses what the vault could not hold to a ceiling, or show as it is.
func (is *description) check() error {
	if is.Protocol != Protocol {
		return fmt.Errorf("it speaks protocol %d, and this vault speaks %d", is.Protocol, Protocol)
	}
	if !ownKind.MatchString(is.Kind) {
		return fmt.Errorf("its kind is %q: small letters, numbers and _, such as message_queue", is.Kind)
	}
	text := func(what string, s *string, most int, must bool) error {
		if *s = OneLine(*s); len(*s) > most || must && *s == "" {
			return fmt.Errorf("%s has to be a text of up to %d letters", what, most)
		}
		return nil
	}
	if err := errors.Join(text("title", &is.Title, 60, true), text("connects", &is.Connects, 300, false), text("gives", &is.Gives, 300, len(is.Rights) == 0)); err != nil {
		return err
	}
	if _, err := ownAddress(is.Address, is.Address, true); err != nil {
		return fmt.Errorf("address has to be an example with everything in it, such as queue1.example.com:5672 or https://queue1.example.com: %w", err)
	}
	for what, list := range map[string][]ownField{"login": is.Login, "rights": is.Rights} {
		if len(list) > 20 {
			return fmt.Errorf("%s has more than 20 fields", what)
		}
		var names []string
		for i := range list {
			f := &list[i]
			if !ownName.MatchString(f.Name) || slices.Contains(names, f.Name) {
				return fmt.Errorf("%s: %q cannot be the name of a field: small letters, numbers and _, each one once", what, f.Name)
			}
			names = append(names, f.Name)
			at := what + "." + f.Name
			if err := errors.Join(text(at+": title", &f.Title, 60, true), text(at+": help", &f.Help, 300, false)); err != nil {
				return err
			}
			if what == "rights" && (f.Secret || f.Long) {
				return fmt.Errorf("%s: rights are neither secret nor long: whoever approves them reads them", at)
			}
			if f.Patterns && (what != "rights" || len(f.Choices) > 0) {
				return fmt.Errorf("%s: patterns are for a right that is a list of names", at)
			}
			if n := len(f.Choices); n == 1 || n > 50 {
				return fmt.Errorf("%s: there have to be 2 to 50 choices, or none", at)
			}
			var values []string
			for j := range f.Choices {
				c := &f.Choices[j]
				if !ownValue.MatchString(c.Value) || slices.Contains(values, c.Value) {
					return fmt.Errorf("%s: %q cannot be a choice: letters, numbers and _.-, each one once", at, c.Value)
				}
				values = append(values, c.Value)
				if err := text(at+": the title of "+c.Value, &c.Title, 80, true); err != nil {
					return err
				}
			}
		}
	}
	if is.Renews && !slices.ContainsFunc(is.Login, func(f ownField) bool { return f.Name == "password" && f.Secret }) {
		return errors.New("it renews passwords, but its login has no secret field called password")
	}
	return nil
}

/* ---- what it is ---- */

func (d Own) File() string    { return d.file }
func (d Own) Kind() string    { return d.is.Kind }
func (d Own) Title() string   { return d.is.Title }
func (d Own) Example() string { return d.is.Address }

func ownFields(list []ownField, change func(*Field)) []Field {
	var out []Field
	for _, f := range list {
		one := Field{Name: f.Name, Title: f.Title, Help: f.Help, Required: f.Required, Secret: f.Secret, Long: f.Long}
		for _, c := range f.Choices {
			one.Choices = append(one.Choices, Choice{c.Value, c.Title})
		}
		change(&one)
		out = append(out, one)
	}
	return out
}

func (d Own) LoginFields() []Field { return ownFields(d.is.Login, func(*Field) {}) }

const ownList = "Names with commas in between"

func (d Own) RightsFields() []Field {
	return ownFields(d.is.Rights, func(f *Field) {
		if len(f.Choices) == 0 && f.Help == "" {
			f.Help = ownList
		}
	})
}

// CeilingFields come from the rights: of each choice the most, of each list the names that may be
// in it. So there is no right that the ceiling does not hold.
func (d Own) CeilingFields() []Field {
	return ownFields(d.is.Rights, func(f *Field) {
		if len(f.Choices) > 0 {
			f.Title, f.Help = f.Title+": at most", "Without a choice, nothing of it can be given"
		} else {
			f.Title, f.Help = f.Title+": only these", ownList+". A * at the end stands for everything that begins like this"
			if !f.Required {
				f.Help += ". Leave it empty and none can be given"
			}
		}
	})
}

func (d Own) Address(a string) (string, error) {
	return ownAddress(a, d.is.Address, false)
}

// ownAddress takes an address of the same form as the example, and nothing that a program could
// take for something else.
func ownAddress(a, example string, itself bool) (string, error) {
	a = strings.TrimSpace(a)
	sample, err := url.Parse(example)
	if err != nil || sample.Scheme != "https" && sample.Scheme != "http" || sample.Host == "" {
		at := strings.LastIndex(example, ":")
		if itself && at < 0 {
			return "", errors.New("the usual port is missing")
		}
		return hostPort(a, example[at+1:], example)
	}
	// It is not repeated: who pastes an address with a password in it pastes a password.
	wrong := errors.New("this is not an address: write it as " + example + ", without a user, a password or a question")
	u, err := url.Parse(a)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || u.Host == "" {
		return "", wrong
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	if !ownPath.MatchString(path) || slices.ContainsFunc(strings.Split(path, "/"), func(part string) bool { return part == "." || part == ".." }) {
		return "", wrong
	}
	port := map[string]string{"https": "443", "http": "80"}[u.Scheme]
	if port == "" {
		return "", wrong
	}
	host, err := hostPort(u.Host, port, example)
	if err != nil {
		return "", wrong
	}
	name := u.Hostname()
	ip, _ := netip.ParseAddr(name)
	if u.Scheme == "http" && sample.Scheme != "http" && name != "localhost" && !ip.IsLoopback() {
		return "", errors.New("write it with https://, or others can read the login on its way")
	}
	return u.Scheme + "://" + strings.TrimSuffix(host, ":"+port) + path, nil
}

func (d Own) Login(v Values) (Values, error) {
	fields := d.LoginFields()
	out, err := Fill(fields, v)
	if err != nil {
		return nil, err
	}
	for _, f := range fields {
		if !f.Long && strings.ContainsFunc(out[f.Name], func(r rune) bool { return r < ' ' || r == 0x7f }) {
			return nil, fmt.Errorf("%s has to be one line", f.Title)
		}
	}
	return out, nil
}

func (d Own) Connects(Values) string {
	by := fmt.Sprintf("Your own program %s signs in there. ", filepath.Base(d.file))
	if d.is.Connects == "" {
		return by + "It does not say how the login gets there, or who could read it on the way."
	}
	return by + "It says: " + d.is.Connects
}

func (Own) Key([]byte) (Values, string) { return nil, "" }

func (d Own) NewPassword(login Values) (Values, error) {
	if !d.is.Renews {
		return nil, ErrNoPassword
	}
	return newPassword(login)
}

/* ---- rights ---- */

func (f ownField) list(text string, patterns bool) ([]string, error) {
	var out []string
	for _, name := range strings.Split(text, ",") {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(out, name) {
			continue
		}
		if !ownListed.MatchString(name) || strings.Contains(name, "..") {
			return nil, fmt.Errorf("%s: %q cannot be used: letters, numbers and _.:/@#=+- are possible", f.Title, name)
		}
		if strings.HasSuffix(name, "*") && !patterns {
			return nil, fmt.Errorf("%s: %q does not name one thing. A * can only stand in a ceiling here", f.Title, name)
		}
		out = append(out, name)
	}
	if len(out) > 100 {
		return nil, fmt.Errorf("%s: these are more than 100", f.Title)
	}
	return out, nil
}

// filled checks rights, or a ceiling, in which each list may have patterns.
func (d Own) filled(fields []Field, v Values, ceiling bool) (Values, error) {
	out, err := Fill(fields, v)
	if err != nil {
		return nil, err
	}
	for i, f := range d.is.Rights {
		if len(f.Choices) > 0 || out[f.Name] == "" {
			continue
		}
		list, err := f.list(out[f.Name], f.Patterns || ceiling)
		if err != nil {
			return nil, err
		}
		if out[f.Name] = strings.Join(list, ", "); len(list) > 0 {
			continue
		}
		if delete(out, f.Name); f.Required { // there was nothing but commas
			return nil, fmt.Errorf("%s is missing", fields[i].Title)
		}
	}
	return out, nil
}

func (d Own) Rights(v Values) (Values, error)  { return d.filled(d.RightsFields(), v, false) }
func (d Own) Ceiling(v Values) (Values, error) { return d.filled(d.CeilingFields(), v, true) }

func (f ownField) rank(value string) int {
	return slices.IndexFunc(f.Choices, func(c ownChoice) bool { return c.Value == value })
}

func (d Own) Within(rights, ceiling Values) error {
	for name := range rights {
		if !slices.ContainsFunc(d.is.Rights, func(f ownField) bool { return f.Name == name }) {
			return fmt.Errorf("%q is not known here", name) // the program is another one by now
		}
	}
	for _, f := range d.is.Rights {
		wanted, most := rights[f.Name], ceiling[f.Name]
		switch {
		case wanted == "":
		case most == "":
			return fmt.Errorf("%s: nothing of it is allowed here", f.Title)
		case len(f.Choices) > 0:
			if n := f.rank(wanted); n < 0 || n > f.rank(most) {
				return fmt.Errorf("%s: %q is more than %q", f.Title, wanted, most)
			}
		default:
			allowed, err := f.list(most, true)
			if err != nil {
				return err
			}
			list, err := f.list(wanted, true)
			if err != nil {
				return err
			}
			for _, one := range list {
				if !slices.ContainsFunc(allowed, func(a string) bool {
					begin, all := strings.CutSuffix(a, "*")
					return a == one || all && strings.HasPrefix(strings.TrimSuffix(one, "*"), begin)
				}) {
					return fmt.Errorf("%s: %s is not among those allowed", f.Title, one)
				}
			}
		}
	}
	return nil
}

func (d Own) Gives(v Values) []string {
	var out []string
	if d.is.Gives != "" {
		out = append(out, d.is.Gives)
	}
	for _, f := range d.is.Rights {
		value := v[f.Name]
		if value == "" {
			continue
		}
		if n := f.rank(value); n >= 0 {
			value = f.Choices[n].Title
		}
		out = append(out, f.Title+": "+value)
	}
	if len(out) == 0 {
		return []string{"Nothing"}
	}
	return out
}

/* ---- the program ---- */

// ask starts the program for one question.
func (d Own) ask(ctx context.Context, q ownQuestion, out any) error {
	if err := ctx.Err(); err != nil {
		return late(err)
	}
	ctx, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	end, _ := ctx.Deadline()
	q.Protocol, q.Seconds = Protocol, max(1, int(time.Until(end).Seconds()*9/10)) // so that it can still say what went wrong
	in, err := json.Marshal(q)
	if err != nil {
		return err
	}
	defer clear(in)
	program := exec.CommandContext(ctx, d.file)
	program.Dir = filepath.Dir(d.file)
	program.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(strings.ToUpper(v), "AIPM_") })
	said := &limited{left: mostAnswer}
	confined := make(chan struct{}) // before that it is told nothing
	program.Stdin, program.Stdout, program.Stderr = &heldBack{confined, bytes.NewReader(append(in, '\n'))}, said, d.stderr
	alone(program)
	program.WaitDelay = time.Second // something that it started may hold on to the output
	if err = program.Start(); err == nil {
		confine(program.Process.Pid)
		close(confined)
		err = program.Wait()
		_ = sweep(program)
	}
	defer clear(said.Bytes())
	if stopped := ctx.Err(); stopped != nil {
		return late(stopped)
	}
	if said.left < 0 {
		return errors.New("the driver answered with more than anybody can read")
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) {
		return fmt.Errorf("the driver cannot be started: %w", err)
	}
	answer := json.NewDecoder(bytes.NewReader(said.Bytes()))
	answer.DisallowUnknownFields()
	wrong := answer.Decode(out)
	switch {
	case wrong != nil:
	case answer.More():
		wrong = errors.New("there is more than one answer")
	case !bytes.HasPrefix(bytes.TrimSpace(said.Bytes()), []byte("{")):
		wrong = errors.New("it is no object")
	}
	var why struct{ Problem string }
	_ = json.Unmarshal(said.Bytes(), &why)
	const tells = ". `aipm vault driver try` shows what it says"
	switch {
	case wrong != nil && exit != nil:
		return fmt.Errorf("the driver stopped (%s) without an answer"+tells, exit)
	case errors.Is(wrong, io.EOF):
		return errors.New("the driver gave no answer" + tells)
	case wrong != nil:
		return fmt.Errorf("the answer of the driver cannot be read: %w", wrong)
	case exit != nil && why.Problem == "": // then it has not done what it says
		return fmt.Errorf("the driver stopped (%s) without saying why"+tells, exit)
	}
	return nil
}

// heldBack is read only when something has happened.
type heldBack struct {
	until <-chan struct{}
	io.Reader
}

func (h *heldBack) Read(p []byte) (int, error) {
	<-h.until
	return h.Reader.Read(p)
}

func (d Own) do(ctx context.Context, q ownQuestion) (ownAnswer, error) {
	var out ownAnswer
	if err := d.ask(ctx, q, &out); err != nil {
		return ownAnswer{}, err
	}
	if out.Problem != "" {
		return ownAnswer{}, errors.New(OneLine(out.Problem))
	}
	return out, nil
}

func (d Own) Check(ctx context.Context, t Target) error {
	_, err := d.do(ctx, ownQuestion{Do: "check", Address: t.Address, Login: t.Login})
	return err
}

func (d Own) Renew(ctx context.Context, t Target, next Values) error {
	if !d.is.Renews {
		return ErrNoPassword
	}
	secret, err := passwordOf(next)
	if err != nil {
		return err
	}
	_, err = d.do(ctx, ownQuestion{Do: "renew", Address: t.Address, Login: t.Login, Password: secret})
	return err
}

// given are the rights as the program gets them: a list is one there too.
func (d Own) given(rights Values) map[string]any {
	out := map[string]any{}
	for _, f := range d.is.Rights {
		value := rights[f.Name]
		switch {
		case value == "":
		case len(f.Choices) > 0:
			out[f.Name] = value
		default:
			out[f.Name] = strings.Split(value, ", ")
		}
	}
	return out
}

func (d Own) Create(ctx context.Context, t Target, account string, rights Values, until time.Time) (Values, error) {
	if err := ours(account); err != nil {
		return nil, err
	}
	secret, err := password()
	if err != nil {
		return nil, err
	}
	out, err := d.do(ctx, ownQuestion{Do: "create", Address: t.Address, Login: t.Login, Account: account, Password: secret, Rights: d.given(rights), Until: until.UTC().Format(time.RFC3339)})
	if err != nil {
		return nil, err
	}
	if len(out.Login) > 20 {
		return nil, errors.New("the driver answered with a login of more than 20 parts")
	}
	login := Values{"address": t.Address, "user": account, "password": secret}
	for name, value := range out.Login {
		if !ownName.MatchString(name) || len(value) > 32<<10 || strings.ContainsRune(value, 0) {
			return nil, fmt.Errorf("the driver answered with a login in which %q cannot be used: its parts have names of small letters, numbers and _", OneLine(name))
		}
		login[name] = value
	}
	maps.DeleteFunc(login, func(_, value string) bool { return value == "" })
	return login, nil
}

// End has the program remove an account, and believes it only when the account is not listed any more.
func (d Own) End(ctx context.Context, t Target, account string, rights Values) error {
	if err := ours(account); err != nil {
		return err
	}
	out, err := d.do(ctx, ownQuestion{Do: "end", Address: t.Address, Login: t.Login, Account: account, Rights: d.given(rights)})
	if err != nil {
		return err
	}
	there, err := d.List(ctx, t)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(there, func(a Account) bool { return a.Name == account }) {
		return errors.New("the driver says that the account is removed, and still lists it")
	}
	if stays := OneLine(out.Stays); stays != "" {
		return Left(stays)
	}
	return nil
}

func (d Own) List(ctx context.Context, t Target) ([]Account, error) {
	out, err := d.do(ctx, ownQuestion{Do: "list", Address: t.Address, Login: t.Login})
	if err != nil {
		return nil, err
	}
	if out.Accounts == nil {
		return nil, errors.New("the driver answered without a list of the accounts")
	}
	var all []Account
	for _, a := range out.Accounts {
		// The service may write a name in capitals. Those that do not fit are not the vault's.
		if name := strings.ToLower(a.Name); accountOf.MatchString(name) {
			all = append(all, Account{name, max(0, a.Connections)})
		}
	}
	return all, nil
}
