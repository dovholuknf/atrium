//go:build integration

package link

import (
	"regexp"
	"strings"
	"testing"

	"github.com/dovholuknf/atrium/internal/daemon"
	"github.com/dovholuknf/atrium/internal/link/ctl"
	"github.com/dovholuknf/atrium/internal/link/wire"
)

func TestTheLaunchLineNamesDoneAndBlockedAndNotAtriumReport(t *testing.T) {
	for _, want := range []string{"atrium_done <sha or artifact>", "atrium_blocked <up to 50 words>", "foreground", "wait for it in the same turn", "Never end a turn while a command you started is still running"} {
		if !strings.Contains(reportLine, want) {
			t.Errorf("the launch line misses %q: %q", want, reportLine)
		}
	}
	if strings.Contains(reportLine, "atrium_report") {
		t.Errorf("the launch line names atrium_report: %q", reportLine)
	}
	if reportLine != daemon.LaunchEndingLine {
		t.Errorf("the hub's ending and the room's differ:\n%q\n%q", reportLine, daemon.LaunchEndingLine)
	}
	if itemReportLine != daemon.ItemEndingLine {
		t.Errorf("the hub's item ending and the room's differ:\n%q\n%q", itemReportLine, daemon.ItemEndingLine)
	}
	if superleanItemReportLine != daemon.SuperleanItemEndingLine {
		t.Errorf("the hub's superlean item ending and the room's differ:\n%q\n%q", superleanItemReportLine, daemon.SuperleanItemEndingLine)
	}
	if residentReportLine != daemon.ResidentEndingLine {
		t.Errorf("the hub's resident ending and the room's differ:\n%q\n%q", residentReportLine, daemon.ResidentEndingLine)
	}
}

func TestTheSuperleanItemEndingNamesNoToolItLacks(t *testing.T) {
	if superleanItemReportLine == itemReportLine || !strings.Contains(superleanItemReportLine, "`skipped`") {
		t.Fatalf("the superlean item ending does not send leftovers to atrium_done:\n%s", superleanItemReportLine)
	}
	for _, name := range regexp.MustCompile(`atrium_[a-z_]+`).FindAllString(superleanItemReportLine, -1) {
		if !ctl.InClass(name, ctl.ClassWorkerItem) {
			t.Errorf("the superlean item ending names %s, which an item worker does not have", name)
		}
	}
	p := WithSuperleanItemReportLine("do it")
	if !strings.HasSuffix(p, superleanItemReportLine) || WithSuperleanItemReportLine(p) != p {
		t.Errorf("the ending goes last, once: %q", p)
	}
}

func TestARelayedFyiKeepsItsKind(t *testing.T) {
	x := newRelayPair(t)
	defer x.stop()

	for _, kind := range []string{"fyi", ""} {
		ans, err := x.miniR.Relay(relayCtx(t), wire.RelayRequest{Op: RelaySay, From: "sa1", Room: "room-e",
			To: "atrium-87300", Text: "stop, nothing else to do", Kind: kind})
		if err != nil || !ans.OK {
			t.Fatalf("%q: answer = %+v, %v", kind, ans, err)
		}
		got := x.roomE.messages()
		last := got[len(got)-1]
		if k := last["kind"]; k != kind {
			t.Fatalf("room-e got kind %q, want %q: %+v", k, kind, last)
		}
	}
}
