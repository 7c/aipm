package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/7c/aipm/internal/api/gen"
)

// sshHome writes an ssh configuration and returns the home directory it is in.
func sshHome(t *testing.T, files map[string]string) string {
	t.Helper()
	home := t.TempDir()
	for name, text := range files {
		path := filepath.Join(home, ".ssh", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func serversOf(command, home string) string {
	var out []string
	for _, r := range serversIn(command, home, "workstation") {
		name := r.Name
		if r.Called != nil {
			name += "=" + *r.Called
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

func TestServersInACommand(t *testing.T) {
	home := sshHome(t, nil)
	for command, want := range map[string]string{
		"ssh db1.example.com":             "db1.example.com",
		"ssh root@db1.example.com uptime": "db1.example.com",
		"ssh -p 2222 -i ~/.ssh/key -o BatchMode=yes admin@db1 'df -h; reboot'": "db1",
		"ssh -p2222 -tt db1":                                   "db1",
		"ssh -vvp 2222 db1 ls":                                 "db1",
		"ssh -oStrictHostKeyChecking=no -4 db1":                "db1",
		"ssh ssh://root@db1.example.com:2222 uptime":           "db1.example.com",
		"/usr/bin/ssh db1":                                     "db1",
		"ssh -J jump.example.com db1":                          "db1",
		"ssh -N -L 5432:localhost:5432 db1":                    "db1",
		"ssh root@100.64.0.7":                                  "100.64.0.7",
		"ssh root@fe80::1":                                     "fe80::1",
		"scp a.txt root@db1:/tmp/":                             "db1",
		"scp -P 220 -r root@db1:/etc/x web7:/etc/":             "db1 web7",
		"scp ./a:b.txt /tmp/c:d":                               "",
		"scp 'root@[fe80::1]:/etc/x' .":                        "fe80::1",
		"scp scp://root@db1:22//etc/x .":                       "db1",
		"sftp -P 22 root@db1:/etc":                             "db1",
		"sftp db1 <<< 'ls'":                                    "db1",
		"rsync -avz --delete -e 'ssh -p 22' ./ root@db1:/srv/": "db1",
		"rsync -avze ssh --exclude 'a:b' src/ db1:/srv/":       "db1",
		"rsync --exclude=c:d rsync://mirror.example.com/x ./":  "mirror.example.com",
		"rsync -a mirror.example.com::x ./":                    "mirror.example.com",
		"rsync -a src/ dst/":                                   "",
		"mosh admin@db1 -- tmux a":                             "db1",
		"ssh-copy-id -i k.pub root@db1":                        "db1",
		"autossh -M 0 -f -N db1":                               "db1",

		"cd /srv && ssh db1 uptime; ssh web7 uptime | grep up":         "db1 web7",
		"ssh db1 uptime\nssh db1 df\n":                                 "db1",
		"(ssh db1) & wait":                                             "db1",
		"X=$(ssh db1 hostname) && echo $X":                             "db1",
		"echo `ssh db1 hostname`":                                      "db1",
		"echo \"$(ssh db1 hostname)\"":                                 "db1",
		"if ssh db1 true; then ssh web7 true; else echo no; fi":        "db1 web7",
		"for h in db1 web7; do ssh $h uptime; done":                    "db1 web7",
		"for h in db1 web7; do scp x root@${h}.example.com:/tmp; done": "db1.example.com web7.example.com",
		"HOST=db1; ssh \"$HOST\" ls":                                   "db1",
		"HOST=db1.example.com ; ssh root@$HOST":                        "db1.example.com",
		"ssh $UNKNOWN uptime":                                          "",
		"ssh root@\"$(cat host)\" uptime":                              "",
		"sudo -u deploy ssh db1":                                       "db1",
		"timeout -k 5 30 ssh db1":                                      "db1",
		"env FOO=1 nice -n 5 ssh db1":                                  "db1",
		"sshpass -p secret ssh root@db1":                               "db1",
		"sshpass -e scp x db1:/tmp":                                    "db1",
		"nohup ssh db1 > /tmp/log 2>&1 &":                              "db1",
		"bash -c 'ssh db1 uptime'":                                     "db1",
		"bash -lc \"cd /x && ssh db1\"":                                "db1",
		"ssh db1 'ssh web7 uptime'":                                    "db1 web7",
		"ssh db1 \"rsync -a /x web7:/y\"":                              "db1 web7",
		"ssh db1 bash -c \"'ssh web7'\"":                               "db1 web7",
		"ssh db1 <<'EOF'\nssh web7\nrm -rf /tmp/x\nEOF\nssh web8":      "db1 web8",
		"ls hosts | xargs -n1 -I{} ssh {} uptime":                      "",
		"SSH=\"ssh -p 220 root@db1\"; $SSH uptime":                     "db1",
		"SSH='ssh -p 220 root@db1'\n$SSH uptime; $SSH df":              "db1",
		"O='-p 220 -i key'; ssh $O root@db1 uptime":                    "db1",
		"RUN='ssh db1'; $RUN 'ssh web7 uptime'":                        "db1 web7",
		"SSH='ssh db1'; \"$SSH\" uptime":                               "",
		"H=' db1 '; ssh $H uptime":                                     "db1",
		"E=''; ssh $E db1":                                             "db1",
		"ssh \\\n  -p 22 \\\n  db1":                                    "db1",

		"echo ssh db1":                     "",
		"grep -r 'ssh db1' docs":           "",
		"git log --grep ssh":               "",
		"# ssh db1":                        "",
		"cat ~/.ssh/config":                "",
		"man ssh":                          "",
		"ssh -V":                           "",
		"ssh -Q cipher":                    "",
		"ssh -G db1":                       "",
		"ssh -O exit db1":                  "",
		"ssh-keygen -t ed25519":            "",
		"ssh-keyscan db1":                  "",
		"systemctl restart ssh db1":        "",
		"ssh git@github.com":               "",
		"ssh -T git@git.example.com":       "",
		"ssh github.com":                   "",
		"ssh -p 443 git@code.example.com":  "", // any host of repositories: the user says it
		"ssh -T -l git code.example.com":   "",
		"ssh -o User=git code.example.com": "",
		"ssh -l deploy code.example.com":   "code.example.com",
		"ssh localhost":                    "",
		"ssh root@127.0.0.1 -p 2222":       "",
		"ssh workstation":                  "",
		"ssh":                              "",
		"ssh -p":                           "",
		"ssh 'unfinished":                  "",
		"scp":                              "",
		"rsync --version":                  "",
		"":                                 "",
		"$(((((":                           "",
		"ssh -- db1":                       "db1",
		"ssh '-oProxyCommand=touch x' db1": "db1",
		"ssh 'a b' ls":                     "",

		// What is not known of a command does not hide the server that is written out in it.
		"ssh $USER@db1.example.com uptime":                 "db1.example.com",
		"scp root@db1:/var/log/app-$(date +%F).log .":      "db1",
		"scp x root@db1:$DIR/x":                            "db1",
		"rsync -a ./ root@db1:/srv/$(date +%F)/":           "db1",
		"scp x $WHERE:/tmp":                                "",
		"ssh $A.example.com":                               "",
		"ssh db$N":                                         "",
		"export HOST=db1.example.com; ssh $HOST":           "db1.example.com",
		"export A=1 HOST=db1 && ssh \"$HOST\"":             "db1",
		"local -r H=db1; ssh $H":                           "db1",
		"export HOST; ssh db1":                             "db1",
		"H=$(cat host); ssh ${H:-db1}":                     "",
		"sudo --user deploy ssh db1":                       "db1",
		"sudo --user=deploy -n ssh db1":                    "db1",
		"timeout --kill-after 5 10 ssh db1":                "db1",
		"timeout --signal=KILL 10 ssh db1":                 "db1",
		"env --unset A -u B C=1 ssh db1":                   "db1",
		"xargs --max-args 1 ssh db1":                       "db1",
		"for h in web{1,2}; do ssh $h uptime; done":        "web1 web2",
		"for h in db{08..10}.example.com; do ssh $h; done": "db08.example.com db09.example.com db10.example.com",
		"ssh db1 'echo {1,2}'; ssh web{7}":                 "db1",
		"git commit -m \"$(cat <<'EOF'\nit don't say \"why\nEOF\n)\" && ssh db1 ls": "db1",
		"echo \"$(echo \"don't (\")\" && ssh db1":                                   "db1",
		"X=$(\n  # don't\n  date\n); ssh db1":                                       "db1",
		"X=$((1<<2)); ssh db1":                                                      "db1",

		// No server, and nothing of a person's either.
		"scp user:secretpw@db1:/x .":              "",
		"ssh ssh://root:pa/ss@db1":                "",
		"ssh ssh://root:secret@db1":               "db1",
		"scp scp://root:secret@db1:22/x .":        "db1",
		"rsync --copy-as deploy:www a db1:/x":     "db1",
		"rsync --stop-at 2026-01-01T12:00 a db1:": "db1",
		"scp C:/y z":     "",
		"ssh 127.1":      "",
		"ssh 2130706433": "",
	} {
		if got := serversOf(command, home); got != want {
			t.Errorf("%q\n  goes to %q, want %q", command, got, want)
		}
	}
}

func TestServersByTheirNameInTheSSHConfiguration(t *testing.T) {
	home := sshHome(t, map[string]string{
		"config": `# mine
Include conf.d/*.conf
Host db backup
    HostName db1.example.com
    User root
Host "quoted"
	HostName=web7.example.com
Host *.lab !special.lab
    HostName %h.example.com
Host tunnel
    HostName 127.0.0.1
    Port 2222
Match user deploy
    HostName wrong.example.com
Host db
    HostName second.example.com
Match all
    ServerAliveInterval 5
Host git
    HostName git.example.com
    User git
Host *
    Compression yes
`,
		"conf.d/more.conf": "Host cache\n  hostname 100.64.0.9\n",
	})
	other := filepath.Join(home, "other")
	if err := os.WriteFile(other, []byte("Host db\n HostName elsewhere.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for command, want := range map[string]string{
		"ssh db":                                "db1.example.com=db",
		"scp x backup:/tmp":                     "db1.example.com=backup",
		"ssh DB":                                "db", // ssh takes the names of its configuration as they are written
		"ssh quoted":                            "web7.example.com=quoted",
		"ssh n1.lab":                            "n1.lab.example.com=n1.lab",
		"ssh special.lab":                       "special.lab",
		"ssh cache":                             "100.64.0.9=cache",
		"ssh tunnel":                            "",
		"ssh git":                               "",
		"ssh plain.example.com":                 "plain.example.com",
		"ssh -o HostName=direct.example.com db": "direct.example.com=db",
		"ssh -F " + other + " db":               "elsewhere.example.com=db",
		"ssh db1.example.com; ssh db":           "db1.example.com",
		"ssh db ssh cache":                      "db1.example.com=db cache", // the second name is that of another machine
	} {
		if got := serversOf(command, home); got != want {
			t.Errorf("%q goes to %q, want %q", command, got, want)
		}
	}
	// A configuration that includes itself, or cannot be read, is no reason to fail or to wait.
	loop := sshHome(t, map[string]string{"config": "Include config\nHost db\n HostName db1.example.com\n"})
	if got := serversOf("ssh db", loop); got != "db1.example.com=db" {
		t.Errorf("a configuration that includes itself: %q", got)
	}
}

// The hook runs before every command of an agent: an odd one must not hold it up.
func TestOddCommandsAreReadQuickly(t *testing.T) {
	home := sshHome(t, nil)
	for name, command := range map[string]string{
		"deep":    strings.Repeat("$(ssh db1 ", 5000),
		"nested":  strings.Repeat("bash -c \"ssh db1 ", 3000),
		"long":    "ssh db1 " + strings.Repeat("a'b\"c\\ ", 200000),
		"loops":   strings.Repeat("for h in a b c d e f g h; do ", 40) + "ssh $h.$h.$h.$h.$h",
		"heredoc": "cat <<EOF\n" + strings.Repeat("ssh x\n", 100000),
		// A value that doubles would fill the memory of the machine.
		"doubling":  "A=ssh-----------; " + strings.Repeat("A=$A$A; ", 60) + "ssh db1",
		"long ones": "A=" + strings.Repeat("x", 30000) + "; ssh " + strings.Repeat("$A", 10000),
		"brackets":  strings.Repeat("\"$(", 20000) + "ssh db1",
		"braces":    "ssh " + strings.Repeat("{a,b}", 10000),
		"numbers":   "ssh web{1..999999999}",
	} {
		began := time.Now()
		if got := serversIn(command, home, "workstation"); len(got) > maxServersSent {
			t.Errorf("%s: %d servers", name, len(got))
		}
		if took := time.Since(began); took > 2*time.Second {
			t.Errorf("%s took %s", name, took)
		}
	}
}

func FuzzServersIn(f *testing.F) {
	for _, seed := range []string{"ssh db1", "for h in a; do ssh $h; done", "bash -c 'ssh x'", "ssh a <<E\nx\nE\n", "rsync -e \"ssh -p 2\" a b:c", "$((", "`", "\\", "ssh ${a:-b}"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, command string) {
		for _, r := range serversIn(command, "/nonexistent", "workstation") {
			if strings.ContainsAny(r.Name, " \n'\"$;|&") {
				t.Errorf("%q gave %q", command, r.Name)
			}
		}
	})
}

// The hook before a shell command: AIPM hears of it only when it goes to a server, and then only
// the server's name.
func TestTheHookBeforeACommandSendsOnlyTheNamesOfServers(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = append(got, string(raw))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"exit_code":0,"stdout":"said","stderr":"","retry":false}`)
	}))
	defer srv.Close()
	dir := t.TempDir()
	home := sshHome(t, map[string]string{"config": "Host store\n  HostName db1.example.com\n"})
	env := map[string]string{"AIPM_URL": srv.URL, "USER": "tester", "HOME": home}
	hook := func(agent, payload string) string {
		t.Helper()
		got = nil
		var out bytes.Buffer
		if code := Run(Env{Args: []string{"hook", agent}, Stdin: strings.NewReader(payload), Stdout: &out, Stderr: io.Discard, Cwd: dir,
			Getenv: func(k string) string { return env[k] }, Version: "test", LookPath: nowhere}); code != 0 {
			t.Fatalf("exit %d", code)
		}
		return out.String()
	}
	claude := func(tool, command string) string {
		raw, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "session_id": "abc", "cwd": dir, "tool_name": tool,
			"tool_input": map[string]any{"command": command, "description": "Restart the private thing"}})
		return string(raw)
	}
	for _, quiet := range []string{claude("Bash", "ls -la && git status"), claude("Bash", "man ssh"), claude("Write", "ssh db1"),
		`{"hook_event_name":"PreToolUse","session_id":"abc","cwd":"` + dir + `"}`} {
		if out := hook("claude", quiet); out != "" || len(got) != 0 {
			t.Errorf("nothing leaves for %s: %q %v", quiet, out, got)
		}
	}
	if out := hook("claude", claude("Bash", "PASSWORD=secret ssh root@store 'systemctl restart private-thing'")); out != "said" || len(got) != 1 {
		t.Fatalf("AIPM hears of the server: %q %v", out, got)
	}
	var req gen.HookRequest
	if err := json.Unmarshal([]byte(got[0]), &req); err != nil || req.Ctx.Servers == nil || len(*req.Ctx.Servers) != 1 ||
		(*req.Ctx.Servers)[0].Name != "db1.example.com" || deref((*req.Ctx.Servers)[0].Called) != "store" {
		t.Fatalf("the server by its real name: %v %s", err, got[0])
	}
	for _, private := range []string{"secret", "private", "systemctl", "root@", "tool_input"} {
		if strings.Contains(got[0], private) {
			t.Errorf("%q left this machine: %s", private, got[0])
		}
	}
	if out := hook("codex", `{"hook_event_name":"PreToolUse","session_id":"abc","cwd":"`+dir+`","tool_name":"Bash","tool_input":{"command":["bash","-lc","ssh db2.example.com 'echo it'\''s'"]}}`); out != "" || len(got) != 0 {
		t.Fatalf("what is no JSON says nothing: %q %v", out, got)
	}
	if out := hook("codex", `{"hook_event_name":"PreToolUse","session_id":"abc","cwd":"`+dir+`","tool_name":"Bash","tool_input":{"command":["bash","-lc","ssh db2.example.com 'uptime'"]}}`); out != "said" || len(got) != 1 || !strings.Contains(got[0], `"db2.example.com"`) {
		t.Fatalf("a command as a list of words: %q %v", out, got)
	}
	ag := func(command string) string {
		return `{"hookEventName":"PreToolUse","conversationId":"c1","workspacePaths":["` + dir + `"],"toolCall":{"name":"run_command","args":{"CommandLine":"` + command + `","Cwd":"` + dir + `"}}}`
	}
	if out := hook("antigravity", ag("ls")); out != `{"decision":"allow"}` || len(got) != 0 {
		t.Fatalf("Antigravity is told plainly that its own checks decide: %q %v", out, got)
	}
	if hook("antigravity", ag("ssh db3.example.com uptime")); len(got) != 1 || !strings.Contains(got[0], `"db3.example.com"`) || strings.Contains(got[0], "uptime") {
		t.Fatalf("Antigravity's command: %v", got)
	}
}
