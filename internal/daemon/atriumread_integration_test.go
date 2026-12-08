//go:build integration

package daemon

import "testing"

func TestTheBuiltInReadListApprovesAfterTheHumansOwnRules(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real ptys, processes and timers")
	}
	d, _, cancel, _ := startDaemon(t)
	defer cancel()
	mcpTask(t, d, "rd-1")

	id, auto := ask(t, d, "rd-1", "Bash", "atrium task rnd")
	if auto == nil || auto.Decision != "approve" {
		t.Fatalf("a lone read was not approved: %+v", auto)
	}
	if p, err := d.st.GetPermission(id); err != nil || p.DecidedBy != decidedByAtriumRead {
		t.Fatalf("the audit row should name the built-in list, got %+v %v", p, err)
	}

	if _, auto = ask(t, d, "rd-1", "Bash", "atrium task rnd; rm -rf x"); auto != nil {
		t.Fatalf("a chained read was answered without the human: %+v", auto)
	}

	if _, err := d.st.AddRule("Bash", "atrium task", "block", "not here", ""); err != nil {
		t.Fatal(err)
	}
	if _, auto = ask(t, d, "rd-1", "Bash", "atrium task other"); auto == nil || auto.Decision != "block" {
		t.Fatalf("the human's rule did not win over the built-in list: %+v", auto)
	}
}
