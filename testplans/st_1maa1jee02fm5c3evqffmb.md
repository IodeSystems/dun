# Test plan: st_1maa1jee02fm5c3evqffmb

The load-bearing claims in docs/notes/hosted-subagent-plan-and-queued-tell-echo.md are re-checked against the tree: brief spawn exists with cfg.Step set only via stepChildConfig, childGuard refuses own=="", tellInput passes nil onQueue while the main engine echoes Queued:true, child OnDelivered is nil, and the stale childPlanTool/planAssign names exist only in docs.

```sh
set -e
grep -n 'func (h \*Harness) agentStartBrief' internal/harness/agents.go
grep -n 'cfg.Step = ls.step' internal/harness/agents.go
grep -n 'func childGuard' internal/plansvc/edit.go
grep -n 'own == ""' internal/plansvc/edit.go
grep -n 'Gate().Offer(h, in, nil)' internal/harness/subagent.go
grep -n 'UserEcho{ID: mid, Content: msg.content, Queued: true}' cmd/dun/engine.go
grep -n 'cfg.OnDelivered = nil' internal/harness/subagent.go
grep -rn 'childPlanTool\|planAssign' --include='*.go' internal cmd | grep -v _test || echo "no childPlanTool/planAssign in Go code (docs only)"
test -f docs/notes/hosted-subagent-plan-and-queued-tell-echo.md && echo "research doc present"
```
