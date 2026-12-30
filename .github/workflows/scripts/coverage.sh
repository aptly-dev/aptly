#!/bin/sh
# Print coverage of Go cover profiles as markdown list items:
# the total of all statements and the patch coverage of the lines changed against a base commit.
#
# usage: coverage.sh <base commit or empty> <profile>...
#
# Profiles of several runs (unit tests, each aptly call of the system tests) are merged:
# a block counts once and is covered when any run covered it.

set -e

base=$1
shift

if [ $# -eq 0 ]; then
    echo "* Coverage: no profiles"
    exit 0
fi

module=$(sed -n 's/^module //p' go.mod)

changed=$(mktemp)
trap 'rm -f "$changed"' EXIT

# changed lines of Go files (without tests) as "file:line"
if [ -n "$base" ] && git cat-file -e "$base^{commit}" 2>/dev/null; then
    git diff --unified=0 "$base"...HEAD -- '*.go' ':!*_test.go' | awk '
        /^\+\+\+ b\// { file = substr($0, 7); next }
        /^@@/ {
            split($3, a, ",")
            start = substr(a[1], 2) + 0
            count = (a[2] == "") ? 1 : a[2] + 0
            for (i = 0; i < count; i++) print file ":" (start + i)
        }' > "$changed"
else
    base=""
fi

awk -v module="$module/" -v changed="$changed" -v base="$base" '
    BEGIN {
        while ((getline line < changed) > 0) want[line] = 1
        # short form for commit ids, refs like origin/master as they are
        if (length(base) == 40 && base !~ /[^0-9a-f]/) base = substr(base, 1, 12)
    }
    FNR == 1 && /^mode:/ { next }
    {
        # file:startLine.startCol,endLine.endCol numStatements count
        n[$1] = $2
        if ($3 > 0) covered[$1] = 1
    }
    END {
        for (block in n) {
            all += n[block]
            if (block in covered) hit += n[block]

            split(block, parts, ":")
            file = parts[1]; sub("^" module, "", file)
            split(parts[2], range, ",")
            split(range[1], from, "."); split(range[2], to, ".")
            for (l = from[1] + 0; l <= to[1] + 0; l++) {
                if ((file ":" l) in want) {
                    patchAll += n[block]
                    if (block in covered) patchHit += n[block]
                    break
                }
            }
        }
        if (all) printf "* Coverage (all statements): %.1f%%\n", 100 * hit / all
        if (base == "") print "* Patch coverage: no base commit"
        else if (patchAll) printf "* Patch coverage (changed statements since %s): %.1f%% (%d of %d)\n", base, 100 * patchHit / patchAll, patchHit, patchAll
        else printf "* Patch coverage: no changed statements since %s\n", base
    }' "$@"
