// One system's values, kept apart by the type checker (docs/relay.md
// "Isolation: proving nothing mixes"; Carl 2026-12-15: "It is preferable to
// make this a compile time error").
//
// withSystem gives each system a fresh type parameter S (the ST trick: a
// callback generic in S, so no two calls share one). Everything of a
// system the desk passes between functions (a host to call, a proposal to
// approve) is Scoped<S, T>, made only by scope(sys, v). A function of one
// system takes Sys<S> and Scoped<S, …> with the same S, so a value of one
// system given to another's function does not type-check: S is invariant
// (it appears in and out of the brand's function type). The negative check
// (typecheck-fail/mixing) makes tsc prove it on every typecheck.
//
// At run time scope() also tags objects with their system's label, and
// own() refuses another's: the same rule for code the types cannot see
// (JSON, any).

declare const brand: unique symbol;

/** A system, as the code inside withSystem's callback sees it. */
export interface Sys<S> {
  readonly [brand]: (s: S) => S;
  /** The origin label: the system's relay id. */
  readonly label: string;
}

/** A value of system S. */
export type Scoped<S, T> = T & { readonly [brand]: (s: S) => S };

/** A system whose S is hidden: open it with a callback (an existential). */
export type SomeSys = <R>(f: <S>(sys: Sys<S>) => R) => R;

const owner = new WeakMap<object, string>();

/** The system label is: one opened per label, its S hidden. */
export function openSystem(label: string): SomeSys {
  const sys = Object.freeze({ label }) as unknown as Sys<unknown>;
  return <R>(f: <S>(sys: Sys<S>) => R): R => f(sys);
}

/** Runs f with a fresh system type for label. */
export function withSystem<R>(label: string, f: <S>(sys: Sys<S>) => R): R {
  return openSystem(label)(f);
}

/** v as a value of sys. */
export function scope<S, T>(sys: Sys<S>, v: T): Scoped<S, T> {
  if (v && typeof v === "object") owner.set(v as object, sys.label);
  return v as Scoped<S, T>;
}

/** v, checked to be sys's at run time too (an object scope() tagged for another system throws). */
export function own<S, T>(sys: Sys<S>, v: Scoped<S, T>): T {
  if (v && typeof v === "object") {
    const o = owner.get(v as object);
    if (o !== undefined && o !== sys.label) throw new Error("a value of another system");
  }
  return v;
}
