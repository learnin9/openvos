#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
image=openvos-lab:trixie
case ${1:-all} in
    all|build)
        docker build -t "$image" -f dev/Dockerfile third_party
        if [[ ${1:-all} == build ]]; then exit 0; fi
        ;;
    unit|smoke) ;;
    *) echo "用法：bash dev/test.sh [all|build|unit|smoke]" >&2; exit 2 ;;
esac

run=(docker run --rm --network none --cap-drop=ALL -v "$PWD/dev:/devtools:ro")
if [[ ${1:-all} != smoke ]]; then
    # 与生产构建分开编译测试版，固定上游 CI 使用的 libtap。
    tap=b53e4ef5257f80e881762b6143834d8aae29da1a
    curl -fsSL --retry 3 "https://codeload.github.com/zorgnax/libtap/tar.gz/$tap" |
        "${run[@]}" -i -v "$PWD/third_party/opensips:/src:ro" "$image" bash /devtools/unit.sh
fi
if [[ ${1:-all} != unit ]]; then
    "${run[@]}" -v "$PWD/opensips:/cfg:ro" -v "$PWD/rtpengine:/media-config:ro" \
        "$image" python3 -u /devtools/smoke.py
fi
