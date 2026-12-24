// Package ship pushes the fetched repos onto every master and its subjects.
package ship

import (
	"errors"
	"fmt"
	"os"

	"goship/internal/config"
	"goship/internal/out"
	"goship/internal/remote"

	"github.com/mlafeldt/chef-runner/log"
	"github.com/mlafeldt/chef-runner/rsync"
	"golang.org/x/sync/errgroup"
)

// All deploys the master and, under it, each of its subjects. downRepos maps
// a repo URL to the local directory it was cloned into, as returned by
// fetch.Repo.
func All(cfg *config.Config, downRepos map[string]string) error {
	master := &cfg.Master

	// chef-runner logs at debug level by default, which would print the whole
	// rsync command line in between the lines reporting on it.
	log.SetLevel(log.LevelInfo)

	out.Section("Shipping")

	path, err := remote.HopFile(cfg)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	shell := fmt.Sprintf("ssh -F %q", path)

	// An ignored master is the way in, not a destination: its subjects are
	// still reached through it below, but nothing is written to it.
	if master.Ignore {
		out.Item("Not deploying to %s, used as a jump host only", master.Name)
	} else if err := rsyncTo(&master.Host, remote.MasterAlias, shell, downRepos); err != nil {
		return err
	}
	out.Item("Master already deployed")

	// Each subject records its own error instead of returning it, so one bad
	// host neither stops the others nor hides their failures.
	errs := make([]error, len(master.Subjects))
	var g errgroup.Group
	g.SetLimit(remote.MaxParallel)

	for j := range master.Subjects {
		subject := &master.Subjects[j]
		if subject.Ignore {
			out.Item("Not deploying to %s, ignored in the configuration", subject.Name)
			continue
		}
		g.Go(func() error {
			if errs[j] = rsyncTo(&subject.Host, remote.SubjectAlias(j), shell, downRepos); errs[j] == nil {
				out.Item("Host %d out of %d", j+1, len(master.Subjects))
			}
			return nil
		})
	}
	g.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	out.Result("Successfully shipped the repo to every host")
	return nil
}

// rsyncTo pushes the local clone of h.Repo onto the machine known as alias in
// this deploy's ssh config, using shell as the transport rsync hands to its -e
// flag.
func rsyncTo(h *config.Host, alias, shell string, downRepos map[string]string) error {
	src, ok := downRepos[h.Repo]
	if !ok {
		return fmt.Errorf("no local clone for repo %s (host %s)", h.Repo, h.Name)
	}

	clt := rsync.Client{
		// Not Archive: it would also copy the owner, group and permissions of
		// the local clone, handing h.Dir to whoever has this machine's user id
		// and closing it to everyone else, as the clone is a private temp dir.
		Compress: true,
		// Verbose:     true,
		Exclude: []string{".git"},
		Options: []string{
			"--recursive", "--links",
			// By content, as the report does: every clone is new, so its
			// timestamps say nothing about what changed.
			"--checksum",
			// The one permission git tracks.
			"--executability",
			// Only for what is new on the host, and still subject to its umask.
			"--chmod=a+rX",
		},
		RemoteShell: shell,
		// The alias carries the address, the user and the way in, so rsync
		// only has to name it. It also keeps IPv6 literals out of rsync's
		// "host:path", where their colons would read as the separator.
		RemoteHost: alias,
	}

	// The trailing slash makes rsync copy the contents of src rather
	// than nesting the clone directory itself under h.Dir.
	if err := clt.Copy(h.Dir, src+"/"); err != nil {
		return fmt.Errorf("deploying %s to %s: %w", h.Repo, h.Name, err)
	}
	out.Item("Deployed %s to %s:%s", h.Repo, h.Name, h.Dir)
	return nil
}
