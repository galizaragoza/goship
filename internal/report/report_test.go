package report

import (
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"goship/internal/config"
)

// localSSH puts an ssh on PATH that runs the remote command on this machine,
// so the real rsync compares two local directories. It refuses subject 2.
func localSSH(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not installed")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
while [ $# -gt 0 ]; do
	case "$1" in
	goship-subject-2) echo "Permission denied" >&2; exit 255;;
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

var testTime = time.Unix(1_000_000_000, 0)

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func host(name, dir string) config.Host {
	return config.Host{IP: netip.MustParseAddr("192.0.2.1"), Name: name, User: "root", Repo: "repo", Dir: dir}
}

func TestCompare(t *testing.T) {
	localSSH(t)
	src, dst := t.TempDir(), t.TempDir()

	write(t, src+"/same", "x", 0o644)
	write(t, dst+"/same", "x", 0o644)
	// Same size on both sides, so only the content gives it away.
	write(t, src+"/dir/edited", "aaa", 0o644)
	write(t, dst+"/dir/edited", "bbb", 0o644)
	write(t, src+"/run.sh", "x", 0o755)
	write(t, dst+"/run.sh", "x", 0o644)
	write(t, src+"/new dir/a file", "x", 0o644)
	write(t, dst+"/extra", "x", 0o644)
	write(t, src+"/.git/HEAD", "x", 0o644)
	// An identical file with another timestamp is not a difference.
	if err := os.Chtimes(dst+"/same", testTime, testTime); err != nil {
		t.Fatal(err)
	}

	got, err := compare(src, "goship-master", dst, "/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(got, func(a, b difference) int { return strings.Compare(a.path, b.path) })
	want := []difference{
		{changed, "dir/edited"},
		{onlyOnHost, "extra"},
		{missing, "new dir/a file"},
		{modeDiffers, "run.sh"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}

	// Reporting must never write to the host.
	if data, _ := os.ReadFile(dst + "/dir/edited"); string(data) != "bbb" {
		t.Errorf("host file was overwritten with %q", data)
	}
	if _, err := os.Stat(dst + "/extra"); err != nil {
		t.Errorf("host-only file was touched: %v", err)
	}
	if _, err := os.Stat(dst + "/new dir"); !os.IsNotExist(err) {
		t.Errorf("missing dir was created on the host")
	}
}

func TestCompareDirNotOnHostYet(t *testing.T) {
	localSSH(t)
	src := t.TempDir()
	write(t, src+"/a", "x", 0o644)
	dst := filepath.Join(t.TempDir(), "not", "there")

	got, err := compare(src, "goship-master", dst, "/dev/null")
	if err != nil || !slices.Equal(got, []difference{{missing, "a"}}) {
		t.Errorf("got %v, %v", got, err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Error("the dir was created on the host")
	}
}

func TestAllReportsEveryFailure(t *testing.T) {
	localSSH(t)
	src, dst := t.TempDir(), t.TempDir()
	cfg := &config.Config{}
	cfg.Master.Host = host("master", dst)
	for _, name := range []string{"one", "two", "three"} {
		cfg.Master.Subjects = append(cfg.Master.Subjects, config.Subject{Host: host(name, dst)})
	}
	repos := map[string]string{"repo": src}

	cfg.Master.Subjects[2].Repo = "not cloned"
	err := All(cfg, repos)
	if err == nil || !strings.Contains(err.Error(), "Permission denied") || !strings.Contains(err.Error(), "three") {
		t.Errorf("err = %v, want both two and three in it", err)
	}

	cfg.Master.Subjects[1].Ignore = true
	cfg.Master.Subjects[2].Ignore = true
	if err := All(cfg, repos); err != nil {
		t.Errorf("ignored hosts were contacted: %v", err)
	}
}
