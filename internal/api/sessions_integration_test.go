//go:build integration

package api

import "testing"

func TestProjectDirEncodingMatchesClaudeCode(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		`D:\git\github\dovholuknf\atrium`:                           "D--git-github-dovholuknf-atrium",
		`D:\worktrees\claude\atrium\terminal-suite\build.claude\tw`: "D--worktrees-claude-atrium-terminal-suite-build-claude-tw",
		`C:/Users/claude/AppData/Local/Temp/atrium-ts-tw/work`:      "C--Users-claude-AppData-Local-Temp-atrium-ts-tw-work",
		`D:\worktrees\my_repo\v1.2 beta`:                            "D--worktrees-my-repo-v1-2-beta",
		"  D:\\padded  ":                                            "D--padded",
		"D:/worktrees/github/docpreview/nfprev-nov/":                "D--worktrees-github-docpreview-nfprev-nov",
		`D:\worktrees\x\\`:                                          "D--worktrees-x",
		"d:/worktrees/x":                                            "D--worktrees-x",
	}
	for in, want := range cases {
		if got := encodeProjectDir(in); got != want {
			t.Errorf("encodeProjectDir(%q) = %q, want %q", in, got, want)
		}
	}
}
