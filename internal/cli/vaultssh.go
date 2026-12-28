package cli

import (
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
)

// A login for a server is a key, and ssh takes keys only from files. So for as long as one command
// runs there is a folder for this user alone, with the key, the server's own key and settings for
// ssh that use both. The key itself is not in the environment.

const (
	vaultSSHUsage = `aipm vault ssh V3 [-- <command>]   (a session on the server, or one command there)`
	// sshName is what the server is called in these settings, whatever its address is.
	sshName = "access"
)

func isForServer(login map[string]string) bool {
	block, _ := pem.Decode([]byte(login["key"]))
	return block != nil && strings.HasSuffix(block.Type, "PRIVATE KEY") && login["host"] != "" && login["user"] != ""
}

var (
	sshHost = regexp.MustCompile(`^[A-Za-z0-9:][A-Za-z0-9.:_-]*$`)
	sshUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._@-]*\$?$`)
	sshPort = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// sshFiles writes the files of a login, and gives what the environment says of them. They are to be
// removed with the folder.
func (a *app) sshFiles(ask string, login map[string]string) (folder string, env []string, err error) {
	port := login["port"]
	if port == "" {
		port = "22"
	}
	if !sshHost.MatchString(login["host"]) || !sshUser.MatchString(login["user"]) || !sshPort.MatchString(port) {
		return "", nil, errors.New("this login cannot be used for ssh: its host, port or user is not written as one")
	}
	known := ""
	for _, line := range strings.Split(login["host_key"], "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil {
			return "", nil, errors.New("this login cannot be used for ssh: the key of its server is not written as one, such as ssh-ed25519 AAAA…")
		}
		known += sshName + " " + string(ssh.MarshalAuthorizedKey(key))
	}
	if folder, err = os.MkdirTemp(filepath.Dir(a.askKeyPath(ask)), strings.TrimSuffix(filepath.Base(a.askKeyPath(ask)), ".json")+"-run"); err != nil {
		return "", nil, err
	}
	in := func(name string) string { return filepath.ToSlash(filepath.Join(folder, name)) }
	inConfig := func(name string) string { return `"` + strings.ReplaceAll(in(name), "%", "%%") + `"` }
	config := []string{"Host " + sshName + " " + login["host"], "HostName " + login["host"], "Port " + port, "User " + login["user"],
		"IdentityFile " + inConfig("key"), "IdentitiesOnly yes", "IdentityAgent none", "BatchMode yes", "ControlMaster no", "UpdateHostKeys no"}
	if known != "" { // without it, only a server that this user knows already is right
		config = append(config, "HostKeyAlias "+sshName, "UserKnownHostsFile "+inConfig("known_hosts"), "GlobalKnownHostsFile /dev/null", "StrictHostKeyChecking yes")
	}
	for name, text := range map[string]string{"key": strings.TrimSpace(login["key"]) + "\n", "known_hosts": known, "config": strings.Join(config, "\n  ") + "\n"} {
		if err = os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			_ = os.RemoveAll(folder)
			return "", nil, err
		}
	}
	program := "ssh -F '" + strings.ReplaceAll(in("config"), "'", `'\''`) + "'"
	return folder, []string{"ACCESS_KEY_FILE=" + in("key"), "ACCESS_SSH_CONFIG=" + in("config"), "GIT_SSH_COMMAND=" + program, "RSYNC_RSH=" + program}, nil
}

// forgetAsk removes what this machine keeps of an ask that is over, also what a command left that
// was killed.
func (a *app) forgetAsk(id string) {
	path := a.askKeyPath(id)
	_ = os.Remove(path)
	left, _ := filepath.Glob(strings.TrimSuffix(path, ".json") + "-run*")
	for _, folder := range left {
		_ = os.RemoveAll(folder)
	}
}

// vaultSSH opens a session on a server, or runs one command there.
func (a *app) vaultSSH(args []string) error {
	pos, flags, command, dashes := cutCommand(args, "project")
	if len(pos) > 1 || dashes && len(command) == 0 {
		return usageError(vaultSSHUsage)
	}
	ask, login, err := a.login(flags, pos)
	if err != nil {
		return err
	}
	if !isForServer(login) {
		return fmt.Errorf("access %s is no login for a server over SSH. Use it with: aipm vault run %s -- <command>", ask.Code, ask.Code)
	}
	return a.runFor(ask, login, nil, func(folder string) []string {
		return append([]string{"ssh", "-F", filepath.Join(folder, "config"), sshName}, command...)
	})
}
