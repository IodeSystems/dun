// Two systems open at once (as no desk does: one origin each). A host of
// system A given to system B's call, and A's proposal approved in B: each
// must be a type error (TS2345), as S is fresh per withSystem and
// invariant (src/relay/sysscope.ts).
import { approve, state, type HostLink, type Proposal } from "../../src/relay/syscalls";
import { scope, withSystem } from "../../src/relay/sysscope";

declare const link: HostLink;
declare const proposal: Proposal;

withSystem("aaaa", (a) => {
  const hostOfA = scope(a, link);
  const proposalOfA = scope(a, proposal);
  withSystem("bbbb", async (b) => {
    await state(b, hostOfA); // must fail: TS2345 (a host of A, called as B's)
    await approve(b, scope(b, link), proposalOfA, { totp: "123456" }); // must fail: TS2345 (A's proposal approved in B)
  });
});
