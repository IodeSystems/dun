// Where this page is (docs/relay.md "One origin per system"): a system's
// own origin (<label>.<apex>), an apex (the landing page), or any other
// address (one origin, as before). The shell's code: it imports nothing
// of a system's (tsconfig.shell.json makes an import a build error).

/** A system's origin label: its relay id, 32 lower-case hex. */
export const LABEL = /^[0-9a-f]{32}$/;

export type Place =
  /** A system's own origin. */
  | { kind: "system"; label: string; apex: string }
  /** An apex: the landing page's address (its systems are <label>.<apex>). */
  | { kind: "apex"; apex: string }
  /** An address no system can hang off (an IP address): one system here, as before. */
  | { kind: "plain" };

interface Loc {
  hostname: string;
  host: string;
}

const isIP = (h: string) => /^[0-9.]+$/.test(h) || h.includes(":") || h.startsWith("[");

/** Where loc is. apex host keeps its port: <label>.localhost:7477's apex is localhost:7477. */
export function placeOf(loc: Loc = location): Place {
  const dot = loc.hostname.indexOf(".");
  if (dot > 0 && LABEL.test(loc.hostname.slice(0, dot))) return { kind: "system", label: loc.hostname.slice(0, dot), apex: loc.host.slice(dot + 1) };
  if (isIP(loc.hostname)) return { kind: "plain" };
  return { kind: "apex", apex: loc.host };
}

/** A system's address under apex: <protocol>//<label>.<apex>. */
export function systemOrigin(label: string, apex: string, protocol = location.protocol): string {
  if (!LABEL.test(label)) throw new Error("not a system's label");
  return `${protocol}//${label}.${apex}`;
}

/** The apex's own address. */
export const apexOrigin = (apex: string, protocol = location.protocol) => `${protocol}//${apex}`;

/**
 * Whether systems can have their own origins under apex: always under
 * localhost (browsers send *.localhost to loopback, a secure context);
 * elsewhere only once a wildcard name and certificate answer (the relay's
 * /healthz answers on any one-label name: docs/relay.md "Origins:
 * apexes"). The probe carries nothing.
 */
export async function ownOrigins(apex: string, probe: (url: string) => Promise<unknown> = (u) => fetch(u, { mode: "no-cors", cache: "no-store", signal: AbortSignal.timeout(4000) })): Promise<boolean> {
  const host = apex.replace(/:\d+$/, "");
  if (host === "localhost" || host.endsWith(".localhost")) return true;
  try {
    await probe(`${location.protocol}//check.${apex}/healthz`);
    return true;
  } catch {
    return false;
  }
}

/** A system's colour: a hue from its label (the same in every place it is drawn), none for no label. */
export function systemHue(label: string): number | null {
  if (!LABEL.test(label)) return null;
  return parseInt(label.slice(0, 6), 16) % 360;
}

export const systemColour = (label: string) => {
  const h = systemHue(label);
  return h === null ? "var(--muted)" : `hsl(${h} 58% 52%)`;
};
