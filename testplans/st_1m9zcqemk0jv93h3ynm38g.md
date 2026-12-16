# Test plan: st_1m9zcqemk0jv93h3ynm38g

The three judged scenarios, by their named tests: a nested directory reports the branch its own repository has checked out (not an outer one); changed files are listed with porcelain status against HEAD, untracked included; a directory outside any repository lists normally with no error and no `git` key.

```sh produces=git.log inputs=internal/acpgw/files.go,internal/acpgw/files_test.go
set -e
go test ./internal/acpgw/ -run 'TestGatewayGitNamesTheBrowsedDirectoriesOwnBranch|TestGatewayGitListsChangedFilesWithStatus|TestGatewayGitOutsideARepositoryIsNotAnError' -count=1 -v > "$OUT/git.log" 2>&1
tail -n 12 "$OUT/git.log"
```

The branch header parser over every porcelain variant (upstream tracking, ahead/behind brackets, detached HEAD, empty repo) and non-ASCII paths listed unquoted. With the upstream cut removed from branchName, TestBranchName fails; restore it, and it passes.

```sh produces=branch.log inputs=internal/acpgw/files.go,internal/acpgw/files_test.go
set -e
go test ./internal/acpgw/ -run 'TestBranchName|TestGatewayGitListsNonAsciiPathsWithoutQuoting' -count=1 -v > "$OUT/branch.log" 2>&1
tail -n 8 "$OUT/branch.log"
```
