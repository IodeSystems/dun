// The person's confirmation of a loosening of a session's isolation
// profile (profiles.ts; docs/dun-acp.md "Isolation profiles"): a start
// below the host's minimum, or a running session widened. One Approve
// (the passkey or the code), at the session's host; its request goes with
// the session/new or the set_config_option. Cancel on the left, the action
// on the right.

import { useMemo } from "react";
import { Approve } from "./relay/Approve";
import * as relayApp from "./relay/app";
import { loosenAsk, loosenWords, nameOf, newRequest, refOf, type Profiles } from "./profiles";

export function ProfileConfirm({
  host,
  agent,
  session,
  from,
  name,
  p,
  onConfirmed,
  onCancel,
}: {
  host: string;
  agent: string;
  /** The session widened; undefined: one about to start. */
  session?: string;
  /** Its profile now (a running session's). */
  from?: string;
  name: string;
  p: Profiles;
  onConfirmed: (request: string) => void;
  onCancel: () => void;
}) {
  const request = useMemo(newRequest, [host, agent, session, name]);
  if (!p.system) {
    return <p className="hwM">{name} is a loosening, and {host} is in no system to confirm it with your passkey or code.</p>;
  }
  const at = relayApp.hostByLabel(host)?.ref.mailbox ?? host;
  const min = nameOf(p.effective);
  const { ref, hash } = refOf(p, name);
  const fromRef = from ? refOf(p, from).ref : "";
  const words = loosenWords(name, min, from);
  return (
    <Approve
      ask={loosenAsk(p, { request, agent, session, profile: ref, hash, from: fromRef || undefined, minimum: refOf(p, min).ref || undefined, summary: words })}
      action={session ? `Widen to ${name}` : `Start at ${name}`}
      at={at}
      onCancel={onCancel}
      onDone={() => onConfirmed(request)}
      autoFocus={false}
    >
      <p>{words}</p>
    </Approve>
  );
}
