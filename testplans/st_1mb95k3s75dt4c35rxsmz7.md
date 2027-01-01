# Test plan: st_1mb95k3s75dt4c35rxsmz7

Verify graph YAML parses with OpCredit in deskTunnel and per-stream credit in hostlink, and the design section exists in docs/relay.md.

```sh
python3 -c "import yaml; d=yaml.safe_load(open('docs/graphs/api-stack.yaml')); n={x['id']:x for x in d['nodes']}; assert 'OpCredit' in n['deskTunnel']['summary']; assert 'per-stream credit' in n['hostlink']['summary']; print('graph ok')" ; grep -n "Per-stream flow control in the mux (design" docs/relay.md ; grep -c OpCredit docs/relay.md docs/graphs/api-stack.yaml
```
