// The System dialog's user (docs/relay.md "Users"): who the relay says the
// system belongs to, and confirming its email.

import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

// The dialogs import the store, which wants a browser.
(globalThis as any).location ??= { host: "test", href: "http://test/", origin: "http://test" };
const mem = new Map<string, string>();
(globalThis as any).localStorage ??= {
  getItem: (k: string) => mem.get(k) ?? null,
  setItem: (k: string, v: string) => void mem.set(k, v),
  removeItem: (k: string) => void mem.delete(k),
};
const app = await import("./app");
const { Admission } = await import("./ui");

const text = (html: string) => html.replace(/<[^>]+>/g, "").replace(/&#x27;/g, "'").replace(/\s+/g, " ");

describe("the System dialog's user", () => {
  it("shows who it is signed in as, as the relay records it", () => {
    app.setAdmission({ invite: true, admitted: true, member: true, mail: true, user: { id: "carl", email: "carl@example.com", name: "Carl", emailVerified: true } }, "0123456789abcdef0123456789abcdef");
    const t = text(renderToStaticMarkup(<Admission />));
    expect(t).toContain("Signed in as Carl (carl@example.com)");
    expect(t).toContain("as this relay records it");
    expect(t).not.toContain("not confirmed");
    expect(t).toContain("Change email");
    expect(t).toContain("0123456789abcdef0123456789abcdef");
  });

  it("offers to confirm an unconfirmed email, and says when it cannot", () => {
    const user = { id: "u_abcdefghijklmnop", email: "pat@example.com", name: "Pat", emailVerified: false };
    app.setAdmission({ invite: true, admitted: true, member: true, mail: true, user });
    let t = text(renderToStaticMarkup(<Admission />));
    expect(t).toContain("Signed in as Pat (pat@example.com) · email not confirmed");
    expect(t).toContain("Send a code");

    app.setAdmission({ invite: true, admitted: true, member: true, mail: true, user, pending: { email: "pat@example.com", expires: Date.now() + 600_000 } });
    t = text(renderToStaticMarkup(<Admission />));
    expect(t).toContain("The code mailed to pat@example.com");
    expect(t).toContain("Confirm");

    app.setAdmission({ invite: true, admitted: true, member: true, mail: false, user });
    t = text(renderToStaticMarkup(<Admission />));
    expect(t).toContain("can't send email yet");
    expect(t).not.toContain("Send a code");
  });

  it("names the user by its id when it has no name or email, and shows nothing of one on a relay from before users", () => {
    app.setAdmission({ invite: true, admitted: true, member: true, user: { id: "dana", emailVerified: false } });
    expect(text(renderToStaticMarkup(<Admission />))).toContain("Signed in as dana");
    app.setAdmission({ invite: true, admitted: true });
    expect(text(renderToStaticMarkup(<Admission />))).not.toContain("Signed in");
  });
});
