# Daemon test TempDir "directory not empty" cleanup

Run now waits for the capability loop to stop before it returns. The loop probes and writes
`capability-scratch/` and `capability-results.json` beside the database, which is the test's temp dir, and a short
test cancelled the daemon while a probe was mid-write. The loop had its own WaitGroup (added for the fake runner
test) but only that test waited on it, so every daemon-package test with `closeAtCleanup` raced it.

`closeAtCleanup` also logs every file left in the dir after the database is released, so a recurrence names the file.
