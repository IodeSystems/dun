# Test plan: st_1ma12ypk7f6r7bk1yb0x1a

The move leaves the person's logins and keys behind (they live in $DUN_HOME, which the move does not carry), grants nothing by itself (no ACL, no BindPaths line, nothing queued), and each folder the moved home's session logs name is offered once as a pending folder-grant run; a host with no sessions is offered nothing. `TestTheMoveLeavesThePersonsLoginsAndOffersFolderGrants` composes the shell rig's real `trust-setup.sh --move-home` run with the linked gateway's offer; `cmd/dun-acp`'s package is compiled and vetted beside it (its trust hook, tested above, calls `OfferSessionFolders`).

```sh produces=out.log inputs=internal/hosttrust/offer.go,internal/hosttrust/offer_test.go,internal/hosttrust/scripts_test.go,cmd/dun-acp/trustcmd.go
set -e
go test ./internal/hosttrust/ ./cmd/dun-acp/ -run 'TestTheMoveLeavesThePersonsLoginsAndOffersFolderGrants' -count=1 -v 2>&1 | tee "$OUT/out.log"
grep -q '^--- PASS' "$OUT/out.log"
```
