#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
image=openvos-apt:trixie
case ${1:-all} in
    all|build)
        docker build -t "$image" dev
        if [[ ${1:-all} == build ]]; then exit 0; fi
        ;;
    smoke) ;;
    *) echo "用法：bash dev/test.sh [all|build|smoke]" >&2; exit 2 ;;
esac

docker run --rm --network none --cap-drop=ALL \
    -v "$PWD/dev:/devtools:ro" -v "$PWD/opensips/lab:/cfg:ro" \
    -v "$PWD/rtpengine:/media-config:ro" \
    "$image" python3 -u /devtools/smoke.py
