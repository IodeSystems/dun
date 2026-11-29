# Test plan: st_1m8hdhms045rjw0sbe0j0e

Run the preflight proof test: all-pass exits 0; HARBOR unset exits non-zero naming harbor; docker down exits non-zero naming docker; TASKS missing exits non-zero naming tasks; config missing exits non-zero naming config.

```sh
chmod +x examples/harbor/test_preflight.sh
bash examples/harbor/test_preflight.sh
```
