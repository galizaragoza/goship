package remote

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goship/internal/config"
)

// fakeSSH puts an ssh on PATH that logs its arguments, fails for subject 2 and
// answers for everyone else. It returns the path of the log.
func fakeSSH(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	script := `#!/bin/sh
echo "$*" >> "` + log + `"
case "$*" in
*goship-subject-2*) echo "Permission denied" >&2; exit 255;;
esac
echo root
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func testConfig(subjects int) *config.Config {
	host := func(name string) config.Host {
		return config.Host{IP: netip.MustParseAddr("192.0.2.1"), Name: name, User: "root"}
	}
	cfg := &config.Config{}
	cfg.Master.Host = host("master")
	for range subjects {
		cfg.Master.Subjects = append(cfg.Master.Subjects, config.Subject{Host: host("subject")})
	}
	return cfg
}

func calls(t *testing.T, log string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAllRunsCommandOnEveryHost(t *testing.T) {
	log := fakeSSH(t)
	err := All(testConfig(3), "uptime -p")

	if err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Errorf("err = %v, want it to carry ssh's own message", err)
	}
	got := calls(t, log)
	for _, alias := range []string{MasterAlias, SubjectAlias(0), SubjectAlias(1), SubjectAlias(2)} {
		if !strings.Contains(got, alias+" uptime -p\n") {
			t.Errorf("command not run on %s, calls:\n%s", alias, got)
		}
	}
}

func TestAllSkipsIgnoredHosts(t *testing.T) {
	log := fakeSSH(t)
	cfg := testConfig(2)
	cfg.Master.Ignore = true
	cfg.Master.Subjects[1].Ignore = true

	if err := All(cfg, "whoami"); err != nil {
		t.Fatal(err)
	}
	if got := calls(t, log); strings.Count(got, "\n") != 1 || !strings.Contains(got, SubjectAlias(0)) {
		t.Errorf("want only %s reached, calls:\n%s", SubjectAlias(0), got)
	}
}
