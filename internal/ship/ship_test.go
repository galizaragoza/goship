package ship

import (
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goship/internal/config"
)

// localSSH puts an ssh on PATH that runs the remote command on this machine,
// so the real rsync deploys into a local directory. It refuses subject 1.
func localSSH(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not installed")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
umask 022
while [ $# -gt 0 ]; do
	case "$1" in
	goship-subject-1) exit 255;;
	goship-*) shift; exec sh -c "$*";;
	esac
	shift
done
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// clone stands in for what fetch.Repo returns: a directory only its owner can
// enter, as os.MkdirTemp makes them.
func clone(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	for path, mode := range map[string]os.FileMode{"sub/file": 0o600, "run.sh": 0o700, ".git/HEAD": 0o600} {
		path = filepath.Join(src, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("new"), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(src, 0o700); err != nil {
		t.Fatal(err)
	}
	return src
}

func host(name, dir string) config.Host {
	return config.Host{IP: netip.MustParseAddr("192.0.2.1"), Name: name, User: "root", Repo: "repo", Dir: dir}
}

func wantMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Error(err)
	} else if got := info.Mode().Perm(); got != want {
		t.Errorf("%s has mode %o, want %o", path, got, want)
	}
}

func TestDeployLeavesHostPermissionsAlone(t *testing.T) {
	localSSH(t)
	repos := map[string]string{"repo": clone(t)}

	existing := filepath.Join(t.TempDir(), "existing")
	if err := os.Mkdir(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(existing, 0o775); err != nil {
		t.Fatal(err)
	}
	created := filepath.Join(t.TempDir(), "created")

	for dir, mode := range map[string]os.FileMode{existing: 0o775, created: 0o755} {
		cfg := &config.Config{}
		cfg.Master.Host = host("master", dir)
		if err := All(cfg, repos); err != nil {
			t.Fatal(err)
		}
		wantMode(t, dir, mode)
		wantMode(t, dir+"/sub", 0o755)
		wantMode(t, dir+"/sub/file", 0o644)
		wantMode(t, dir+"/run.sh", 0o755)
		if _, err := os.Stat(dir + "/.git"); !os.IsNotExist(err) {
			t.Errorf(".git was deployed to %s", dir)
		}
	}
}

func TestDeployUpdatesContentAndExecutableBit(t *testing.T) {
	localSSH(t)
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/run.sh", []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.Master.Host = host("master", dir)
	if err := All(cfg, map[string]string{"repo": clone(t)}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(dir + "/run.sh"); string(data) != "new" {
		t.Errorf("run.sh holds %q", data)
	}
	wantMode(t, dir+"/run.sh", 0o750)
}

func TestFailedHostDoesNotStopTheOthers(t *testing.T) {
	localSSH(t)
	cfg := &config.Config{}
	cfg.Master.Host = host("master", t.TempDir())
	last := t.TempDir()
	cfg.Master.Subjects = []config.Subject{
		{Host: host("bad", t.TempDir())},
		{Host: host("good", last)},
	}

	err := All(cfg, map[string]string{"repo": clone(t)})
	if err == nil || !strings.Contains(err.Error(), "bad") {
		t.Errorf("err = %v, want it to name the bad host", err)
	}
	if _, err := os.Stat(last + "/run.sh"); err != nil {
		t.Errorf("good host was skipped: %v", err)
	}
}
