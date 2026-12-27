#!/usr/bin/env bash
# Check tracked files only. Local builds in ignored directories are harmless.
set -euo pipefail
export LC_ALL=C

is_build_output() {
  local path=$1 header
  case "${path,,}" in
    bin/*|dist/*|botzone|*.exe|*.test|*.out|*.dll|*.so|*.dylib|*.o|*.a) return 0 ;;
  esac

  # Never follow a checkout symlink. Executables can lack both a suffix and +x.
  [[ -f "$path" && ! -L "$path" ]] || return 1
  # Bash stops at NUL or EOF. Both can occur in the first four bytes.
  IFS= read -r -d '' -n 4 header < "$path" || :
  case "$header" in
    # ELF and Windows executables
    $'\x7fELF'|MZ*) return 0 ;;
    # Mach-O and universal binaries, in either byte order
    $'\xfe\xed\xfa\xce'|$'\xfe\xed\xfa\xcf'|$'\xce\xfa\xed\xfe'|$'\xcf\xfa\xed\xfe') return 0 ;;
    $'\xca\xfe\xba\xbe'|$'\xca\xfe\xba\xbf'|$'\xbe\xba\xfe\xca'|$'\xbf\xba\xfe\xca') return 0 ;;
  esac
  return 1
}

cd "$(git rev-parse --show-toplevel)"
git ls-files -z | {
  failed=0
  while IFS= read -r -d '' path; do
    if is_build_output "$path"; then
      printf 'Remove the tracked build artifact %q from Git.\n' "$path" >&2
      failed=1
    fi
  done
  exit "$failed"
}
