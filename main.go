package main

import (
	"os"

	"goship/internal/check"
	"goship/internal/config"
	"goship/internal/fetch"
	"goship/internal/out"
	"goship/internal/report"
	"goship/internal/ship"
)

const reportPath string = "./goship.report"

// cleanup removes whatever the run has created so far. It is replaced once
// there are cloned repos to remove, and fail invokes it on every exit path.
var cleanup = func() {}

// fail reports the message on stderr, cleans up and exits with code. os.Exit
// skips deferred calls, so routing every exit through here is what keeps the
// cleanup from being forgotten. 1XX codes indicate network errors, 5XX local
// ones.
func fail(code int, format string, args ...any) {
	out.Error(format, args...)
	cleanup()
	os.Exit(code)
}

func main() {
	if len(os.Args) < 2 {
		fail(1, "not enough arguments to run: a path to a config file is required")
	}
	cfg, err := config.Load(os.Args[1])
	if err != nil {
		fail(1, "%v", err)
	}

	out.Section("Configuration")
	out.Item("Loaded %s correctly", os.Args[1])

	config.Print(cfg)

	/* COMENTADO PARA HACER PRUEBAS
	res, err := config.Confirm("Proceed with current configuration?")
	if err != nil {
		out.Error("%v", err)
	}

	if !res {
		out.Item("Exiting")
		os.Exit(1)
	}
	*/

	checked, err := check.Repos(cfg)
	if err != nil {
		fail(101, "%v", err)
	}

	if err := check.Hosts(cfg); err != nil {
		fail(102, "%v", err)
	}

	// downRepos maps each repo URL to the temp dir it was cloned into.
	downRepos := make(map[string]string)
	cleanup = func() {
		for _, dir := range downRepos {
			if err := os.RemoveAll(dir); err != nil {
				out.Error("error cleaning up the downloaded repo: %v", err)
				os.Exit(501)
			}
		}
	}
	defer cleanup()

	out.Section("Fetching repos")

	for url := range checked {
		dir, err := fetch.Repo(url)
		if err != nil {
			fail(103, "problem fetching one of the repos listed in the configuration: %v", err)
		}
		out.Item("Fetched %s into %s", url, dir)
		downRepos[url] = dir
	}
	out.Result("All repos in the loaded configuration are fetched")

	switch cfg.Mode {
	case "report":
		if err := report.All(cfg, downRepos); err != nil {
			fail(105, "error reporting on the hosts: %v", err)
		}

	case "sync":

	case "ship":
		if err := ship.All(cfg, downRepos); err != nil {
			fail(104, "error deploying directories: %v", err)
		}
	}
}
