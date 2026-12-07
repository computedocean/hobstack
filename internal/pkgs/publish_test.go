package pkgs

import (
	"context"
	"errors"
	"strings"
	"testing"

	"hobstack/internal/store"
)

// fakeGH records every command as "git ..." / "gh ..." so the tests can check the exact sequence.
type fakeGH struct {
	login    string
	loginErr error
	failOn   string // a command prefix that fails
	calls    []string
}

func (f *fakeGH) Login(ctx context.Context) (string, error) { return f.login, f.loginErr }

func (f *fakeGH) record(tool string, args []string) (string, error) {
	c := tool + " " + strings.Join(args, " ")
	f.calls = append(f.calls, c)
	if f.failOn != "" && strings.HasPrefix(c, f.failOn) {
		return "boom: " + c, errors.New("exit status 1")
	}
	return "ok: " + c + "\n", nil
}
func (f *fakeGH) Run(ctx context.Context, dir string, args ...string) (string, error) {
	return f.record("gh", args)
}
func (f *fakeGH) Git(ctx context.Context, dir string, args ...string) (string, error) {
	return f.record("git", args)
}

func pubManifest(version string) *Manifest {
	return &Manifest{Name: "My Crew", Version: version, Description: "A crew"}
}

func TestPublishFirst(t *testing.T) {
	gh := &fakeGH{login: "yzy"}
	res, err := Publish(context.Background(), gh, "/x", pubManifest("1.0.0"), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"git init -b main",
		"git add -A",
		"git commit -m v1.0.0",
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
	gh := &fakeGH{login: "yzy"}
	res, err := Publish(context.Background(), gh, "/x", pubManifest("1.3.0"), last)
	if err != nil {
		t.Fatal(err)
	}
	want := "git add -A|git commit -m v1.3.0|git push"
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
