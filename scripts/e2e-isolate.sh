# Sourced by scripts/e2e.sh and scripts/e2e-sync.sh: what keeps a suite's run
# apart from the computer it runs on. scripts/test-e2e-isolate.py exercises it.
# It is written for every bash the suites meet, macOS's bash 3.2 among them.

# e2e_temp_dir prints a new empty folder, named with no symbolic link in its
# path. macOS gives /var/folders/..., and /var is a link to /private/var. cxt
# names a repository by its real path, so a session the suite writes with the
# other name would belong to no repository.
e2e_temp_dir() {
  local made
  made="$(mktemp -d)" || return 1
  (cd "$made" && pwd -P)
}

# e2e_path <bin> <links> prints PATH with <bin> first and no other cxt on it.
# A Git hook whose program is gone runs the cxt on PATH; a cxt installed on
# this computer (~/.local/bin, /usr/local/bin, ~/go/bin) would then collect,
# upload and be diagnosed as a second program. A folder that holds another
# cxt is replaced by a new folder under <links> with links to its other
# programs, so that every other command resolves as before.
e2e_path() {
  local bin="$1" links="$2" rest="$PATH:" out="$1" dir real file n=0
  while [ -n "$rest" ]; do
    dir="${rest%%:*}"
    rest="${rest#*:}"
    [ "$dir" = "$bin" ] && continue
    if [ -f "${dir:-.}/cxt" ] && [ -x "${dir:-.}/cxt" ]; then
      real="$(cd "${dir:-.}" && pwd)" || return 1
      n=$((n + 1))
      mkdir -p "$links/$n" || return 1
      for file in "$real"/*; do
        [ "${file##*/}" != cxt ] && [ -f "$file" ] && [ -x "$file" ] || continue
        ln -s "$file" "$links/$n/${file##*/}" || return 1
      done
      dir="$links/$n"
    fi
    out="$out:$dir"
  done
  printf '%s\n' "$out"
}
