package pkgs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"

	"hobstack/internal/skillsrc"
)

// File names a package may carry, and their size caps.
const (
	manifestFile   = "hobstack.json"
	readmeFile     = "README.md"
	MaxReadmeBytes = 256 << 10 // a larger README is left out when fetching, and refused when sharing
	maxShotSize    = 2 << 20
)

// screenshotFiles are the accepted screenshot names, in order of preference.
var screenshotFiles = []string{"screenshot.png", "screenshot.jpg", "screenshot.webp"}

// Fetched is what is read from a package source: the parsed manifest, the README and the name
// of the screenshot (all three are also written into destDir).
type Fetched struct {
	Manifest   *Manifest
	Readme     []byte // nil when the package has no README
	Screenshot string // file name in destDir, "" when none
	Commit     string // the pinned commit; "" for a local folder
}

// Fetcher reads packages from GitHub.
type Fetcher struct{ Remote *skillsrc.Remote }

// Latest returns the newest commit that touches the package folder (the repo's HEAD for the root).
func (f *Fetcher) Latest(ctx context.Context, src Source) (string, error) {
	if src.Path == "" {
		return f.Remote.HeadCommit(ctx, src.Repo)
	}
	return f.Remote.PathCommit(ctx, src.Repo, src.Path)
}

// GitHub reads hobstack.json, README.md and the screenshot of the package at commit sha, and writes
// them into destDir (nothing else is downloaded). A missing hobstack.json or an invalid one is an error;
// the README and the screenshot are optional, and a README over 256 KB or a screenshot over 2 MB is ignored.
func (f *Fetcher) GitHub(ctx context.Context, src Source, sha, destDir string) (*Fetched, error) {
	file := func(name string) string { return path.Join(src.Path, name) } // Path "" gives just the name

	data, err := f.Remote.RawFile(ctx, src.Repo, sha, file(manifestFile), MaxManifestBytes)
	if errors.Is(err, skillsrc.ErrNotFound) {
		return nil, fmt.Errorf("%s has no hobstack.json at that location", src.Repo)
	}
	if err != nil {
		return nil, err
	}
	out := &Fetched{Commit: sha}
	if out.Manifest, err = Parse(data); err != nil {
		return nil, err
	}
	root, err := openDest(destDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := writeIn(root, manifestFile, data); err != nil {
		return nil, err
	}

	readme, err := f.Remote.RawFile(ctx, src.Repo, sha, file(readmeFile), MaxReadmeBytes)
	switch {
	case err == nil:
		out.Readme = readme
		if err := writeIn(root, readmeFile, readme); err != nil {
			return nil, err
		}
	case errors.Is(err, skillsrc.ErrNotFound), errors.Is(err, skillsrc.ErrTooLarge):
		// no README, or one over 256 KB: the package is shown without it
	default:
		return nil, err
	}

	for _, name := range screenshotFiles {
		shot, err := f.Remote.RawFile(ctx, src.Repo, sha, file(name), maxShotSize)
		if errors.Is(err, skillsrc.ErrNotFound) || errors.Is(err, skillsrc.ErrTooLarge) {
			continue // not there, or too big: try the next format
		}
		if err != nil {
			return nil, err
		}
		if err := writeIn(root, name, shot); err != nil {
			return nil, err
		}
		out.Screenshot = name
		break
	}
	return out, nil
}

// ReadFolder reads the same three files from a local folder and copies them into destDir.
// Only regular files are accepted (no symlinks); anything else in the folder is ignored.
func ReadFolder(dir, destDir string) (*Fetched, error) {
	src, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot open the folder: %w", err)
	}
	defer src.Close()

	data, err := readRegular(src, manifestFile, MaxManifestBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("the folder has no hobstack.json")
	}
	if err != nil {
		return nil, err
	}
	out := &Fetched{}
	if out.Manifest, err = Parse(data); err != nil {
		return nil, err
	}
	root, err := openDest(destDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := writeIn(root, manifestFile, data); err != nil {
		return nil, err
	}

	readme, err := readRegular(src, readmeFile, MaxReadmeBytes)
	switch {
	case err == nil:
		out.Readme = readme
		if err := writeIn(root, readmeFile, readme); err != nil {
			return nil, err
		}
	case errors.Is(err, os.ErrNotExist), errors.Is(err, skillsrc.ErrTooLarge):
		// no README, or one over 256 KB: the package is shown without it
	default:
		return nil, err
	}

	for _, name := range screenshotFiles {
		shot, err := readRegular(src, name, maxShotSize)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, skillsrc.ErrTooLarge) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := writeIn(root, name, shot); err != nil {
			return nil, err
		}
		out.Screenshot = name
		break
	}
	return out, nil
}

// readRegular reads a file of the folder if it is a regular file of at most max bytes.
// Missing = os.ErrNotExist, too big = skillsrc.ErrTooLarge, a symlink or other special file = an error.
func readRegular(root *os.Root, name string, max int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file (links are not accepted)", name)
	}
	if info.Size() > max {
		return nil, fmt.Errorf("%s is too large: %w", name, skillsrc.ErrTooLarge)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("%s is too large: %w", name, skillsrc.ErrTooLarge)
	}
	return data, nil
}

// openDest creates destDir if needed and opens it as a root, so writes cannot leave it.
func openDest(destDir string) (*os.Root, error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, err
	}
	return os.OpenRoot(destDir)
}

func writeIn(root *os.Root, name string, data []byte) error {
	return root.WriteFile(name, data, 0o644)
}
