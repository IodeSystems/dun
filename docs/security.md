# dun's security: what it guarantees, what you trust, what to do

Carl (2026-12-18): "if we were to have a security report, what would it
effectively say? What are mitigations that a secure conscience user would
want - what kind of guarantees do we provide?"

This page is the short version. Keep it current: when a gap below closes,
move it up. The detail is in docs/relay.md ("The promise", "Threat
model"), docs/desk-integrity.md, docs/dun-acp.md ("Trust: the one
elevation") and docs/decisions.md.

## What dun guarantees

- **Transport.** What passes between your devices and your hosts is end-to-end encrypted, through the relay or over WebRTC:
  - It is a Noise IK tunnel. Each device pins the host's key from your signed system list, and each host accepts only device keys on that list.
  - The relay and the network see metadata only: which mailboxes talk, from which addresses, when, and how much. They can drop or delay traffic.
  - They cannot read, change, replay or inject content (each frame is authenticated and sequenced), and they cannot pose as a host or a device.
- **Membership.** Adding or removing a device or a host takes two things: a device's signature, and a fresh TOTP code or that device's registered passkey. Every host checks both. A used TOTP code is refused at every host, so a code spent at one host cannot approve a second change at another.
- **Updates.**
  - Release and rc builds are signed with Carl's trust key: a split key, with passkeys in 1Password, a remote key part and an encrypted half.
  - A client checks the manifest's signature against the key in its own binary, then the channel and version the manifest names, then each file's sha256 and size. Only then does it install anything.
- **Root runs.** A privileged run on a host (docs/dun-acp.md "A run") needs the system's approval with your passkey or code, then your device's signature over its grant. The desk shows the run's six-character request code beside it and sends it back with the approval; a missing or other code is refused, and the run waits.
- **Session sockets and saved output are this user's alone.** dun writes nothing it reuses straight into the shared temp dir:
  - Saved output goes in `<temp>/dun-<uid>/`: a session's dir (its isolation tmp: job logs, clipped output) `<id>/`, and `jobs/`, `plans/`, `bg/`, `mcp/`, `stdin/`, `acp/`, the TUI's dumps.
  - Sockets go in `$XDG_RUNTIME_DIR/dun/` when that is set (a session's `<id>/ctl.sock`, the gateway's mcpx socket), else in `<temp>/dun-<uid>/`. Only sockets: a tmpfs capped at about 10% of RAM and removed at logout must not hold job output.
  - Each dir is made 0700 (`ctl.PrivateDir`, the one maker). At each open it must be a dir, not a link, of this uid, with no group or other bits; else it is refused with the reason and never used. A session then has no isolation tmp, and its socket goes in `$DUN_HOME/run/<id>.sock`.
  - Before v0.27 these were `<temp>/dun-<id>/`, `<temp>/dun-jobs/` and the like, made with MkdirAll in the shared temp dir: another local user who made one first could bind a session's socket and read its tokens, read job output, or have a dump written through a link. Readers of the old paths try them after the new ones, only when the dir is this user's, until v0.27.x is past.
  - A socket is removed before a bind only when it is this uid's, in a dir of this uid others cannot write, and a connect to it is refused (stale). A server's Close removes only the socket file it made.
  - A session id is claimed host-wide, by an exclusive Mkdir of its dir in `<temp>/dun-<uid>/`: two processes in any workspaces never share an id, a socket or an isolation tmp.
- **The engine link is dund's and the engine's.**
  - The engine is non-dumpable (Linux, `PR_SET_DUMPABLE` 0, at its start). Its `/proc/<pid>` files are root's, so a tool it runs, of the same uid, cannot open `/proc/<engine>/fd/0` or `fd/1` to write dund's commands or the engine's events, nor ptrace it. Yama `ptrace_scope` 1 does not stop that open; this does. A tool's own exec makes it dumpable again.
  - The cost: no core dump of an engine (Go writes none unless `GOTRACEBACK=crash`), no debugger attach without root, and dund's process sampling shows no fd count, io or wchan for the engine itself (its tools' still show).
  - dund takes an engine's hello only from the process it names, of dund's uid, by the socket's peer credentials (SO_PEERCRED; macOS `LOCAL_PEERCRED`, `LOCAL_PEERPID`). A `<pid>.sock` bound by another process is refused, with the reason logged, at a start and at adopt after dund's restart.
  - Before v0.27: a tool could forge either side through those fds, and bind a fake `<pid>.sock` to be adopted by the next dund (aw4 i_1mb34amtz3h4e77332saj5).
