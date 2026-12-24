package remote

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"goship/internal/config"
	"goship/internal/out"

	"golang.org/x/sync/errgroup"
)

// MaxParallel caps simultaneous connections. By default sshd starts dropping
// unauthenticated ones at 10 (MaxStartups), and an ignored master carries all
// of them.
const MaxParallel = 8

// All runs cmd on the master and each of its subjects, leaving out the ignored
// ones, and prints what every host answered in the order the config lists them.
// A host that fails does not stop the others: every failure is returned.
func All(cfg *config.Config, cmd string) error {
	out.Section("Running " + cmd)

	path, err := HopFile(cfg)
	if err != nil {
		return err
	}
	defer os.Remove(path)

	type target struct{ name, alias string }
	var targets []target
	master := &cfg.Master
	if !master.Ignore {
		targets = append(targets, target{master.Name, MasterAlias})
	}
	for i := range master.Subjects {
		if subject := &master.Subjects[i]; !subject.Ignore {
			targets = append(targets, target{subject.Name, SubjectAlias(i)})
		}
	}

	answers := make([]string, len(targets))
	errs := make([]error, len(targets))
	var g errgroup.Group
	g.SetLimit(MaxParallel)
	for i, t := range targets {
		g.Go(func() error {
			answer, err := Exec(path, t.alias, cmd)
			if err != nil {
				errs[i] = fmt.Errorf("running %q on %s: %w", cmd, t.name, err)
			}
			answers[i] = answer
			return nil
		})
	}
	g.Wait()

	for i, t := range targets {
		if errs[i] == nil {
			out.Item("%s: %s", t.name, answers[i])
		}
	}
	return errors.Join(errs...)
}

// Exec runs cmd on the machine known as alias in the ssh config at path, as
// written by HopFile, and returns its trimmed stdout. On failure the error
// carries whatever was written to stderr.
//
// It goes through the system's ssh, like rsync does, so jumps, keys and known
// hosts behave exactly as they do in a deploy.
func Exec(path, alias, cmd string) (string, error) {
	var stdout, stderr bytes.Buffer
	c := exec.Command("ssh", "-F", path, "-o", "ConnectTimeout=10", alias, cmd)
	c.Stdout = &stdout
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}
