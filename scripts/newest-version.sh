#!/bin/sh
# Prints the newest version among the tags on stdin, one per line. As in Semantic Versioning a release is newer than its
# pre-releases: 0.1.0 > 0.1.0-alpha.10 > 0.1.0-alpha.5. Development builds and other tags are ignored.
set -eu
# sort -V puts ~ before everything, also before the end of the line.
grep -E '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' | grep -v -- '-dev' | sed 's/-/~/' | sort -V | tail -n 1 | sed 's/~/-/'
