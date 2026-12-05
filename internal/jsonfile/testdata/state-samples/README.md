# State files as a release wrote them

Each folder is a release tag. Its files are the shared state files
(`stateFiles` in `../../statefiles_test.go`) as that release's code wrote
them: every field filled by the fill in `statefill_test.go`, written the way
the file's own writer writes it (`jsonfile.Write`, or `os.WriteFile` for the
two privacy files). `TestStateFilesLoadFromLastRelease` reads every file here
through today's readers and fails when one no longer loads or loses a value.

These files survive an upgrade, so never edit or delete a folder. After a
release, add its folder the same way: extract the tag (`git archive <tag> |
tar -x -C <dir>`), drop `statefill_test.go` (as `package main`) and a small
main there that fills each type and writes it into the new folder, and run it
with `go run` from that tree. The newest folder must hold every file in
`stateFiles`.

v0.65.4 was made that way on 2026-11-29.
