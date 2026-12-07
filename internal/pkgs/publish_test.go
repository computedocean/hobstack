package pkgs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hobstack/internal/store"
)

// fakeGH records every command as "git ..." / "gh ..." and models the state a publish depends on:
// uncommitted changes, whether the GitHub repo exists and whether the local repo has an origin.
type fakeGH struct {
	login      string
	loginErr   error
	failOn     string // a command prefix that fails (once when failOnce)
	failOnce   bool
	dirty      bool // uncommitted changes (git status --porcelain not empty)
	repoExists bool
	hasOrigin  bool
	history    string // what "git log --format=%s" prints; "" = no commits yet (git log fails)
	calls      []string
}

func (f *fakeGH) Login(ctx context.Context) (string, error) { return f.login, f.loginErr }

func (f *fakeGH) record(tool, dir string, args []string) (string, error) {
	c := tool + " " + strings.Join(args, " ")
	f.calls = append(f.calls, c)
	if f.failOn != "" && strings.HasPrefix(c, f.failOn) {
		if f.failOnce {
			f.failOn = ""
		}
		return "boom: " + c, errors.New("exit status 1")
	}
	switch {
	case c == "git init -b main":
		os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
		f.dirty = true
	case c == "git status --porcelain":
		if f.dirty {
			return "?? hobstack.json\n", nil
		}
		return "", nil
	case strings.HasPrefix(c, "git commit"):
		if !f.dirty {
			return "nothing to commit", errors.New("exit status 1")
		}
		f.dirty = false
	case strings.HasPrefix(c, "gh repo view"):
		if !f.repoExists {
			return "not found", errors.New("exit status 1")
		}
	case strings.HasPrefix(c, "git remote get-url"):
		if !f.hasOrigin {
			return "no such remote", errors.New("exit status 2")
		}
	case c == "git log --format=%s":
		if f.history == "" {
			return "fatal: your current branch 'main' does not have any commits yet", errors.New("exit status 128")
		}
		return f.history, nil
	case strings.HasPrefix(c, "git remote add"):
		f.hasOrigin = true
	case strings.HasPrefix(c, "gh repo create"):
		f.repoExists, f.hasOrigin = true, true
	}
	return "ok: " + c + "\n", nil
}
func (f *fakeGH) Run(ctx context.Context, dir string, args ...string) (string, error) {
	return f.record("gh", dir, args)
}
func (f *fakeGH) Git(ctx context.Context, dir string, args ...string) (string, error) {
	return f.record("git", dir, args)
}

func pubManifest(version string) *Manifest {
	return &Manifest{Name: "My Crew", Version: version, Description: "A crew"}
}

func TestPublishFirst(t *testing.T) {
	gh := &fakeGH{login: "yzy"}
	res, err := Publish(context.Background(), gh, t.TempDir(), pubManifest("1.0.0"), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"git init -b main",
		"git add -A",
		"git status --porcelain",
		"git commit -m v1.0.0",
		"gh repo view yzy/my-crew --json url",
		"gh repo create yzy/my-crew --public --source . --push --description A crew",
		"gh repo edit yzy/my-crew --add-topic hobstack-package",
	}
	if strings.Join(gh.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls: %q", gh.calls)
	}
	if res.Repo != "yzy/my-crew" || res.URL != "https://github.com/yzy/my-crew" || !strings.Contains(res.Output, "git init") {
		t.Fatalf("result: %+v", res)
	}
}

func TestPublishAgain(t *testing.T) {
	last := &store.PublishedPackage{Repo: "yzy/old-name", Version: "1.2.0"}
	gh := &fakeGH{login: "yzy", dirty: true}
	res, err := Publish(context.Background(), gh, "/x", pubManifest("1.3.0"), last)
	if err != nil {
		t.Fatal(err)
	}
	want := "git add -A|git status --porcelain|git commit -m v1.3.0|git push"
	if strings.Join(gh.calls, "|") != want {
		t.Fatalf("calls: %q", gh.calls)
	}
	if res.Repo != "yzy/old-name" {
		t.Fatalf("repo: %+v", res)
	}
}

func TestPublishVersionNotHigher(t *testing.T) {
	last := &store.PublishedPackage{Repo: "yzy/x", Version: "1.2.0"}
	gh := &fakeGH{login: "yzy"}
	_, err := Publish(context.Background(), gh, "/x", pubManifest("1.2.0"), last)
	if err == nil || err.Error() != "version must be higher than 1.2.0" {
		t.Fatalf("err: %v", err)
	}
	if len(gh.calls) != 0 {
		t.Fatalf("calls: %q", gh.calls)
	}
}

