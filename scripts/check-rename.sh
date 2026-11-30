#!/bin/sh
# Fail when the pre-fork identity survives in code, build files or release
# configuration.
#
# Attribution ("based on XrayR ...") is allowed and expected in README,
# CHANGELOG and docs/, so this check only looks at the file types that must not
# carry the old identity: Go sources, workflow/build YAML, the Dockerfile and
# JSON configuration.
#
# Two traps this script exists to avoid:
#   * mixing `grep --exclude` with `grep --include` silently disables the include
#     list, which made the first version of this check "find" README.md;
#   * a literal pattern in the check itself would make the check fail on itself,
#     so the fragments are assembled at runtime.
set -eu

cd "$(git rev-parse --show-toplevel)"

old_owner="XrayR""-project/XrayR"
old_docs="XrayR""-doc"
pattern="${old_owner}|${old_docs}"

# git grep walks tracked files only and honours pathspecs, so docs/ is excluded
# without weakening the file type filters.
if hits="$(git grep -nI -E "${pattern}" -- \
        '*.go' '*.yml' '*.yaml' 'Dockerfile' '*.json' ':(exclude)docs' 2>/dev/null)"; then
	printf 'error: old module path or documentation URL still present:\n%s\n' "${hits}" >&2
	exit 1
fi

printf 'ok: no XrayR module path or documentation URL in code, build files or configs\n'
