# Test plan: st_1m9yhj64d8w9ab9tm4zgnc

The landing refusal named internal/handtest/poly_lsp_test.go as unformatted (fmtcheck.TestTreeIsGofmtClean failed on the merged result): gofmt -d shows the only defect is a missing newline at end of file. This block formats the file with gofmt -w and then fails while gofmt -l still lists any file under internal/handtest.

```sh inputs=internal/handtest/poly_lsp_test.go
set -e
gofmt -w internal/handtest/poly_lsp_test.go
out=$(gofmt -l internal/handtest/ 2>&1)
if [ -n "$out" ]; then
  echo "still unformatted: $out"
  exit 1
fi
echo "gofmt clean"
```
