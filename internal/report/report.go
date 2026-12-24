// Package report shows how the files on every host differ from the repo they
// are deployed from, without changing anything on them.
package report

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"goship/internal/config"
	"goship/internal/out"
	"goship/internal/remote"

	"golang.org/x/sync/errgroup"
)

// The ways a file can differ, worded as they are printed.
const (
	changed     = "changed"
	modeDiffers = "mode differs"
	missing     = "missing on host"
	onlyOnHost  = "only on host"
)

// difference is one file that is not the same on a host as in the repo.
type difference struct {
	kind string
	path string
}

// All compares the master and each of its subjects against the local clone of
// their repo, leaving out the ignored ones, and prints what differs in the
// order the config lists them. downRepos maps a repo URL to the local directory
// it was cloned into, as returned by fetch.Repo.
//
// Differences are what a report is for, so they are not an error. A host that
// cannot be compared is, and it does not stop the others: every failure is
// returned.
func All(cfg *config.Config, downRepos map[string]string) error {
	out.Section("Reporting")

	sshConfig, err := remote.HopFile(cfg)
	if err != nil {
		return err
	}
	defer os.Remove(sshConfig)

	type target struct {
		host  *config.Host
		alias string
		diffs []difference
		err   error
	}
	var targets []*target
	master := &cfg.Master
	if !master.Ignore {
		targets = append(targets, &target{host: &master.Host, alias: remote.MasterAlias})
	}
	for i := range master.Subjects {
		if subject := &master.Subjects[i]; !subject.Ignore {
			targets = append(targets, &target{host: &subject.Host, alias: remote.SubjectAlias(i)})
		}
	}

	var g errgroup.Group
	g.SetLimit(remote.MaxParallel)
	for _, t := range targets {
		g.Go(func() error {
			src, ok := downRepos[t.host.Repo]
			if !ok {
				t.err = fmt.Errorf("no local clone for repo %s (host %s)", t.host.Repo, t.host.Name)
				return nil
			}
			if t.diffs, t.err = compare(src, t.alias, t.host.Dir, sshConfig); t.err != nil {
				t.err = fmt.Errorf("comparing %s with %s: %w", t.host.Name, t.host.Repo, t.err)
			}
			return nil
		})
	}
	g.Wait()

	var errs []error
	for _, t := range targets {
		switch {
		case t.err != nil:
			errs = append(errs, t.err)
		case len(t.diffs) == 0:
			out.Item("%s:%s matches the repo", t.host.Name, t.host.Dir)
		default:
			out.Item("%s:%s differs from the repo in %d file(s)", t.host.Name, t.host.Dir, len(t.diffs))
			for _, d := range t.diffs {
				out.Line(1, "%-15s  %s", d.kind, d.path)
			}
		}
	}
	return errors.Join(errs...)
}

// compare lists how dir, on the machine known as alias in sshConfig, differs
// from the local clone at src. It has rsync work out a transfer it never does.
func compare(src, alias, dir, sshConfig string) ([]difference, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("rsync",
		// What keeps this from writing to the host. --delete below is only
		// safe next to it.
		"--dry-run",
		// By content: a clone is always newer than what was deployed from an
		// earlier one, so by time every file would differ.
		"--checksum",
		// Git tracks no owner, and no permission other than the executable
		// bit, so nothing beyond that is compared.
		"--recursive", "--links", "--executability",
		"--compress",
		// Lists the files the repo does not have. .git is left out of it, as
		// excluded files are not deleted.
		"--delete", "--exclude", ".git",
		"--out-format", "%i|%n",
		"--rsh", fmt.Sprintf("ssh -o ConnectTimeout=10 -F %q", sshConfig),
		src+"/", alias+":"+dir+"/")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	return parse(stdout.String()), nil
}

// parse reads rsync's itemized changes, one "code|path" per line. The code is
// described under --itemize-changes in rsync(1).
func parse(output string) []difference {
	var diffs []difference
	for line := range strings.Lines(output) {
		code, path, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "|")
		// Directories are left out: git does not track them, and the files in
		// them are listed on their own.
		if !ok || strings.HasSuffix(path, "/") {
			continue
		}
		kind := changed
		switch {
		case strings.HasPrefix(code, "*deleting"):
			kind = onlyOnHost
		case strings.HasSuffix(code, "+++"):
			kind = missing
		case strings.HasPrefix(code, "."):
			kind = modeDiffers
		}
		diffs = append(diffs, difference{kind, path})
	}
	return diffs
}
