validate_tlc_jar() {
    tlc_version=1.7.4
    jar=${TLC_JAR:-"$HOME/.local/share/tlaplus/$tlc_version/tla2tools.jar"}
    case "$jar" in
        /*) ;;
        *) jar="$PWD/$jar" ;;
    esac
    expected_sha=936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88
    if [ ! -f "$jar" ]; then
        printf 'Set TLC_JAR to the TLA+ %s tla2tools.jar.\n' "$tlc_version" >&2
        exit 1
    fi
    if [ "$(shasum -a 256 < "$jar" | cut -d ' ' -f 1)" != "$expected_sha" ]; then
        printf 'TLC_JAR does not match the TLA+ %s release.\n' "$tlc_version" >&2
        exit 1
    fi
}

prepare_tlc_workdir() {
    temp_root=${TMPDIR:-/tmp}
    case "$temp_root" in
        /*) ;;
        *) temp_root="$PWD/$temp_root" ;;
    esac
    work=$(mktemp -d "${temp_root%/}/mdhop-tlc.XXXXXXXX")
    trap 'rm -rf -- "$work"' EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
}
