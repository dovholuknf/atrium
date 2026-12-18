package hubstore

// SettingAgentPackRepo names the repository, as `<owner>/<repo>` on the hub's github mirror, whose claude/agents and
// claude/skills every room installs, unless the room's own spec names its packs. SettingAgentPackBranch is its branch,
// main when unset. Hub settings, so they need no migration. The caller checks the names (roomspec.CheckPackArg), and
// each room checks them again.
const (
	SettingAgentPackRepo   = "agent_pack_repo"
	SettingAgentPackBranch = "agent_pack_branch"
)

// AgentPack reads the hub's default pack, "" when there is none.
func (s *Store) AgentPack() (repo, branch string, err error) {
	if repo, err = s.HubSetting(SettingAgentPackRepo); err != nil || repo == "" {
		return "", "", err
	}
	if branch, err = s.HubSetting(SettingAgentPackBranch); err != nil {
		return "", "", err
	}
	if branch == "" {
		branch = "main"
	}
	return repo, branch, nil
}

// SetAgentPack sets the hub's default pack, and a repo of "" turns it off.
func (s *Store) SetAgentPack(repo, branch string) error {
	if err := s.SetHubSetting(SettingAgentPackBranch, branch); err != nil {
		return err
	}
	return s.SetHubSetting(SettingAgentPackRepo, repo)
}
