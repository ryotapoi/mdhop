#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C
cd "$(dirname "$0")/.."

if [[ $# -ne 1 ]]; then
	printf 'Usage: %s <tag>\n' "$0" >&2
	exit 2
fi
base=$(git rev-parse --verify --end-of-options "refs/tags/$1^{commit}")

source_go_files() {
	while IFS= read -r -d '' path; do
		case "/$path" in
			*/testdata/*) continue ;;
			*.go) printf '%s\0' "$path" ;;
		esac
	done
}

working_go_files() {
	git ls-files -z -- '*.go' | source_go_files |
		while IFS= read -r -d '' path; do
			if [[ -f "$path" ]]; then
				printf '%s\0' "$path"
			fi
		done
}

package_dirs() {
	while IFS= read -r -d '' path; do
		case "/$path" in
			*/.*|*/_*|*/vendor/*) continue ;;
		esac
		case "$path" in
			*/*) printf '%s\n' "${path%/*}" ;;
			*) printf '.\n' ;;
		esac
	done | sort -u
}

os_files() {
	local path filename os arch platform
	while IFS= read -r -d '' path; do
		filename=${path##*/}
		filename=${filename%.go}
		filename=${filename%_test}
		if [[ "$filename" != *_* ]]; then
			continue
		fi
		for platform in $platforms; do
			os=${platform%/*}
			arch=${platform#*/}
			if [[ "$filename" == *_"$os" || "$filename" == *_"$os"_"$arch" ]]; then
				printf '%s\n' "$path"
				break
			fi
		done
	done | sort -u
}

lines() {
	if [[ -n "$1" ]]; then
		printf '%s\n' "$1"
	fi
}

changes() {
	local kind=$1
	local old=$2
	local current=$3
	comm -23 <(lines "$old") <(lines "$current") | sed "s/^/- $kind /"
	comm -13 <(lines "$old") <(lines "$current") | sed "s/^/+ $kind /"
}

tag_go_files() {
	git ls-tree -rz --name-only "$base" | source_go_files
}

print_section() {
	if [[ -n "$2" ]]; then
		printf '%s\n%s\n' "$1" "$2"
	fi
}

platforms=$(go tool dist list)
old_packages=$(tag_go_files | package_dirs)
new_packages=$(working_go_files | package_dirs)
old_os_files=$(tag_go_files | os_files)
new_os_files=$(working_go_files | os_files)

surfaces=$(
	git diff --no-renames --name-status "$base" -- '*.golden' go.mod tools/go.mod
	changes package "$old_packages" "$new_packages"
	changes 'OS file' "$old_os_files" "$new_os_files"
)
checks=$(git diff --no-renames --name-status "$base" -- internal/conventions/ scripts/ .github/workflows/ .golangci.yml)
exceptions=$(git diff --no-renames --no-ext-diff --no-textconv --no-color --unified=0 \
	--src-prefix=a/ --dst-prefix=b/ "$base" -- '*.go' ':(exclude,glob)**/testdata/**' | awk '
	function header_path(line) {
		line = substr(line, 5)
		sub(/\t$/, "", line)
		sub(/^[ab]\//, "", line)
		sub(/^"[ab]\//, "\"", line)
		return line
	}

	/^diff --git / { hunk = 0; printed = 0 }
	!hunk && /^--- / { old_file = header_path($0) }
	!hunk && /^\+\+\+ / { file = $0 == "+++ /dev/null" ? old_file : header_path($0) }
	/^@@ / { hunk = 1 }
	hunk && /^[+-]/ && (/\/\/nolint([^[:alnum:]_]|$)/ || /(^|[^[:alnum:]_])t[.]Skip(f|Now)?[[:space:]]*\(/) {
		if (!printed) {
			print file
			printed = 1
		}
		print
	}
')

print_section 'Surfaces' "$surfaces"
print_section 'Checks' "$checks"
print_section 'Exceptions' "$exceptions"
