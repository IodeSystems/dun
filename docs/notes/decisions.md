# Decisions made for the person (F13)

source: the F13 brief (2026-12-29), docs/product.md F13 and its gap row. Graph:
docs/graphs/decisions.yaml. Code: proto/decisions.go, internal/plansvc/decisions.go,
internal/dund/decisions.go, internal/harness/decide.go.

- **Why a record, not a status on the closed ask.** Three of the four sources have no ask: the
  F22 brief starts work unasked, the F23 switch runs unasked, and `dunctl decide` is the agent's
  call with nobody asked. One kind serves all four; a decided question keeps its closed ask and
  the record names it (`ask`).
- **Why in the ask store.** Same file, same lifetime (DropSession), same listing path as closed
  asks. A second store would need its own owner rules and its own drop.
- **Who records what.** An engine records `brief` and `agent`, on its own session only: dund
  sets the session, id and time, and refuses `ask` and `deadline` from it. dund records `ask`
  (Prune) and `deadline` (the switch's ok).
- **dunctl decide needs --why.** The person reads the why to judge the call; a call with no
  why gives them nothing to reverse against.
