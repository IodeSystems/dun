#!/usr/bin/env bash
# Proof for task_path's content-keyed, per-user conversion cache:
# run.sh task-path resolves a task.yaml task under the per-user cache
# root (never shared /tmp), keyed on source path, source content,
# converter bytes and TB_BUILD; editing a source is picked up, trees
# with the same task id stay apart, and a task.toml task resolves
# directly.
#
# The env is faked with a temp HOME, a stub docker on PATH, and task
# trees built in a temp dir, so the test needs no real docker daemon
# or terminal-bench checkout. No HARBOR or config is set: task-path
# requires only TASKS.
set -u
cd "$(dirname "$0")"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail=0
check() { # $1 description, $2 condition-result (0 = pass)
	if [ "$2" -eq 0 ]; then
		echo "ok: $1"
	else
		echo "FAIL: $1"; fail=1
	fi
}
has() { # $1 file, $2 fixed string expected inside it
	grep -Fq -- "$2" "$1" 2>/dev/null
}

# --- fake env ---------------------------------------------------------------
mkdir -p "$tmp/home" "$tmp/bin"

# stub docker: DUN_TASK_PATH_MANIFEST=ok (default) -> manifest inspect
# passes (build=0), =fail -> fails (build=1).
cat > "$tmp/bin/docker" <<'EOF'
#!/usr/bin/env bash
if [ "${1:-}" = manifest ]; then
	[ "${DUN_TASK_PATH_MANIFEST:-ok}" = ok ] && exit 0 || exit 1
fi
exit 0
EOF
chmod +x "$tmp/bin/docker"

make_tree() { # $1 root, $2 instruction, $3 test marker
	mkdir -p "$1/demo/tests"
	printf 'instruction: %s\n' "$2" > "$1/demo/task.yaml"
	printf '%s\n' "$3" > "$1/demo/tests/test_outputs.py"
	printf '#!/bin/bash\nexit 0\n' > "$1/demo/run-tests.sh"
	chmod +x "$1/demo/run-tests.sh"
	printf 'FROM scratch\n' > "$1/demo/Dockerfile"
}
make_tree "$tmp/tasks-a" "Alpha instruction" "ALPHA-TEST"
make_tree "$tmp/tasks-b" "Beta instruction" "BETA-TEST"
mkdir -p "$tmp/tasks-toml/plain"
printf 'task = "plain"\n' > "$tmp/tasks-toml/plain/task.toml"
mkdir -p "$tmp/tasks-broken/broken"
printf 'instruction: Broken instruction\n' > "$tmp/tasks-broken/broken/task.yaml"

# resolve TASKS cache-or-empty manifest [task]: prints task_path's path.
resolve() {
	( if [ -n "${2:-}" ]; then export HARBOR_TASK_CACHE="$2"; else unset HARBOR_TASK_CACHE; fi
	  HOME="$tmp/home" TASKS="$1" PATH="$tmp/bin:$PATH" \
		  DUN_TASK_PATH_MANIFEST="${3:-ok}" bash ./run.sh task-path "${4:-demo}" )
}

# 1. task.yaml resolves under the default per-user cache, never /tmp,
#    with its own instruction and tests.
if pa=$(resolve "$tmp/tasks-a" "" ok 2>&1); then
	case "$pa" in
		"$tmp/home/.cache/dun/harbor-tasks/"*/harbor-tasks-demo) check "default cache root and leaf name" 0 ;;
		*) echo "FAIL: default path is not under per-user cache: $pa"; fail=1 ;;
	esac
	case "$pa" in
		/tmp/harbor-tasks-*|"${TMPDIR:-/tmp}"/harbor-tasks-*)
			echo "FAIL: path is the shared /tmp cache: $pa"; fail=1 ;;
		*) check "path is not the shared /tmp cache" 0 ;;
	esac
	has "$pa/instruction.md" "Alpha instruction"; check "instruction.md is its own tree's" $?
	has "$pa/tests/test_outputs.py" "ALPHA-TEST"; check "tests are its own tree's" $?
	[ -f "$pa/task.toml" ] && [ -f "$pa/tests/test.sh" ] && [ -f "$pa/tests/run-tests.sh" ]
	check "converted task.toml and test shim exist" $?