func TestPublishNotLoggedIn(t *testing.T) {
	gh := &fakeGH{loginErr: errors.New("exit status 4")}
	_, err := Publish(context.Background(), gh, "/x", pubManifest("1.0.0"), nil)
	if err == nil || !strings.Contains(err.Error(), "gh auth login") {
		t.Fatalf("err: %v", err)
	}
	if len(gh.calls) != 0 {
		t.Fatalf("calls: %q", gh.calls)
	}
}

func TestPublishFailureKeepsOutput(t *testing.T) {
	gh := &fakeGH{login: "yzy", failOn: "gh repo create"}
	res, err := Publish(context.Background(), gh, "/x", pubManifest("1.0.0"), nil)
	if err == nil || !strings.Contains(res.Output, "boom: gh repo create") {
		t.Fatalf("err %v, output %q", err, res.Output)
	}
}

// A first publish that failed at gh repo create (the commit is already made) is retried without
// committing again and without init.
func TestPublishFirstResumesAfterCreateFails(t *testing.T) {
	dir := t.TempDir()
	gh := &fakeGH{login: "yzy", failOn: "gh repo create", failOnce: true}
	if _, err := Publish(context.Background(), gh, dir, pubManifest("1.0.0"), nil); err == nil {
		t.Fatal("expected the first attempt to fail")
	}
	gh.calls = nil
	res, err := Publish(context.Background(), gh, dir, pubManifest("1.0.0"), nil)
	if err != nil {
		t.Fatalf("retry: %v\n%s", err, res.Output)
	}
	got := strings.Join(gh.calls, "|")
	want := "git log --format=%s|git add -A|git status --porcelain|gh repo view yzy/my-crew --json url|gh repo create yzy/my-crew --public --source . --push --description A crew|gh repo edit yzy/my-crew --add-topic hobstack-package"
	if got != want {
		t.Fatalf("retry calls: %q", gh.calls)
	}
}

// The repo exists already (the topic step failed before): add origin if missing and push, then the topic.
func TestPublishFirstRepoExists(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	gh := &fakeGH{login: "yzy", repoExists: true}
	if _, err := Publish(context.Background(), gh, dir, pubManifest("1.0.0"), nil); err != nil {
		t.Fatal(err)
	}
	want := "git log --format=%s|git add -A|git status --porcelain|gh repo view yzy/my-crew --json url|git remote get-url origin|git remote add origin https://github.com/yzy/my-crew.git|git push -u origin main|gh repo edit yzy/my-crew --add-topic hobstack-package"
	if strings.Join(gh.calls, "|") != want {
		t.Fatalf("calls: %q", gh.calls)
	}
	// with origin already set: no remote add
	gh = &fakeGH{login: "yzy", repoExists: true, hasOrigin: true}
	if _, err := Publish(context.Background(), gh, dir, pubManifest("1.0.0"), nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(gh.calls, "|"), "remote add") {
		t.Fatalf("calls: %q", gh.calls)
	}
}

// A first publish into a folder that is already a git repo resumes only when every commit is a publish
// ("v1.2.3"); a repo with other history is refused before anything is added, committed or pushed.
func TestPublishFirstOtherHistory(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	gh := &fakeGH{login: "yzy", history: "v1.0.0\nfix bug\n"}
	_, err := Publish(context.Background(), gh, dir, pubManifest("1.0.0"), nil)
	if err == nil || !strings.Contains(err.Error(), "other history") {
		t.Fatalf("err: %v", err)
	}
	if got := strings.Join(gh.calls, "|"); got != "git log --format=%s" {
		t.Fatalf("calls after the refusal: %q", gh.calls)
	}
	// only publish commits: it resumes and pushes
	gh = &fakeGH{login: "yzy", history: "v1.0.0\n"}
	if _, err := Publish(context.Background(), gh, dir, pubManifest("1.0.0"), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(gh.calls, "|"), "gh repo create yzy/my-crew") {
		t.Fatalf("calls: %q", gh.calls)
	}
}

func TestPublishLoginErrorCause(t *testing.T) {
	gh := &fakeGH{loginErr: errors.New("token expired")}
	_, err := Publish(context.Background(), gh, t.TempDir(), pubManifest("1.0.0"), nil)
	if err == nil || !strings.Contains(err.Error(), "token expired") || !strings.Contains(err.Error(), "gh auth login") {
		t.Fatalf("err: %v", err)
	}
}
