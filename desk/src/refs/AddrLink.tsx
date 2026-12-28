// An ask or a step a message names by its address (address.ts
// proseAddress; refs/remark.ts marks it): a link that opens it in the
// Plans window (store.openAddress): one of your asks, a plan ask, or the
// step in its session's plan. No host is asked first: the Plans window
// says when it does not know it.

import type { ReactNode } from "react";
import { formatAddress, readAddress } from "../address";
import * as store from "../store";

export function AddrLink({ raw, host, children }: { raw: string; host: string; children?: ReactNode }) {
  const a = readAddress(raw);
  if (!a) return <>{children}</>;
  const what = a.kind === "ask" ? (a.id.startsWith("ya") ? `your ask ${a.id}` : `ask ${a.id}`) : `step ${a.step} of ${a.id}`;
  return (
    <a
      href={"#" + formatAddress(a)}
      className="refLink"
      data-kind="addr"
      title={`Open ${what}${a.host ? " on " + a.host : ""}`}
      onClick={(e) => {
        e.preventDefault();
        store.openAddress(host, a);
      }}
    >
      {children}
    </a>
  );
}
