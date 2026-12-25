// A chat's "In this chat" row (docs/product.md "Every resource is a node
// with its own chat, opened as a tab"; the resource-tabs mockup): one quiet
// line under the chat's head naming its resources (res.ts), each a link
// that opens it as a tab (store.openResource), and a quiet mark where one
// says something: a question or proposal waiting on the person, a job
// running, a resource with a chat going. Hidden when there are none. Past
// SHOWN, "N more" opens the rest in place.

import { useMemo, useState } from "react";
import { usePlans } from "../plans/plans";
import { useAnswers } from "../refs/resolve";
import { scanProse, type Cand } from "../refs/scan";
import * as store from "../store";
import { resourcesOf, type Res } from "./res";
import "./artifact.css";

/** How many resources the row names before "N more". */
export const SHOWN = 8;

/** The candidates the chat's messages name, the newest last, at most 40. */
function namedCands(items: { kind: string; text?: string }[]): Cand[] {
  const out: Cand[] = [];
  const seen = new Set<string>();
  for (const it of items) {
    if (it.kind !== "agent" || !it.text) continue;
    for (const c of scanProse(it.text)) {
      if (c.kind !== "path" || seen.has(c.path)) continue;
      seen.add(c.path);
      out.push(c);
    }
  }
  return out.slice(-40);
}

/** A resource's quiet mark on its line: "needs you", "running", "chat". */
export function resMark(r: Res, chatting: boolean): string {
  if ((r.kind === "proposal" || r.kind === "question") && r.ask && !r.ask.status) return "needs you";
  if (r.kind === "job") return r.job?.state === "running" ? "running" : (r.job?.state ?? "");
  return chatting ? "chat" : "";
}

export function InThisChat({ skey }: { skey: string }) {
  const s = store.useStore((st) => st.sessions[skey]);
  const hosts = store.useStore((st) => st.hosts);
  const wins = store.useStore((st) => st.wins);
  const { asks, closed, plans } = usePlans({ hosts });
  const [all, setAll] = useState(false);
  const items = s?.items ?? [];
  const cands = useMemo(() => namedCands(items), [items]);
  const answers = useAnswers(s?.workspace ?? "", s?.cwd ?? "", cands);
  if (!s) return null;
  const named = answers.flatMap((a) => (a?.ok && a.path && (a.kind === "text" || a.kind === "html" || a.kind === "image" || a.kind === "other") ? [a.path] : []));
  const res = resourcesOf(s, [...asks, ...closed], plans, named);
  if (!res.length) return null;
  const chatting = new Set(Object.values(wins).flatMap((w) => (w.kind === "artifact" && w.of === skey && w.chat ? [w.path ? "file:" + w.path : "ask:" + w.ask] : [])));
  const shown = all ? res : res.slice(0, SHOWN);
  return (
    <nav className="inChat" aria-label="In this chat">
      <span className="inChatH">In this chat</span>
      {shown.map((r) => {
        const mark = resMark(r, chatting.has(r.key));
        return (
          <button key={r.key} type="button" className={"inChatItem " + r.kind + (mark === "needs you" ? " needs" : "")} title={r.path ?? r.name} onClick={() => store.openResource(skey, r)}>
            {r.name}
            {mark && <span className="inChatMark">{mark}</span>}
          </button>
        );
      })}
      {res.length > shown.length && (
        <button type="button" className="inChatMore" onClick={() => setAll(true)}>
          {res.length - shown.length} more
        </button>
      )}
    </nav>
  );
}
