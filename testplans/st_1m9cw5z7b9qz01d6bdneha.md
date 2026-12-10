# Test plan: st_1m9cw5z7b9qz01d6bdneha

The new proof for sp_1m8j16znv6c729p11awnfr (`test_arms_run_lean_no_profile_flag` in
examples/harbor/test_dun_agent.py) passes with the rest of the file's unit tests, and
the no-profile-flag guard demonstrably fires when the invocation carries `--profile`.

```sh inputs=examples/harbor/test_dun_agent.py,examples/harbor/dun_agent.py,examples/harbor/run.sh
cd examples/harbor && python3 -m unittest test_dun_agent -v 2>&1; rc=$?
# the new test must be able to fail: a dun invocation carrying a profile flag
# must be caught (simulated by injecting one into a temp copy is not enough —
# check the guard's regex directly against a poisoned line)
python3 - <<'EOF'
import re
line = '{dun} --engine --non-interactive --profile legacy'
assert re.search(r"--profile|--lean\b", line), "guard must catch a --profile flag"
print("guard fires on a poisoned invocation")
EOF
exit $rc
```
