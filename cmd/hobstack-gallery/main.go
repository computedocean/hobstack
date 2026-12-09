// Command hobstack-gallery builds the community gallery's index.json from the GitHub repos tagged
// with the topic hobstack-package. It runs in the gallery repo's Action (scripts/gallery/index.yml).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"hobstack/internal/pkgs"
)

func main() {
	out := flag.String("out", "index.json", "where to write the index")
	flag.Parse()

	b := &pkgs.Builder{
		APIURL: "https://api.github.com",
		RawURL: "https://raw.githubusercontent.com",
		Token:  os.Getenv("GITHUB_TOKEN"),
		HTTP:   &http.Client{Timeout: 30 * time.Second},
		Log:    log.Printf,
	}
	// The last index: its mods are kept if the mod search fails this time.
	var old pkgs.Index
	haveOld := false
	if data, err := os.ReadFile(*out); err == nil && json.Unmarshal(data, &old) == nil {
		haveOld = true
		b.PrevMods = old.Mods
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	idx, err := b.Build(ctx)
	if err != nil {
		// Exit with an error: the Action fails and the old index.json stays as it was.
		log.Fatalf("build: %v", err)
	}

	// Write only when the packages changed (or there is no file yet), so the Action has nothing to commit otherwise.
	if haveOld && !pkgs.IndexChanged(old, idx) {
		fmt.Printf("%d packages, %d mods, unchanged\n", len(idx.Packages), len(idx.Mods))
		return
	}
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, append(data, '\n'), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d packages, %d mods, written to %s\n", len(idx.Packages), len(idx.Mods), *out)
}
