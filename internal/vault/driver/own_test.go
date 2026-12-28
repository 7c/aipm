package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

/* ---- a small service with a driver of its own ---- */

// queueState is what the service knows: its admin's password, and the accounts there.
type queueState struct {
	Admin string
	There map[string]string
	Until string
}

const queueIs = `{"protocol": 1, "kind": "queue", "title": "Message queue", "address": "queue1.example.com:5672", "connects": "Over TLS, which it checks",
  "login": [{"name": "user", "title": "Admin user", "required": true}, {"name": "password", "title": "Password", "secret": true, "required": true}, {"name": "certificate", "title": "Certificate", "long": true}],
  "rights": [{"name": "level", "title": "What it may do", "required": true, "choices": [{"value": "read", "title": "Read"}, {"value": "write", "title": "Read and write"}, {"value": "manage", "title": "Everything"}]},
             {"name": "queues", "title": "Queues", "required": true, "patterns": true}, {"name": "topics", "title": "Topics"}],
  "renews": true}`

// ownProgram is the driver, run by TestMain. Some admin users make it do something wrong.
func ownProgram(file string) {
	var q ownQuestion
	if err := json.NewDecoder(os.Stdin).Decode(&q); err != nil {
		os.Exit(9)
	}
	if q.Do == "describe" {
		fmt.Println(queueIs)
		return
	}
	var is queueState
	raw, _ := os.ReadFile(file)
	_ = json.Unmarshal(raw, &is)
	say := func(v any) { _ = json.NewEncoder(os.Stdout).Encode(v) }
	if q.Protocol != 1 || q.Address != "queue1.example.com:5672" || q.Login["password"] != is.Admin || q.Seconds < 1 {
		say(map[string]any{"problem": "the server does not take this login\n\x1b[31m"})
		return
	}
	switch q.Login["user"] {
	case "crashes":
		fmt.Fprintln(os.Stderr, "it fell over")
		os.Exit(3)
	case "silent":
		return
	case "talks":
		fmt.Print(strings.Repeat("x", 2*mostAnswer))
		return
	case "chats":
		fmt.Println("connected")
	case "twice":
		fmt.Println("{}")
	case "mistypes":
		fmt.Println(`{"acounts": []}`)
		return
	case "numbers":
		fmt.Println(`{"login": {"port": 5672}}`)
		return
	case "names":
		fmt.Println(`{"login": {"API key": "x"}}`)
		return
	case "token":
		if q.Do == "create" {
			say(map[string]any{"login": Values{"user": "", "password": "", "token": "t-" + q.Password[:4], "level": q.Rights["level"].(string)}})
			return
		}
	case "stays":
		if q.Do == "end" {
			delete(is.There, q.Account)
			raw, _ = json.Marshal(is)
			_ = os.WriteFile(file, raw, 0o600)
			say(map[string]any{"stays": "Its queue has 3 messages\nthat nobody reads"})
			return
		}
	case "leaves":
		if q.Do == "end" {
			say(map[string]any{})
			return
		}
	case "environment":
		out := Values{"secret": os.Getenv("AIPM_VAULT_SECRET"), "path": os.Getenv("PATH")}
		out["folder"], _ = os.Getwd()
		say(map[string]any{"login": out})
		return
	}
	switch q.Do {
	case "create":
		is.There[q.Account] = fmt.Sprint(q.Password, q.Rights)
		is.Until = q.Until
	case "end":
		delete(is.There, q.Account)
	case "renew":
		is.Admin = q.Password
	case "list":
		all := []ownThere{{"root", 1}, {"aipm_X; rm", 1}}
		for name := range is.There {
			all = append(all, ownThere{name, len(name) - 11})
		}
		say(map[string]any{"accounts": all})
		return
	}
	raw, _ = json.Marshal(is)
	_ = os.WriteFile(file, raw, 0o600)
	say(map[string]any{})
}

