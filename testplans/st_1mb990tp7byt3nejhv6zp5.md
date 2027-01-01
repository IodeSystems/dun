# Test plan: st_1mb990tp7byt3nejhv6zp5

task_path content-keyed per-user cache: two trees with the same task id resolve separately, edits are picked up, source path, converter bytes and TB_BUILD change the key, HARBOR_TASK_CACHE/default root honoured, task.toml resolves directly, failures print no path. Preflight regression check alongside.

```sh inputs=examples/harbor/run.sh,examples/harbor/test_task_path.sh,examples/harbor/convert_task_yaml.py
chmod +x examples/harbor/test_task_path.sh
bash -n examples/harbor/run.sh
bash examples/harbor/test_task_path.sh
bash examples/harbor/test_preflight.sh
```

task_path content-keyed per-user cache (set -e so a failing sub-check fails the block): two trees with the same task id resolve separately, edits are picked up, source path, converter bytes and TB_BUILD change the key, HARBOR_TASK_CACHE/default root honoured, task.toml resolves directly, failures print no path. Preflight regression alongside.

```sh inputs=examples/harbor/run.sh,examples/harbor/test_task_path.sh,examples/harbor/test_preflight.sh
set -e
chmod +x examples/harbor/test_task_path.sh
bash -n examples/harbor/run.sh
bash examples/harbor/test_task_path.sh
bash examples/harbor/test_preflight.sh
```

Go hand-off wrapper: TestTaskPathCache runs bash -n run.sh, bash test_task_path.sh and bash test_preflight.sh, so the go test hand-off executes the shell proofs.

```sh inputs=examples/harbor/harbor_test.go,examples/harbor/run.sh,examples/harbor/test_task_path.sh,examples/harbor/test_preflight.sh,examples/harbor/convert_task_yaml.py
go test ./examples/harbor/ -run '^TestTaskPathCache$' -count=1 -v
```
