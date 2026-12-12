# Test plan: st_1m9khtd4teycms6edvkxmh

Evidence for the `TestDotDotPathsDoNotSkipSignIn` failure (internal/dundapi/front_test.go:258): the test dials `dun.localhost` with a raw `net.Dial`, so it needs the machine resolver to answer. This block fails when `dun.localhost` does not resolve in the check environment — that failure is the evidence that the failure is environmental, not the change's.

```sh
echo "--- resolv.conf ---"
cat /etc/resolv.conf 2>&1 || true
echo "--- resolution of dun.localhost (the name front_test.go:258 dials raw); the block FAILS when it does not resolve, which is the evidence that the failure is environmental ---"
getent hosts dun.localhost
```
