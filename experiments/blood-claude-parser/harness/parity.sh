#!/bin/sh
# Compare the two commands byte for byte. Usage: parity.sh GO_BIN BLOOD_BIN ROOT LIST OUT_DIR
# OUT_DIR holds output derived from the transcripts: keep it outside the repository.
set -eu
go=$1 blood=$2 root=$3 list=$4 out=$5
mkdir -p "$out"
status=0
for mode in summary records; do
  "$go" $mode "$root" "$list" > "$out/go.$mode" &
  "$blood" $mode "$root" "$list" > "$out/blood.$mode"
  wait $!
  if cmp "$out/go.$mode" "$out/blood.$mode"; then
    echo "$mode: identical, $(grep -c '' "$out/go.$mode") lines"
  else
    echo "$mode: $(diff "$out/go.$mode" "$out/blood.$mode" | grep -c '^<') of $(grep -c '' "$out/go.$mode") Go lines differ"
    status=1
  fi
done
exit $status