else
	echo "FAIL: first resolve did not exit 0: $pa"; fail=1; pa=""
fi

# 2. Unchanged source resolves to the identical path, and task.toml
#    is regenerated on a hit.
if pa2=$(resolve "$tmp/tasks-a" "" ok 2>&1); then
	[ "$pa2" = "$pa" ]; check "unchanged source gives identical path" $?
	rm -f "$pa/task.toml"
	pa2=$(resolve "$tmp/tasks-a" "" ok 2>&1)
	[ "$pa2" = "$pa" ] && [ -f "$pa/task.toml" ]
	check "cache hit regenerates task.toml at the same path" $?
else
	echo "FAIL: second resolve did not exit 0: $pa2"; fail=1
fi

# 3. Same task id from a different tree resolves separately, with its
#    own tree; the first tree's path is unchanged.
if pb=$(resolve "$tmp/tasks-b" "" ok 2>&1); then
	[ "$pb" != "$pa" ]; check "different tree gives a different path" $?
	has "$pb/instruction.md" "Beta instruction"; check "second tree instruction is its own" $?
	has "$pb/tests/test_outputs.py" "BETA-TEST"; check "second tree tests are its own" $?
	has "$pa/instruction.md" "Alpha instruction"; check "first tree path still holds its own instruction" $?
else
	echo "FAIL: second-tree resolve did not exit 0: $pb"; fail=1; pb=""
fi

# 4. HARBOR_TASK_CACHE overrides the root.
if pc=$(resolve "$tmp/tasks-a" "$tmp/custom-cache" ok 2>&1); then
	case "$pc" in
		"$tmp/custom-cache/"*/harbor-tasks-demo) check "HARBOR_TASK_CACHE root is honoured" 0 ;;
		*) echo "FAIL: override path wrong: $pc"; fail=1 ;;
	esac
	pc2=$(resolve "$tmp/tasks-a" "$tmp/custom-cache" ok 2>&1)
	[ "$pc2" = "$pc" ]; check "unchanged source identical under override root" $?
else
	echo "FAIL: override resolve did not exit 0: $pc"; fail=1
fi

# 5. Editing a source is picked up on the next resolution, and the
#    other tree's resolution is unaffected.
printf 'instruction: Alpha instruction edited\n' > "$tmp/tasks-a/demo/task.yaml"
printf 'ALPHA-EDITED\n' > "$tmp/tasks-a/demo/tests/test_outputs.py"
if pa3=$(resolve "$tmp/tasks-a" "" ok 2>&1); then
	[ "$pa3" != "$pa" ]; check "edited source gives a new path" $?
	has "$pa3/instruction.md" "Alpha instruction edited"; check "edited instruction is picked up" $?
	has "$pa3/tests/test_outputs.py" "ALPHA-EDITED"; check "edited tests are picked up" $?
else
	echo "FAIL: edited resolve did not exit 0: $pa3"; fail=1
fi
pb2=$(resolve "$tmp/tasks-b" "" ok 2>&1)
[ "$pb2" = "$pb" ]; check "other tree unaffected by the edit" $?

# 6. Key includes the source path: an identical copy of a tree at a
#    different path resolves separately.
cp -a "$tmp/tasks-b" "$tmp/tasks-c"
if pd=$(resolve "$tmp/tasks-c" "" ok 2>&1); then
	[ "$pd" != "$pb" ]; check "identical content at a different path gives a different path" $?
	has "$pd/instruction.md" "Beta instruction"; check "copy resolves with its own content" $?
else
	echo "FAIL: copied-tree resolve did not exit 0: $pd"; fail=1
fi

