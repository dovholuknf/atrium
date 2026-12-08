package daemon

import "testing"

func TestAtriumReadOnlyApprovesALoneReadAndNothingBesideIt(t *testing.T) {
	yes := []string{
		"atrium task rnd",
		"atrium task rnd --json",
		"C:/Users/me/.atrium/bin/atrium.exe peers",
		`C:\Users\me\.atrium\bin\atrium.exe status`,
		`"C:/Program Files/atrium/atrium.exe" version`,
		"atrium resources",
		"atrium capabilities which go node",
		"atrium ci runs --repo github/o/r",
		"atrium reports read 12",
		"atrium task 'name@room'",
		"atrium alias",
		"atrium alias sa12",
		"atrium worktree audit --prefix wt/",
		"atrium flow item f-x",
		"atrium deploy status",
		"atrium drop ls --mine",
		"atrium prompt explainer",
	}
	for _, c := range yes {
		if !atriumReadOnly("Bash", c) {
			t.Errorf("not approved: %s", c)
		}
	}
	no := map[string]string{
		"semicolon":     "atrium task rnd; rm -rf x",
		"and":           "atrium task rnd && rm x",
		"or":            "atrium task rnd || rm x",
		"background":    "atrium task rnd & rm x",
		"pipe":          "atrium task rnd | sh",
		"redirect":      "atrium task rnd > out.txt",
		"input":         "atrium task < in.txt",
		"substitution":  "atrium task $(rm x)",
		"backticks":     "atrium task `rm x`",
		"variable":      "atrium task $HOME",
		"subshell":      "(atrium task rnd)",
		"newline":       "atrium task rnd\nrm x",
		"open quote":    `atrium task "rnd`,
		"glued quote":   `atrium task "rnd"x`,
		"env prefix":    "X=1 atrium task rnd",
		"other program": "atriumx task rnd",
		"writing verb":  "atrium close rnd",
		"write flag":    "atrium task rnd --dismiss w1",
		"write flag eq": "atrium task rnd --dismiss=w1",
		"write sub":     "atrium reports add hello",
		"init":          "atrium resources init",
		"probe run":     "atrium capabilities run",
		"declared set":  "atrium capabilities declared --set f.json",
		"ci log":        "atrium ci log 5",
		"bare ci":       "atrium ci",
		"bare atrium":   "atrium",
		"alias set":     "atrium alias sa12 x",
		"alias clear":   "atrium alias sa12 --clear",
		"worktree new":  "atrium worktree new x",
		"flow stage":    "atrium flow stage f-x merged",
		"deploy start":  "atrium deploy start",
		"drop get":      "atrium drop get x",
	}
	for why, c := range no {
		if atriumReadOnly("Bash", c) {
			t.Errorf("%s approved: %s", why, c)
		}
	}
	if atriumReadOnly("Write", "atrium task rnd") {
		t.Error("a tool that is not a shell was approved")
	}
	if !atriumReadOnly("PowerShell", "atrium task rnd") {
		t.Error("PowerShell was not approved")
	}
}
