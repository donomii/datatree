#!/bin/sh

# Installer smoke test: install into a throwaway prefix, then run the installed
# launcher outside the project directory.

PROJECT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$PROJECT_DIR" || exit 1

WORK="$(mktemp -d "${TMPDIR:-/tmp}/datatree-install-test.XXXXXX")" || exit 1

fail() {
    echo "FAIL: $1"
    exit 1
}

echo "Installing into throwaway prefix $WORK/prefix ..."
DATATREE_PREFIX="$WORK/prefix" ./install.sh > "$WORK/install.log" 2>&1 || fail "install.sh exited non-zero; see $WORK/install.log"

for installed in bin/datatree libexec/datatree libexec/datatree-lance-helper; do
    if [ -x "$WORK/prefix/$installed" ]; then
        echo "OK: installed $installed"
    else
        fail "installer did not create $WORK/prefix/$installed"
    fi
done

if [ -L "$WORK/prefix/bin/datatree" ] && [ "$(readlink "$WORK/prefix/bin/datatree")" = "../libexec/datatree" ]; then
    echo "OK: bin/datatree links to the single release binary"
else
    fail "expected bin/datatree to link to ../libexec/datatree, got $(readlink "$WORK/prefix/bin/datatree")"
fi

if [ -L "$WORK/prefix/bin/dt" ] && [ "$(readlink "$WORK/prefix/bin/dt")" = "../libexec/datatree" ]; then
    echo "OK: bin/dt links to the single release binary"
else
    fail "expected bin/dt to link to ../libexec/datatree, got $(readlink "$WORK/prefix/bin/dt")"
fi

mkdir "$WORK/empty" || fail "cannot create the empty working directory"
(cd "$WORK/empty" && unset DATATREE_LANCE_HELPER && "$WORK/prefix/bin/datatree" -test-installed-layout && "$WORK/prefix/bin/datatree" -test) || fail "the installed launcher self-test failed for prefix $WORK/prefix"

echo "Installer smoke test passed."
echo "Installer smoke-test files remain at $WORK for inspection."
