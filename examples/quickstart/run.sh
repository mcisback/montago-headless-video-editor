#!/bin/sh
# Builds the example project from edit.json in a new temporary directory and
# renders it there. The directory is kept so that you can explore the project.
# Needs bin/montago (make build), or set MONTAGO.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
montago=${MONTAGO:-$here/../../bin/montago}
"$here/make-media.sh"
work=$(mktemp -d)
cp -R "$here/media" "$work/media"
cd "$work"
"$montago" project init quickstart --resolution 1280x720 --fps 30
"$montago" transaction apply "$here/edit.json"
"$montago" project validate
"$montago" render --output quickstart.mp4
"$montago" render frame --at 4s --output frame.png
echo "project and output are in $work"
