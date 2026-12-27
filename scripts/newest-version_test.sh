#!/bin/sh
# Test of newest-version.sh; run by the lint job.
set -eu
cd "$(dirname "$0")"
check() {
  got=$(printf '%s\n' $2 | ./newest-version.sh)
  [ "$got" = "$1" ] || { echo "of $2: got $got, want $1" >&2; exit 1; }
}
check 0.1.0 "0.1.0-alpha.5 0.1.0 0.1.0-alpha.10"
check 0.1.0-alpha.10 "0.1.0-alpha.5 0.1.0-alpha.10 0.1.0-alpha.9 0.2.0-dev.1 sha256-68bd29 latest"
check 0.1.0-rc.1 "0.1.0-rc.1 0.1.0-beta.2 0.0.9"
check 0.10.0 "0.9.1 0.10.0 0.10.0-rc.1"
echo ok
