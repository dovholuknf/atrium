package store

// Naming cards from git. Run once at startup, because registration is on the hot path of every hook.

// BackfillGitInfo fills in repo and branch, and renames a card whose title is still atrium's own guess. A title the
// operator overrode is left alone.
func (s *Store) BackfillGitInfo() (int, error) {
	tasks, err := s.List()
	if err != nil {
		return 0, err
	}
	fixed := 0
	for _, t := range tasks {
		if t.Worktree == "" {
			continue
		}
		git := ReadGitInfo(t.Worktree)
		// Not in a repository, or the directory has gone. Either way there is
		// nothing better to call it than whatever it is called now.
		if git.Repo == "" {
			continue
		}
		title := t.Title
		if _, override := t.Overrides["title"]; !override {
			title = TitleFor(git, t.Worktree, t.Title)
		}
		// Recomputed on every start, so a card named by an older naming rule is corrected.
		if t.Repo == git.Repo && t.Branch == git.Branch && t.Title == title && t.Origin == git.Origin {
			continue
		}
		err := s.guard(func() error {
			_, err := s.db.Exec(
				`UPDATE task SET repo = ?, branch = ?, title = ?, origin = ? WHERE id = ?`,
				git.Repo, git.Branch, title, git.Origin, t.ID)
			return err
		})
		if err != nil {
			return fixed, err
		}
		fixed++
	}
	return fixed, nil
}
