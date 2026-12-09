package web

import (
	_ "embed"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"

	"hobstack/internal/store"
)

// modsSkillSeed: the skill that teaches agents to write HobStack mods, added to Library once per installation.
// It is not a default and is installed in no project: the user turns it on where agents should build mods.
const modsSkillSeed = "hobstack-mods-skill"

const (
	modsSkillName = "hobstack-mods"
	modsSkillDesc = "Write HobStack mods: tabs, panels, commands and automations for the HobStack UI"
)

// modsSkillMD is docs/mods.md with the agent workflow in front (kept equal to it by TestModsSkillMatchesDocs).
//
//go:embed seed/hobstack-mods/SKILL.md
var modsSkillMD []byte

// seedModsSkill publishes the hobstack-mods skill once. A skill with that name that already exists (the user's
// own, in any state) counts as done. On error nothing is marked, so the next start tries again.
func (s *Server) seedModsSkill() error {
	if done, err := s.st.SeedDone(modsSkillSeed); err != nil || done {
		return err
	}
	if _, err := s.st.FindLibraryItem(store.KindSkill, modsSkillName); err == nil {
		return s.st.MarkSeed(modsSkillSeed)
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	// the same path as "Add skill": a working folder, the checks of CopyStaged, then the published version
	src, err := os.MkdirTemp("", "hobstack-mods-skill-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(src)
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), modsSkillMD, 0o644); err != nil {
		return err
	}
	staging, _, _, err := s.lib.CopyStaged(store.KindSkill, src, []string{"SKILL.md"})
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging) // after AdoptStaged it no longer exists

	it := store.LibraryItem{Kind: store.KindSkill, Name: modsSkillName, Description: modsSkillDesc, MadeBy: "You",
		Status: store.ItemDeclined} // hidden until PublishSkipTest makes it published
	if err := s.st.AddLibraryItem(&it); errors.Is(err, store.ErrConflict) {
		return s.st.MarkSeed(modsSkillSeed) // the user has an item by that name
	} else if err != nil {
		return err
	}
	undo := func() {
		_ = s.st.DeleteLibraryItem(it.ID)
		s.lib.DiscardProposal(it.ID)
		_ = os.RemoveAll(filepath.Join(s.lib.Root, "items", strconv.FormatInt(it.ID, 10)))
	}
	if _, err := s.lib.AdoptStaged(staging, it.ID); err != nil {
		undo()
		return err
	}
	if _, err := s.lib.PublishSkipTest(it.ID, ""); err != nil {
		undo()
		log.Printf("seed %s: %v", modsSkillName, err)
		return err
	}
	return s.st.MarkSeed(modsSkillSeed)
}