# 7. Key includes the converter bytes: a copy of the harbor dir with
#    only a comment added to the converter resolves separately.
mkdir -p "$tmp/harbor-copy"
cp ./run.sh ./convert_task_yaml.py "$tmp/harbor-copy/"
printf '# converter bytes changed\n' >> "$tmp/harbor-copy/convert_task_yaml.py"
if pe=$(HOME="$tmp/home" TASKS="$tmp/tasks-b" PATH="$tmp/bin:$PATH" \
		DUN_TASK_PATH_MANIFEST=ok bash "$tmp/harbor-copy/run.sh" task-path demo 2>&1); then
	[ "$pe" != "$pb" ]; check "changed converter bytes give a different path" $?
	has "$pe/instruction.md" "Beta instruction"; check "converter-copy path still converts" $?
else
	echo "FAIL: converter-copy resolve did not exit 0: $pe"; fail=1
fi

# 8. Key includes TB_BUILD: manifest failure (build=1) resolves
#    separately, builds the environment, and repeats identically.
if pf=$(resolve "$tmp/tasks-b" "" fail 2>&1); then
	[ "$pf" != "$pb" ]; check "TB_BUILD=1 gives a different path" $?
	[ -f "$pf/environment/Dockerfile" ]; check "TB_BUILD=1 builds the task environment" $?
	pf2=$(resolve "$tmp/tasks-b" "" fail 2>&1)
	[ "$pf2" = "$pf" ]; check "TB_BUILD=1 unchanged gives identical path" $?
	pb3=$(resolve "$tmp/tasks-b" "" ok 2>&1)
	[ "$pb3" = "$pb" ]; check "TB_BUILD=0 path unaffected by a build=1 resolve" $?
else
	echo "FAIL: TB_BUILD=1 resolve did not exit 0: $pf"; fail=1
fi

# 9. A task.toml task resolves to its source directory directly.
if pt=$(resolve "$tmp/tasks-toml" "" ok plain 2>&1); then
	[ "$pt" = "$tmp/tasks-toml/plain" ]; check "task.toml task resolves directly" $?
else
	echo "FAIL: task.toml resolve did not exit 0: $pt"; fail=1
fi

# 10. A task with neither file fails without printing a path.
out=$(resolve "$tmp/tasks-broken" "" ok nope 2>/dev/null)
[ $? -ne 0 ] && [ -z "$out" ]; check "unknown task fails without printing a path" $?

# 11. A conversion failure (build=1 without a Dockerfile) fails
#     without printing a path and leaves no staging dir behind.
out=$(resolve "$tmp/tasks-broken" "" fail broken 2>/dev/null)
[ $? -ne 0 ] && [ -z "$out" ]; check "failed conversion prints no path" $?
[ -z "$(find "$tmp/home/.cache/dun/harbor-tasks" -name '.harbor-tasks-*.tmp.*' -print -quit 2>/dev/null)" ]
check "failed conversion leaves no staging dir" $?

# 12. The key also covers symlink targets and executable bits.
make_tree "$tmp/tasks-link" "Link instruction" "LINK-TEST"
ln -s tests/test_outputs.py "$tmp/tasks-link/demo/link"
pl=$(resolve "$tmp/tasks-link" "" ok 2>&1) || { echo "FAIL: link resolve: $pl"; fail=1; pl=""; }
ln -sfn run-tests.sh "$tmp/tasks-link/demo/link"
pl2=$(resolve "$tmp/tasks-link" "" ok 2>&1) || { echo "FAIL: retargeted resolve: $pl2"; fail=1; pl2=""; }
[ -n "$pl" ] && [ -n "$pl2" ] && [ "$pl2" != "$pl" ]
check "retargeted symlink gives a different path" $?
chmod -x "$tmp/tasks-link/demo/run-tests.sh"
pl3=$(resolve "$tmp/tasks-link" "" ok 2>&1) || { echo "FAIL: chmod resolve: $pl3"; fail=1; pl3=""; }
[ -n "$pl3" ] && [ "$pl3" != "$pl2" ]
check "lost executable bit gives a different path" $?

[ "$fail" -eq 0 ] || { echo "test_task_path: FAILED"; exit 1; }
echo "test_task_path: ok"
