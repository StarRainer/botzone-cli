#!/usr/bin/env bash
set -euo pipefail

profile=$1
summary=$2
report="${profile%.out}.txt"

go tool cover -func "$profile" > "$report"
cat "$report"

{
  echo '### Internal package coverage'
  echo '| Package | Statements covered |'
  echo '| --- | ---: |'

  # With -coverpkg, several test binaries can report the same source block.
  # Count its statements once and accept a hit from any of those binaries.
  awk '
    NR == 1 { next }
    {
      statements[$1] = $2
      if ($3 > 0) hit[$1] = 1
    }
    END {
      for (block in statements) {
        pkg = block
        sub(/^.*\/internal\//, "", pkg)
        sub(/\/[^/]+$/, "", pkg)
        total[pkg] += statements[block]
        if (hit[block]) covered[pkg] += statements[block]
      }
      for (pkg in total)
        if (total[pkg]) printf "| %s | %.1f%% |\n", pkg, 100 * covered[pkg] / total[pkg]
    }
  ' "$profile" | sort

  awk '$1 == "total:" { print "| **Total** | **" $NF "** |" }' "$report"
} >> "$summary"
