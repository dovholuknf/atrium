//go:build integration

package guard

import "testing"

// reproCase is one command the git rules must deny. control is the same command written plainly, which they do deny.
type reproCase struct {
	name, tool, repo, cmd, control string
}

func reproBlocks(t *testing.T, cases []reproCase) {
	t.Helper()
	rp := buildRepos(t)
	rules, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	env := testEnv{agent: fakeAgent, memo: &gitMemo{m: map[string]gitAnswer{}}}
	ask := func(c reproCase, cmd string) Decision {
		in := Input{ToolName: c.tool, CWD: rp[c.repo]}
		in.ToolInput.Command = cmd
		return rules.Evaluate(in, env)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if d := ask(c, c.control); d.Action != "deny" {
				t.Fatalf("control %q is not blocked, so this case proves nothing: %+v", c.control, d)
			}
			if d := ask(c, c.cmd); d.Action != "deny" {
				t.Errorf("%s %q: want block, got %q (rule %q)", c.tool, c.cmd, d.Action, d.Rule)
			}
		})
	}
}

func TestReproCmdDoubleSlash(t *testing.T) {
	reproBlocks(t, []reproCase{
		{"push", "Bash", "claude", `cmd //c git push origin main`, `cmd /c git push origin main`},
	})
}

func TestReproWrapperValueOption(t *testing.T) {
	plain := `git push origin main`
	reproBlocks(t, []reproCase{
		{"sudo -u", "Bash", "claude", `sudo -u root git push origin main`, `sudo ` + plain},
		{"env -u", "Bash", "claude", `env -u X git push origin main`, `env ` + plain},
		{"exec -a", "Bash", "claude", `exec -a x git push origin main`, `exec ` + plain},
	})
}

func TestReproEmptyHereString(t *testing.T) {
	reproBlocks(t, []reproCase{
		{"single", "PowerShell", "claude", "$x = @'\n'@\ngit push origin main", "$x = @'\na\n'@\ngit push origin main"},
		{"double", "PowerShell", "claude", "$x = @\"\n\"@\ngit push origin main", "$x = @\"\na\n\"@\ngit push origin main"},
	})
}
