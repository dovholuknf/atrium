# Held-log detection no longer waits on WMI child queries

`outsideJobScript` now checks cmd's liveness with `Get-Process` at the top of each poll, before the slow
`Get-CimInstance` child query, so a cmd that died on an unopenable log exits 4 at once instead of after a loaded
runner's WMI queries reach the 5s cap. The child-first pid answer and every other path are unchanged.

- INFERRED: a dead cmd is now seen before any child query, and a cmd that outlives its child still returns the child pid.
- PROVEN: gofmt and GOOS=windows go vet (also -tags integration) pass. Nothing else is PROVEN, no local test run.
