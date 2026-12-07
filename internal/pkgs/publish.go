package pkgs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	if err != nil || login == "" {
		return "", errors.New("not logged in to GitHub")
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
		return res, errors.New("not logged in to GitHub: run `gh auth login` in a terminal, then try again")
	}
	res.Repo = login + "/" + Slug(m.Name)
	if last != nil {
		res.Repo = last.Repo
	}
	res.URL = "https://github.com/" + res.Repo

	var out strings.Builder
	res.Output = ""
	step := func(tool string, args ...string) error {
		var o string
		var err error
		if tool == "git" {
			o, err = gh.Git(ctx, dir, args...)
		} else {
			o, err = gh.Run(ctx, dir, args...)
		}
		out.WriteString("$ " + tool + " " + strings.Join(args, " ") + "\n" + o)
		if o != "" && !strings.HasSuffix(o, "\n") {
			out.WriteString("\n")
		}
		res.Output = out.String()
		if err != nil {
			return fmt.Errorf("%s %s failed: %w", tool, args[0], err)
		}
		return nil
	}

	commit := "v" + m.Version
	var steps [][]string
	if last == nil {
		steps = [][]string{
			{"git", "init", "-b", "main"},
			{"git", "add", "-A"},
			{"git", "commit", "-m", commit},
			{"gh", "repo", "create", res.Repo, "--public", "--source", ".", "--push", "--description", m.Description},
			{"gh", "repo", "edit", res.Repo, "--add-topic", "hobstack-package"},
		}
	} else {
		steps = [][]string{
			{"git", "add", "-A"},
			{"git", "commit", "-m", commit},
			{"git", "push"},
		}
	}
	for _, s := range steps {
		if err := step(s[0], s[1:]...); err != nil {
			return res, err
		}
	}
	return res, nil
}
