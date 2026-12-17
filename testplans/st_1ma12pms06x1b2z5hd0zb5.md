# Test plan: st_1ma12pms06x1b2z5hd0zb5

The move elevation reuses the system keys and pairs nothing (trust-setup.sh --move-home), and install.sh's --move-home line carries it without a pairing code. Both new tests pass.

```sh inputs=internal/hosttrust/scripts/trust-setup.sh,internal/hosttrust/scripts_test.go,internal/relay/install.sh,internal/relay/install_test.go
set -o pipefail
go test ./internal/hosttrust/ ./internal/relay/ -run 'TestTheMoveReusesTheSystemsKeysAndNeedsNoNewPairing|TestInstallScriptMoveHome|TestInstallScriptAsASeparateUser' -count=1 -v 2>&1 | tail -20
```

The Security window's move line renders for a host as its own user, with no pairing code, and the desk still typechecks and passes its unit tests.

```sh inputs=desk/src/tiles/HostSecurity.tsx,desk/src/tiles/newhost.ts,desk/src/tiles/hostsec.test.tsx
set -o pipefail
cd desk
pnpm install --frozen-lockfile
pnpm run typecheck
pnpm run test
```