// ownFolder has room for drivers, and belongs to nobody else.
func ownFolder(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(dir, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// written is a program that somebody wrote for the shell.
func written(t *testing.T, file, text string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("there is no shell for these programs")
	}
	if err := os.WriteFile(file, []byte("#!/bin/sh\n"+text+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return file
}

func queue(t *testing.T) (d Own, now func() queueState) {
	t.Helper()
	dir := ownFolder(t)
	file := filepath.Join(dir, ".state")
	if err := os.WriteFile(file, []byte(`{"Admin": "S3cret", "There": {"aipm_other_1": "x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	program := written(t, filepath.Join(dir, "queue.sh"), "AIPM_TEST_OWN='"+file+"' exec '"+os.Args[0]+"'")
	d, err := NewOwn(bg, program, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d, func() (s queueState) {
		raw, _ := os.ReadFile(file)
		_ = json.Unmarshal(raw, &s)
		return s
	}
}

func atQueue(user string) Target {
	return Target{Address: "queue1.example.com:5672", Login: Values{"user": user, "password": "S3cret"}}
}

/* ---- the tests ---- */

func TestADriverOfYourOwn(t *testing.T) {
	d, now := queue(t)
	if d.Kind() != "queue" || d.Title() != "Message queue" || d.Example() != "queue1.example.com:5672" || filepath.Base(d.File()) != "queue.sh" {
		t.Errorf("it is %+v", d)
	}
	if text := d.Connects(nil); text != "Your own program queue.sh signs in there. It says: Over TLS, which it checks" {
		t.Error(text)
	}
	if a, err := d.Address("QUEUE1.example.com"); err != nil || a != "QUEUE1.example.com:5672" {
		t.Error(a, err)
	}
	if err := d.Check(bg, atQueue("vault")); err != nil {
		t.Error(err)
	}
	wrong := atQueue("vault")
	wrong.Login["password"] = "guessed"
	if err := d.Check(bg, wrong); err == nil || err.Error() != "the server does not take this login [31m" {
		t.Errorf("another password: %q", err)
	}

	rights := Values{"level": "write", "queues": "shop.*, mail"}
	login, err := d.Create(bg, atQueue("vault"), "aipm_shop_1", rights, time.Date(2027, 1, 2, 3, 4, 5, 0, time.FixedZone("", 7200)))
	if err != nil || login["user"] != "aipm_shop_1" || login["address"] != "queue1.example.com:5672" || !ownPassword.MatchString(login["password"]) || len(login) != 3 {
		t.Fatalf("made: %v %v", login, err)
	}
	if is := now(); is.There["aipm_shop_1"] != login["password"]+"map[level:write queues:[shop.* mail]]" || is.Until != "2027-01-02T01:04:05Z" {
		t.Errorf("it was told %+v", is)
	}
	there, err := d.List(bg, atQueue("vault"))
	slices.SortFunc(there, func(a, b Account) int { return strings.Compare(a.Name, b.Name) })
	if err != nil || !slices.Equal(there, []Account{{"aipm_other_1", 1}, {"aipm_shop_1", 0}}) {
		t.Errorf("listed: %v %v", there, err)
	}
	for range 2 {
		if err := d.End(bg, atQueue("vault"), "aipm_shop_1", rights); err != nil {
			t.Error(err)
		}
	}
	if is := now(); len(is.There) != 1 {
		t.Errorf("left: %v", is.There)
	}
	for _, err := range []error{d.End(bg, atQueue("vault"), "root", rights), func() error { _, err := d.Create(bg, atQueue("vault"), "root", rights, soon()); return err }()} {
		if err == nil || !strings.Contains(err.Error(), "not an account of the vault") {
			t.Errorf("an account of others: %v", err)
		}
	}

	next, err := d.NewPassword(atQueue("vault").Login)
	if err != nil || next["user"] != "vault" {
		t.Fatal(next, err)
	}
	if err := d.Renew(bg, atQueue("vault"), next); err != nil {
		t.Fatal(err)
	}
	if err := d.Check(bg, atQueue("vault")); err == nil {
		t.Error("the old password still works")
	}
	if err := d.Check(bg, Target{Address: "queue1.example.com:5672", Login: next}); err != nil {
		t.Error(err)
	}
	if err := d.Renew(bg, atQueue("vault"), Values{"password": "mine"}); err == nil {
		t.Error("a password that the vault has not made")
	}
}

// A driver knows what of an account it cannot clear away.
func TestWhatStaysAtAServiceOfYourOwn(t *testing.T) {
	d, _ := queue(t)
	target := atQueue("stays")
	const account = "aipm_web_shop_live0029"
	if _, err := d.Create(bg, target, account, Values{"level": "read", "queues": "shop"}, soon()); err != nil {
		t.Fatal(err)
	}
	left := Left("")
	if err := d.End(bg, target, account, Values{"level": "read", "queues": "shop"}); !errors.As(err, &left) || left != "Its queue has 3 messages that nobody reads" {
		t.Errorf("%v", err)
	}
	if there, _ := d.List(bg, target); slices.Contains(accountNames(there), account) {
		t.Error("and the account is still there")
	}
}

func TestADriverOfYourOwnThatIsWrong(t *testing.T) {
	d, _ := queue(t)
	t.Setenv("AIPM_VAULT_SECRET", "of the vault")
	make := func(user string) (Values, error) { return d.Create(bg, atQueue(user), "aipm_x_1", nil, soon()) }
	for user, says := range map[string]string{
		"crashes": "stopped (exit status 3) without an answer. `aipm vault driver try` shows", "silent": "gave no answer", "talks": "more than anybody can read",
		"chats": "cannot be read", "twice": "more than one answer", "mistypes": `unknown field "acounts"`, "numbers": "cannot be read", "names": `"API key" cannot be used`,
	} {
		if login, err := make(user); err == nil || !strings.Contains(err.Error(), says) || strings.Contains(err.Error(), "S3cret") || login != nil {
			t.Errorf("%s: %v, %q", user, login, err)
		}
	}
	if err := d.End(bg, atQueue("leaves"), "aipm_other_1", nil); err == nil || !strings.Contains(err.Error(), "still lists it") {
		t.Errorf("it is not gone: %v", err)
	}
	if login, err := d.Create(bg, atQueue("token"), "aipm_x_1", Values{"level": "read"}, soon()); err != nil || !maps.Equal(login, Values{"address": "queue1.example.com:5672", "token": login["token"], "level": "read"}) || len(login["token"]) != 6 {
		t.Errorf("a token in place of a password: %v %v", login, err)
	}
	if login, err := make("environment"); err != nil || login["secret"] != "" || login["path"] != os.Getenv("PATH") || login["folder"] != filepath.Dir(d.File()) {
		t.Errorf("around it: %v %v", login, err)
	}

	var said strings.Builder
	d.stderr = &said
	if _, err := make("crashes"); err == nil || said.String() != "it fell over\n" {
		t.Errorf("for whoever tries it: %q %v", said.String(), err)
	}
}

// A driver that has failed has not done what it was asked, whatever else it says.
func TestWhatADriverSaysThatHasFailed(t *testing.T) {
	answers := func(list, other string) Own {
		return Own{file: written(t, filepath.Join(ownFolder(t), "a"), "read q; case \"$q\" in *'\"do\":\"list\"'*) "+list+";; *) "+other+";; esac")}
	}
	for name, c := range map[string]struct{ list, other, says string }{
		"it says yes to everything, and fails":    {`echo '{"accounts": []}'`, "echo '{}'; exit 1", "stopped (exit status 1) without saying why"},
		"its list is empty, and it is killed":     {`echo '{"accounts": []}'; kill -9 $$`, "echo '{}'", "stopped (signal: killed) without saying why"},
		"it says why, and fails":                  {`echo '{"accounts": []}'`, `echo '{"problem": "it is in use"}'; exit 1`, "it is in use"},
		"it answers null":                         {"echo null", "echo null", "cannot be read"},
		"it forgets the list":                     {"echo '{}'", "echo '{}'", "without a list of the accounts"},
		"its list is null":                        {`echo '{"accounts": null}'`, "echo '{}'", "without a list of the accounts"},
		"the service writes names in its own way": {`echo '{"accounts": [{"name": "AIPM_Shop_1", "connections": 3}]}'`, "echo '{}'", "still lists it"},
	} {
		if err := answers(c.list, c.other).End(bg, Target{Address: "x"}, "aipm_shop_1", nil); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := answers(`echo '{"accounts": []}'`, "echo '{}'").End(bg, Target{Address: "x"}, "aipm_shop_1", nil); err != nil {
		t.Errorf("and one that does it right: %v", err)
	}
}

// A hostile service may send without end. That must not take the memory of the vault's machine.
func TestHowMuchMemoryADriverMayTake(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("there is no way to set it from outside")
	}
	d := Own{file: written(t, filepath.Join(ownFolder(t), "a"), `read q; echo "{\"login\": {\"most\": \"$(ulimit -d)\"}}"`)}
	login, err := d.Create(bg, Target{Address: "x"}, "aipm_shop_1", nil, soon())
	if err != nil || login["most"] != fmt.Sprint(2<<20) {
		t.Errorf("%v %v", login, err)
	}
}

func TestADriverThatNeverEnds(t *testing.T) {
	dir := ownFolder(t)
	d := Own{file: written(t, filepath.Join(dir, "a"), "sleep 60 & echo $! > "+dir+"/child; wait")}
	ctx, stop := context.WithTimeout(bg, 500*time.Millisecond)
	defer stop()
	began := time.Now()
	if err := d.Check(ctx, Target{}); !errors.Is(err, ErrNoAnswer) || time.Since(began) > 10*time.Second {
		t.Errorf("after %v: %v", time.Since(began), err)
	}
	ends := func(file string) {
		child, _ := os.ReadFile(filepath.Join(dir, file))
		for i := 0; ; i++ {
			state, err := os.ReadFile("/proc/" + strings.TrimSpace(string(child)) + "/stat")
			if err != nil || strings.Contains(string(state), ") Z ") {
				return
			}
			if i > 50 {
				t.Fatalf("%s: what it started still runs", file)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	ends("child")
	// One that ends and leaves something behind has answered all the same.
	d = Own{file: written(t, filepath.Join(dir, "b"), "sleep 60 & echo $! > "+dir+"/left; echo '{}'")}
	began = time.Now()
	if err := d.Check(bg, Target{}); err != nil || time.Since(began) > 20*time.Second {
		t.Errorf("after %v: %v", time.Since(began), err)
	}
	ends("left") // it may hold the admin login
	gone, now := context.WithCancel(bg)
	now()
	if err := d.Check(gone, Target{}); !errors.Is(err, context.Canceled) {
		t.Errorf("nobody waits: %v", err)
	}
}

func TestWhatADriverOfYourOwnMayBe(t *testing.T) {
	good := func() map[string]any {
		var is map[string]any
		_ = json.Unmarshal([]byte(queueIs), &is)
		return is
	}
	type is = map[string]any
	list := func(all ...any) []any { return all }
	field := func(more is) is {
		out := is{"name": "x", "title": "X"}
		maps.Copy(out, more)
		return out
	}
	yes, no := is{"value": "yes", "title": "Yes"}, is{"value": "no", "title": "No"}
	for name, c := range map[string]struct {
		change is
		says   string // nothing when it is fine
	}{
		"as it is":                      {is{}, ""},
		"without rights":                {is{"rights": nil, "gives": "A token for the API"}, ""},
		"with an address of the web":    {is{"address": "https://queue1.example.com:15672"}, ""},
		"without a login":               {is{"login": nil, "renews": false}, ""},
		"another protocol":              {is{"protocol": 2}, "speaks protocol 2"},
		"something it wants to tell":    {is{"problem": "curl is\nmissing"}, "curl is missing"},
		"no kind":                       {is{"kind": ""}, "its kind is"},
		"a kind with a space":           {is{"kind": "a b"}, "its kind is"},
		"no title":                      {is{"title": " \n "}, "title has to be"},
		"a long title":                  {is{"title": strings.Repeat("x", 61)}, "title has to be"},
		"a long sentence":               {is{"connects": strings.Repeat("x", 301)}, "connects has to be"},
		"no usual port":                 {is{"address": "queue1.example.com"}, "usual port"},
		"no address":                    {is{"address": ""}, "address has to be"},
		"an address with a password":    {is{"address": "https://a:b@queue1.example.com"}, "address has to be"},
		"neither rights nor a sentence": {is{"rights": nil}, "gives has to be"},
		"the same field twice":          {is{"rights": list(field(nil), field(nil))}, `"x" cannot be the name`},
		"a field with a space":          {is{"rights": list(field(is{"name": "a b"}))}, "cannot be the name"},
		"a field without a title":       {is{"rights": list(field(is{"title": ""}))}, "rights.x: title"},
		"a long help":                   {is{"login": list(field(is{"help": strings.Repeat("x", 301)})), "renews": false}, "login.x: help"},
		"a secret right":                {is{"rights": list(field(is{"secret": true}))}, "neither secret nor long"},
		"a long right":                  {is{"rights": list(field(is{"long": true}))}, "neither secret nor long"},
		"patterns in a login":           {is{"login": list(field(is{"patterns": true})), "renews": false}, "patterns are for a right"},
		"patterns of choices":           {is{"rights": list(field(is{"patterns": true, "choices": list(no, yes)}))}, "patterns are for a right"},
		"one choice":                    {is{"rights": list(field(is{"choices": list(yes)}))}, "2 to 50 choices"},
		"the same choice twice":         {is{"rights": list(field(is{"choices": list(yes, yes)}))}, "cannot be a choice"},
		"a choice with a comma":         {is{"rights": list(field(is{"choices": list(yes, is{"value": "a,b", "title": "x"})}))}, "cannot be a choice"},
		"a choice without a title":      {is{"rights": list(field(is{"choices": list(yes, is{"value": "a"})}))}, "title of a"},
		"21 fields":                     {is{"rights": slices.Repeat(list(field(nil)), 21)}, "more than 20"},
		"no password to renew":          {is{"login": list(field(nil))}, "no secret field called password"},
		"a password that is shown":      {is{"login": list(field(is{"name": "password"}))}, "no secret field called password"},
		"a word it does not know":       {is{"renew": true}, `unknown field "renew"`},
	} {
		one := good()
		maps.Copy(one, c.change)
		raw, _ := json.Marshal(one)
		var d description
		answer := json.NewDecoder(strings.NewReader(string(raw)))
		answer.DisallowUnknownFields()
		err := answer.Decode(&d)
		if err == nil && d.Problem != "" {
			err = errors.New(OneLine(d.Problem))
		}
		if err == nil {
			err = d.check()
		}
		if c.says == "" && err != nil || c.says != "" && (err == nil || !strings.Contains(err.Error(), c.says)) {
			t.Errorf("%s: %v", name, err)
		}
		// And the same through the program itself.
		file := written(t, filepath.Join(ownFolder(t), "a"), "cat <<'EOF'\n"+string(raw)+"\nEOF")
		if _, again := NewOwn(bg, file, nil); (again == nil) != (err == nil) || err != nil && !strings.Contains(again.Error(), c.says) {
			t.Errorf("%s, asked: %v", name, again)
		}
	}
}

func TestTheRightsOfADriverOfYourOwn(t *testing.T) {
	d, _ := queue(t)
	ceilings := d.CeilingFields()
	if len(ceilings) != 3 || ceilings[0].Title != "What it may do: at most" || !ceilings[0].Required || ceilings[1].Title != "Queues: only these" || ceilings[2].Required {
		t.Errorf("the ceiling asks for %+v", ceilings)
	}
	ceiling, err := d.Ceiling(Values{"level": "write", "queues": "shop.*, mail,, mail"})
	if err != nil || !maps.Equal(ceiling, Values{"level": "write", "queues": "shop.*, mail"}) {
		t.Fatal(ceiling, err)
	}
	if all := d.Gives(ceiling); !slices.Equal(all, []string{"What it may do: Read and write", "Queues: shop.*, mail"}) {
		t.Errorf("%q", all)
	}
	for name, c := range map[string]struct {
		rights Values
		says   string
	}{
		"less":                        {Values{"level": "read", "queues": "shop.orders"}, ""},
		"the same":                    {Values{"level": "write", "queues": "mail,shop.*"}, ""},
		"a part of a pattern":         {Values{"level": "write", "queues": "shop.eu.*"}, ""},
		"more":                        {Values{"level": "manage", "queues": "mail"}, `"manage" is more than "write"`},
		"another queue":               {Values{"level": "read", "queues": "mail, bank"}, "bank is not among those allowed"},
		"a wider pattern":             {Values{"level": "read", "queues": "sho*"}, "sho* is not among"},
		"everything":                  {Values{"level": "read", "queues": "*"}, "* is not among"},
		"a pattern of one name":       {Values{"level": "read", "queues": "mail*"}, "mail* is not among"},
		"what the ceiling leaves out": {Values{"level": "read", "queues": "mail", "topics": "news"}, "Topics: nothing of it is allowed"},
		"nothing":                     {Values{}, "What it may do is missing"},
		"no queue":                    {Values{"level": "read", "queues": " , ,"}, "Queues is missing"},
		"a level that is not there":   {Values{"level": "admin", "queues": "mail"}, `cannot be "admin"`},
		"a pattern that is none":      {Values{"level": "read", "queues": "mail", "topics": "news*"}, "A * can only stand in a ceiling here"},
		"an argument of a program":    {Values{"level": "read", "queues": "--all"}, "cannot be used"},
		"a way out":                   {Values{"level": "read", "queues": "shop.../bank"}, "cannot be used"},
		"words for a shell":           {Values{"level": "read", "queues": "mail$(id)"}, "cannot be used"},
		"a pattern in the middle":     {Values{"level": "read", "queues": "a*b"}, "cannot be used"},
		"too many": {Values{"level": "read", "queues": func() string {
			var all []string
			for i := range 101 {
				all = append(all, fmt.Sprint("q", i))
			}
			return strings.Join(all, ",")
		}()}, "more than 100"},
	} {
		rights, err := d.Rights(c.rights)
		if err == nil {
			err = d.Within(rights, ceiling)
		}
		if c.says == "" && err != nil || c.says != "" && (err == nil || !strings.Contains(err.Error(), c.says)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// What was written down for another program of this kind is held to this one.
	for name, rights := range map[string]Values{"a right that is gone": {"level": "read", "vhost": "x"}, "a choice that is gone": {"level": "admin"}} {
		if err := d.Within(rights, Values{"level": "manage", "vhost": "x"}); err == nil {
			t.Error(name)
		}
	}
	if err := d.Within(Values{"level": "read"}, Values{"level": "admin"}); err == nil {
		t.Error("a ceiling that is gone allows something")
	}
	if all := (Own{is: description{Gives: "A token"}}).Gives(nil); !slices.Equal(all, []string{"A token"}) {
		t.Errorf("%q", all)
	}
}

func TestTheAddressAndLoginOfADriverOfYourOwn(t *testing.T) {
	at := func(example string) Own { return Own{file: "/a/b", is: description{Address: example}} }
	for _, c := range []struct{ example, typed, want string }{
		{"queue1.example.com:5672", "10.0.0.7", "10.0.0.7:5672"},
		{"queue1.example.com:5672", "-oProxyCommand=x", ""},
		{"queue1.example.com:5672", "https://queue1.example.com", ""},
		{"https://queue1.example.com", " https://queue2.example.com:443/api/ ", "https://queue2.example.com/api"},
		{"https://queue1.example.com", "https://queue2.example.com:8443", "https://queue2.example.com:8443"},
		{"https://queue1.example.com", "https://[::1]:8443/a/b", "https://[::1]:8443/a/b"},
		{"https://queue1.example.com", "http://127.0.0.1:15672", "http://127.0.0.1:15672"},
		{"https://queue1.example.com", "http://localhost", "http://localhost"},
		{"https://queue1.example.com", "http://queue2.example.com", ""},
		{"http://queue1.example.com", "http://queue2.example.com", "http://queue2.example.com"},
		{"https://queue1.example.com", "queue2.example.com", ""},
		{"https://queue1.example.com", "ftp://queue2.example.com", ""},
		{"https://queue1.example.com", "https://a:S3cret@queue2.example.com", ""},
		{"https://queue1.example.com", "https://queue2.example.com?x=1", ""},
		{"https://queue1.example.com", "https://queue2.example.com/a/../b", ""},
		{"https://queue1.example.com", "https://queue2.example.com/%2e%2e", ""},
		{"https://queue1.example.com", "https://", ""},
	} {
		got, err := at(c.example).Address(c.typed)
		if got != c.want || (err == nil) != (c.want != "") || err != nil && strings.Contains(err.Error(), "S3cret") {
			t.Errorf("%s as %s: %q %v", c.typed, c.example, got, err)
		}
	}
	d, _ := queue(t)
	if v, err := d.Login(Values{"user": " vault ", "password": " x ", "certificate": "a\nb"}); err != nil || !maps.Equal(v, Values{"user": "vault", "password": " x ", "certificate": "a\nb"}) {
		t.Error(v, err)
	}
	for name, v := range map[string]Values{"two lines": {"user": "a\nb", "password": "x"}, "no password": {"user": "a"}, "something else": {"user": "a", "password": "x", "port": "1"}} {
		if _, err := d.Login(v); err == nil {
			t.Error(name)
		}
	}
	if text := at("x:1").Connects(nil); !strings.Contains(text, "does not say") {
		t.Error(text)
	}
	if _, err := at("x:1").NewPassword(Values{}); !errors.Is(err, ErrNoPassword) {
		t.Error(err)
	}
	if err := at("x:1").Renew(bg, Target{}, Values{}); !errors.Is(err, ErrNoPassword) {
		t.Error(err)
	}
}

func TestTheFolderWithDriversOfYourOwn(t *testing.T) {
	dir := ownFolder(t)
	describe := func(kind string) string {
		return `echo '{"protocol": 1, "kind": "` + kind + `", "title": "T", "address": "a.example.com:1", "gives": "Something"}'`
	}
	written(t, filepath.Join(dir, "a.sh"), describe("alpha"))
	written(t, filepath.Join(dir, "b.sh"), describe("alpha"))
	written(t, filepath.Join(dir, "c.sh"), describe("mysql"))
	written(t, filepath.Join(dir, "d.sh"), describe(ByHand))
	written(t, filepath.Join(dir, "e.sh"), "exit 1")
	written(t, filepath.Join(dir, ".hidden"), describe("hidden"))
	written(t, filepath.Join(dir, "f.sh"), describe("forgotten"))
	for file, mode := range map[string]os.FileMode{"f.sh": 0o600} {
		if err := os.Chmod(filepath.Join(dir, file), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("Read me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0o700); err != nil {
		t.Fatal(err)
	}
	found, problems, err := OwnDrivers(bg, dir, MySQL{})
	if err != nil || len(found) != 1 || found[0].Kind() != "alpha" || filepath.Base(found[0].File()) != "a.sh" {
		t.Fatalf("%v %v", found, err)
	}
	said := errors.Join(problems...).Error()
	for _, want := range []string{`b.sh: a.sh does the kind "alpha" already`, `c.sh: the vault itself does the kind "mysql"`, `d.sh: the vault itself`, "e.sh: the driver stopped (exit status 1)", "f.sh may not be executed"} {
		if !strings.Contains(said, want) {
			t.Errorf("not said: %s\nin %s", want, said)
		}
	}
	if len(problems) != 5 {
		t.Errorf("%d problems: %s", len(problems), said)
	}
	if _, _, err := OwnDrivers(bg, filepath.Join(dir, "nowhere")); err == nil {
		t.Error("there is no such folder")
	}
}

func TestOnlyWhoMayChangeTheVaultPutsADriverThere(t *testing.T) {
	outer := ownFolder(t)
	dir := filepath.Join(outer, "drivers")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := written(t, filepath.Join(dir, "a.sh"), `echo '{"protocol": 1, "kind": "alpha", "title": "T", "address": "a.example.com:1", "gives": "Something"}'`)
	link := filepath.Join(outer, "link.sh")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, link} {
		if _, err := NewOwn(bg, path, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		open string
		mode os.FileMode
	}{{file, 0o775}, {file, 0o757}, {dir, 0o775}, {outer, 0o777}} {
		was, _ := os.Stat(c.open)
		_ = os.Chmod(c.open, c.mode)
		if _, err := NewOwn(bg, link, nil); err == nil || !strings.Contains(err.Error(), "others may write to "+c.open) {
			t.Errorf("%s with %o: %v", c.open, c.mode, err)
		}
		if _, problems, err := OwnDrivers(bg, dir); err == nil && len(problems) != 1 {
			t.Errorf("%s with %o is taken from its folder", c.open, c.mode)
		}
		_ = os.Chmod(c.open, was.Mode())
	}
	// As /tmp is: everybody may put something there, and nobody can replace what others have there.
	_ = os.Chmod(outer, 0o777|os.ModeSticky)
	if _, err := NewOwn(bg, file, nil); err != nil {
		t.Error(err)
	}
	_ = os.Chmod(outer, 0o700)
	if os.Geteuid() == 0 {
		for _, path := range []string{file, dir} {
			_ = os.Chown(path, 12345, 12345)
			if _, err := NewOwn(bg, file, nil); err == nil || !strings.Contains(err.Error(), "belongs to somebody else") {
				t.Errorf("%s of another user: %v", path, err)
			}
			_ = os.Chown(path, 0, 0)
		}
	}
}