- **Inside a session is decided failing closed.** An answer to any ask that waits on the person (a plain question too), an ask accepted, a decision reversed, a sandbox widened and a person's spawn ticket are refused to a client inside a session: one of dund's engines, or a process with a session's control in its environment, is in its ancestry. A session container mounts no dund socket; its calls arrive through its engine, as that session. A workspace or extra mount that contains dund's socket directory gets a tmpfs on it in the container. A process of dund's uid in that ancestry whose environment cannot be read counts as inside a session, and dund logs its pid. A tool can make its own environment unreadable (`PR_SET_DUMPABLE` 0); before v0.27 that read as the person. The walk ends, not inside a session, at another uid's process (sshd, a login), since a tool cannot become another uid. It also ends, not inside a session, at this uid's own service manager: the `systemd --user` pid 1 starts as `user@<uid>.service`, told by its parent (pid 1), its cgroup (that service's `init.scope`), its `--user` flag and its exe (a root-owned file named `systemd`; its exe link does not read, so its command line's first word), not by its name alone. systemd makes it non-dumpable, so its environment never reads; before 2026-12-30 every program it started read as inside a session, a gateway run as a user unit (`dun-acp-beta.service`) too, and its approvals were refused. An unreadable environment on any other ancestor still counts as inside. Known escape, accepted as isolation's (Carl's rule: same-uid gaps go to isolation, never to per-approval friction): a tool in a session can start a process under the real manager (`systemd-run --user`), or fake these marks, and pass as the person. Where /proc is absent (macOS) the check cannot tell, as before.
- **The person's word.** No model output can approve a proposal, accept an answer, or close one of your asks. Approval is the person's own click or answer, sent by their client.
- **dund's controls are dund's.** The controls that carry the person's answer or a plan change dund made (`model-answer`, `plan-answer`, `plan-block`, `plan-xneed`, `plan-raise`, `plan-field`, `plan-deadline`, `plan-owner`, `plan-import`) reach an engine only from dund. A client that sends one is refused, and the engine never reads it.

## Who enforces a grant

A session's grant is what it may do (`internal/grant`; docs/notes/coordinators-and-asks.md 6b). dund records it on the session's registry record and enforces it. The engine only reads it.

- **A root's grant is the person's:** its own engine flags (`--sandbox`, `--docker`, `--data`, `--outbox`), every MCP server, the spawn right.
- **A spawned session's grant** is set by dund at the spawn: the grant asked, clamped field by field to the spawner's (`grant.Clamp`). A looser ask gets the spawner's value, and the spawn's answer names it. At each start dund clamps it again against the spawner's grant then: a spawner narrowed narrows its children at their next start.
- **The fields:** the sandbox, `--docker` and `--docker-network`, the MCP server ids, the data policy (another model than the spawner's gets zero retention), the outbox, the spawn right.
- **dund starts the engine on the grant's flags only:** `--sandbox` (always, `none` too), `--docker`, `--data`, `--outbox`, `--mcp-servers`, `--no-spawn`. The registry's args keep the same confinement in flags an older dund knows, for one release, so a rollback starts the session the same way.
- **dund refuses:**
  - a spawn from a session with no spawn right;
  - `mcp_share` of a server its grant does not name;
  - a sandbox widened from inside a session (`SwitchSandbox`, a restart's `--sandbox`): a client whose process, or an ancestor, runs for a session. The person's own client may widen. A widening past the spawner's grant is the person's (`Person`), and a start does not clamp it back.
- **Who spawned a session is dund's word, not the engine's.** When a client outside any session sends an engine the person's `/plan spawn`, dund puts a one-time ticket on the command (`ControlCmd.Ticket`); the engine copies it onto that command's `plan_spawn`. dund takes a spawn as the person's only with a ticket it gave that engine and that is unused. Else the spawner is the asking session, and its owner's asks go to it first. A session's own spawn sent while the person's is in flight has no ticket and is the session's. The model never sees a ticket.
- **A Create from inside a session is its spawn** (docs/sessions-and-dund.md "Client-run sessions"). A client whose process descends from one of dund's session engines, or whose ancestor's environment names one (`DUN_SESSION`), gets that session's spawn: SpawnedBy it, its grant clamped to the session's, in the queue. Never a root with the person's grant. Best effort: a process that leaves the tree and drops its environment reads as the person's.
- **A client's environment reaches its engine only from its own user.** `Create{env, exe}` starts the session's engine as the client's dun in the client's environment, which may hold a provider key. dund takes them only from a local peer of its own uid, by the socket's peer credentials (SO_PEERCRED, getpeereid); from any other the Create is refused. `exe` is an absolute, executable, regular file of dund's user or root. dund keeps both in memory: never in the registry, never in a log or an error.
- **A tool list is not a boundary.** bash reaches dunctl, mcpx and the file system. The limits are the sandbox, the MCP server ids and the spawn right. A tool-name list, where one is kept, only shapes the prompt.
- **Every sub-agent is a spawned session** (6c to 6g): its limits are its grant's, as any session's. No child runs in its parent's engine.

## What you trust

| Where your desk comes from | You trust |
|---|---|
| your host, reached over your VPN through your own HTTPS proxy | dun's signed binary and your proxy |
| your host's own desk (`<id>.localhost`), through a relay | dun's signed binary; the relay sees metadata only |
| a hosted desk (desk.dun, app.dun, beta.dun) | **whoever runs that server**. It serves the desk's code, so while that desk is open it can drive your hosts as you could, as any web app's server can. |

- **Agents run code on your hosts.** dun's exec does not run in a sandbox yet. Permission prompts and the approval model bound what an agent does, but an agent you let run commands has your user's rights on that host.
- **An agent's script in a browser window** (`browser_eval`, docs/dun-acp.md "Asking first") runs as you in that page: with your logins, it can read what is filled in (passwords too) and call the site as you. You choose how often you are asked:
  - **Allow once:** that script only.
  - **Allow for this site:** that origin, in that window, until it closes.
  - **Allow all sites in this window:** every origin the session's agent reaches in that window, until it closes. A link or redirect to your bank in that window is covered.
  - **Setting "Agents may run scripts on any site"** (off by default), per host: every window of every session on that host, never asked. The window's strip says when a script ran with a filled password field on the page.
    - Only you turn it on: a system change (`browser.scripts.<host>`) your device signs and you approve with your passkey or code, as a sandbox loosening is. The gateway reads "on" from the system's log, never from a file. A call with the gateway's token alone is refused (403).
    - Anyone turns it off, an agent too: off is never a loosening.
  - **Loopback pages** (`localhost`, `127.0.0.1`, `[::1]`, `*.localhost`) are never asked: a local app's logins there are exposed too.
  - Posting a form to a site the window has not been to is still asked under all of these.
- **The dev (unstable) channel is unsigned today.** A dev build is checked against its manifest's hashes, but that manifest is not signed, so you trust GitHub and dun's CI runner.
- **The hosted desk's proxy and DNS.** Whoever controls the server in front of a hosted desk, or the DNS that can get certificates for its names, controls that desk's code.

## Known gaps

Each has an issue or a plan, and moves up when closed.

- **A hosted desk's code is not checked** against a signed manifest. A service worker that pins a key does not hold: the browser replaces it. See docs/desk-integrity.md and aw4 i_1ma57daqz2kys50s4x4ez4.
- **A host accepts any port on `<id>.localhost`** as its own desk's origin. Passkeys do not tell ports apart, so another local program could pass that check (aw4 i_1ma6aczrf734jadq429qay).
- **Dev builds are not signed.** The plan is a CI key, certified by the trust key and good for the dev channel only. rc and release clients never accept it.
- **hz's DNS write scope is not reviewed.** It should be able to write only its certificate challenge records.
- **The gateway's token is an agent's too.** An agent runs as the gateway's user, so it can read the token (`token` in the gateway's home) and call the gateway as the desk does. What the token alone cannot do: turn on "Agents may run scripts on any site" (above), approve a system change or a trust run. What it can do today: answer a browser window's own asks (Allow once, for this site, all sites in this window), which come over the window's connection with the token.
- **A same-user process can edit the gateway's files.** "Agents may run scripts on any site" is on when the system's log has your approved change and the gateway has not recorded it off since. The off is a record in the gateway's home (`browser-scripts.json`, the grant's request id): deleting it and restarting the gateway turns a grant you gave and turned off back on. It cannot make a grant you never gave. `scripts_any_site` in `browser.json` (the setting before 2026-12-28) is ignored. Beyond this setting, a process running as the gateway's user can replace the gateway's binary or any file in its home. A separate user does not change that: the gateway's agents run as that user too. Nothing stops it until exec runs in a sandbox.
- **The engine's link token is readable by the same uid.** It is in the engine's `<pid>.json` (0600). A tool that reads it can dial the engine's socket and resume as dund: send it commands and take its events. The engine checks the token, not its dialer's peer (aw4 i_1mb34amtz3h4e77332saj5).
- **A tool outside a sandbox can pass as the person.** A tool running as the person's uid, outside a sandbox, can pass the inside-a-session check by leaving its session: a double fork, then `env -i`. It can also read the gateway's token and answer through the gateway: a proposal's approve or reject, an ask, a withdraw, a decision's reversal, your asks. Only system changes, root runs, sandbox loosenings and "Agents may run scripts on any site" need your passkey (or code), and a tool cannot forge those. Until exec runs in a sandbox, a proposal's approval is as strong as the person's uid. Decided (Carl, 2026-12-30): dun does not sign each approval with a passkey, to spare the person a prompt per decision. A same-uid process is a system security problem, out of dun's scope; isolation (the sandbox) and the trust systems close it (aw4 i_1mb365byx6y5fmfctsbzsh).
- **A phished TOTP code typed into a hostile hosted desk can add a device.** Use a passkey, use your own desk, and never type a code into a prompt you did not start.

## What a security-conscious user does

1. **Run the desk from your host, over a VPN,** behind your own HTTPS reverse proxy (Caddy, HAProxy or nginx with Let's Encrypt, via a DNS challenge for a private name). No third party is in the path, not even for metadata.
2. **Or at least use your computer's own desk,** and treat the relay as a pipe.
3. **Use a hosted desk only where you trust its operator.** Never type a TOTP code into a prompt you did not start.
4. **Follow the release or rc channel.** Dev is unsigned.
5. **Register a passkey** on each device. A look-alike site cannot use it.
6. **Give agents only the permissions their work needs,** until exec runs in a sandbox.
