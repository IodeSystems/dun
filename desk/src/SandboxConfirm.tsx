// The person's confirmation of a loosening of a session's sandbox
// (sandbox.ts; docs/dun-acp.md "Sandboxes"): a start
// below the host's minimum, or a running session widened. One Approve
// (the passkey or the code), at the session's host; its request goes with
// the session/new or the set_config_option. Cancel on the left, the action
// on the right. An agent other than dun carries no sandbox: its start under
// a minimum is a loosening to none (externalWords), and when it is asked
// about without ZDR too, this one approval answers both (FolderPicker).

import { useMemo } from "react";
import { Approve } from "./relay/Approve";
import * as relayApp from "./relay/app";
import { loosenAsk, loosenWords, nameOf, newRequest, refOf, type Sandboxes } from "./sandbox";

export function SandboxConfirm({
  host,
  agent,
  session,
  from,
  name,
  p,
  onConfirmed,
  onCancel,
  words: said,
  action,
}: {
  host: string;
  agent: string;
  /** The session widened; undefined: one about to start. */
  session?: string;
  /** Its sandbox now (a running session's). */
  from?: string;
  name: string;
  p: Sandboxes;
  onConfirmed: (request: string) => void;
  onCancel: () => void;
  /** What the person reads, in place of loosenWords' (an agent other than dun, which carries no sandbox). */
  words?: string;
  /** The primary button's words, in place of "Start at …". */
  action?: string;
}) {
  const request = useMemo(newRequest, [host, agent, session, name]);
  if (!p.system) {
    return <p className="hwM">{name} is a loosening, and {host} is in no system to confirm it with your passkey or code.</p>;
  }
  const at = relayApp.hostByLabel(host)?.ref.mailbox ?? host;
  const min = nameOf(p.effective);
  const { ref, hash } = refOf(p, name);
  const fromRef = from ? refOf(p, from).ref : "";
  const words = said ?? loosenWords(name, min, from);
  return (
    <Approve
      ask={loosenAsk(p, { request, agent, session, sandbox: ref, hash, from: fromRef || undefined, minimum: refOf(p, min).ref || undefined, summary: words })}
      action={action ?? (session ? `Widen to ${name}` : `Start at ${name}`)}
      at={at}
      onCancel={onCancel}
      onDone={() => onConfirmed(request)}
      autoFocus={false}
    >
      <p>{words}</p>
    </Approve>
  );
}
