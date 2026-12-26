// The ask layer's boundary (docs/product.md principle 12, "Two layers";
// docs/notes/desk-asks.md "The layer boundary"). The base desk (sessions,
// chats, tabs, tools, what is running) works whole on its own; the ask
// layer (asks, plans, proposals, what needs you) only adds to it. Where a
// base surface draws an ask part, the part is inside AskLayer, and where it
// computes one, through askSafe: a throw there is recorded (the debug
// panel's Errors, the tracker) and the base surface draws as it would with
// no ask data, never blank, never the desk-wide error screen.

import type { ReactNode } from "react";
import { Boundary } from "./debug/Boundary";
import { rec } from "./debug/recorder";
import { reportBoundary } from "./debug/reports";

/**
 * An ask part of a base surface: on a throw, fallback (nothing by default)
 * in its place, the rest as it is; onError told once it is caught. Children given as a function are
 * computed inside the boundary: what a parent's JSX computes is its own
 * render's, outside any boundary under it.
 */
export function AskLayer({ where, fallback = null, onError, children }: { where: string; fallback?: ReactNode; onError?: (e: Error) => void; children: ReactNode | (() => ReactNode) }) {
  return (
    <Boundary where={"ask layer: " + where} fallback={fallback} onError={onError}>
      {typeof children === "function" ? <Draw f={children} /> : children}
    </Boundary>
  );
}

function Draw({ f }: { f: () => ReactNode }) {
  return <>{f()}</>;
}

const told = new Set<string>(); // what askSafe has recorded: once each, not each render

/** f's value, or fallback when ask code throws in it: what a base surface computes from ask data. */
export function askSafe<T>(where: string, f: () => T, fallback: T): T {
  try {
    return f();
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e);
    if (!told.has(where + "\n" + msg)) {
      told.add(where + "\n" + msg);
      rec.error("boundary", `ask layer: ${where}: ${msg}`, e instanceof Error ? (e.stack ?? "") : "");
      reportBoundary(e);
    }
    return fallback;
  }
}

/** For tests: askSafe says each failure again, as on a fresh page. */
export const resetAskSafeForTest = () => told.clear();
