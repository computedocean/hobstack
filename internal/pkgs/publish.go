package pkgs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"hobstack/internal/selfupdate"
	"hobstack/internal/store"
)

// GH runs the `gh` and `git` commands of a publish. It is an interface so the tests use a fake.
type GH interface {
	Login(ctx context.Context) (string, error)                           // gh api user --jq .login
	Run(ctx context.Context, dir string, args ...string) (string, error) // gh <args>, no shell, combined output
	Git(ctx context.Context, dir string, args ...string) (string, error) // git <args>
}

// FindGH returns the path of the gh binary, or "" when it is not installed.
func FindGH() string {
	if p, err := exec.LookPath("gh"); err == nil {
		return p
	}
	candidates := []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh"}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		candidates = append(candidates, filepath.Join(pf, "GitHub CLI", "gh.exe"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// NewGH returns the real GH; bin is the gh path from FindGH ("" = every gh call fails).
func NewGH(bin string) GH { return execGH{bin: bin} }

type execGH struct{ bin string }

func (g execGH) Login(ctx context.Context) (string, error) {
	out, err := g.Run(ctx, "", "api", "user", "--jq", ".login")
	login := strings.TrimSpace(out)
	if err != nil {
		if login == "" {
			return "", err
		}
		return "", fmt.Errorf("%w: %s", err, login) // gh's own message says why
	}
	if login == "" {
		return "", errors.New("gh returned no login")
	}
	return login, nil
}

func (g execGH) Run(ctx context.Context, dir string, args ...string) (string, error) {
	if g.bin == "" {
		return "", errors.New("gh is not installed")
	}
	return runCmd(ctx, dir, g.bin, args)
}

func (g execGH) Git(ctx context.Context, dir string, args ...string) (string, error) {
	return runCmd(ctx, dir, "git", args)
}

// runCmd runs a program directly (no shell) with the combined output. GIT_TERMINAL_PROMPT=0 makes
// git fail instead of waiting for a password nobody can type.
func runCmd(ctx context.Context, dir, name string, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return buf.String(), err
}

// publishCommitRe is the subject of the commits a publish makes ("v" + the version).
var publishCommitRe = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// PublishResult: the repo ("owner/name"), its URL and the output of all the commands.
type PublishResult struct{ Repo, URL, Output string }

// Publish puts the package folder dir (already written with WritePackage) on GitHub: the first time it
// creates the repo, later it commits and pushes to last.Repo. The output of every command is
// kept, also when one fails (the error then comes with the output so far).
func Publish(ctx context.Context, gh GH, dir string, m *Manifest, last *store.PublishedPackage) (PublishResult, error) {
	var res PublishResult
	if last != nil && !selfupdate.Newer(m.Version, last.Version) {
		return res, fmt.Errorf("version must be higher than %s", last.Version)
	}
	login, err := gh.Login(ctx)
	if err != nil {
		return res, fmt.Errorf("not logged in to GitHub (%v): run `gh auth login` in a terminal, then try again", err)
	}
	slug := Slug(m.Name)
	if slug == "" {
		slug = "package"
	}
	res.Repo = login + "/" + slug
	if last != nil {
		res.Repo = last.Repo
	}
	res.URL = "https://github.com/" + res.Repo

	var out strings.Builder
	// log adds a command and its output to the result (also for the checks that may "fail").
	log := func(tool string, args []string, o string) {
		out.WriteString("$ " + tool + " " + strings.Join(args, " ") + "\n" + o)
		if o != "" && !strings.HasSuffix(o, "\n") {
			out.WriteString("\n")
		}
		res.Output = out.String()
	}
	step := func(tool string, args ...string) error {
		var o string
		var err error
		if tool == "git" {
			o, err = gh.Git(ctx, dir, args...)
		} else {
			o, err = gh.Run(ctx, dir, args...)
		}
		log(tool, args, o)
		if err != nil {
			return fmt.Errorf("%s %s failed: %w", tool, args[0], err)
		}
		return nil
	}

	// Every step can be repeated after a failure: init only without a .git, commit only when there is
	// something to commit, create only when the repo does not exist yet.
	if last == nil {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
			if err := step("git", "init", "-b", "main"); err != nil {
				return res, err
			}
		} else {
			// already a git repo: resume only when every commit is one a publish made ("v1.2.3"), so the
			// history of an unrelated repo is never pushed to a public one. No commits yet = git log fails.
			hist, err := gh.Git(ctx, dir, "log", "--format=%s")
			log("git", []string{"log", "--format=%s"}, hist)
			if err == nil {
				for _, subject := range strings.Split(strings.TrimSpace(hist), "\n") {
					if subject = strings.TrimSpace(subject); subject != "" && !publishCommitRe.MatchString(subject) {
						return res, errors.New("This folder is a git repository with other history; pick an empty folder for the package")
					}
				}
			}
		}
	}
	if err := step("git", "add", "-A"); err != nil {
		return res, err
	}
	status, err := gh.Git(ctx, dir, "status", "--porcelain")
	log("git", []string{"status", "--porcelain"}, status)
	if err != nil {
		return res, fmt.Errorf("git status failed: %w", err)
	}
	if strings.TrimSpace(status) != "" {
		if err := step("git", "commit", "-m", "v"+m.Version); err != nil {
			return res, err
		}
	}
	if last != nil {
		return res, step("git", "push")
	}

	// first publish: create the repo, or connect to it when an earlier attempt already created it
	if o, err := gh.Run(ctx, dir, "repo", "view", res.Repo, "--json", "url"); err != nil {
		log("gh", []string{"repo", "view", res.Repo, "--json", "url"}, o)
		if err := step("gh", "repo", "create", res.Repo, "--public", "--source", ".", "--push", "--description", m.Description); err != nil {
			return res, err
		}
	} else {
		log("gh", []string{"repo", "view", res.Repo, "--json", "url"}, o)
		if _, err := gh.Git(ctx, dir, "remote", "get-url", "origin"); err != nil {
			if err := step("git", "remote", "add", "origin", res.URL+".git"); err != nil {
				return res, err
			}
		}
		if err := step("git", "push", "-u", "origin", "main"); err != nil {
			return res, err
		}
	}
	return res, step("gh", "repo", "edit", res.Repo, "--add-topic", "hobstack-package")
}
