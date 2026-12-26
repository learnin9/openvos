"""仅在更新字库时运行，日常构建直接使用仓库内的 WOFF2 文件。

在有 FontTools 4.69.1 和 Brotli 1.2.0 的 Python 环境中执行
python dev/prepare_fonts.py "SourceHanSansCN-VF.ttf.woff2"

思源黑体简体中文 2.005，Adobe 官方可变字体
https://github.com/adobe-fonts/source-han-sans/tree/release/Variable/WOFF2/TTF/Subset
SHA-256 f971e3bff46f76b49e1d5510556c2297c618ec4b491a295a4e741cdd38257799

Inter 4.001 和 JetBrains Mono 2.211，直接使用 Google Fonts 的 latin 可变字体
https://fonts.gstatic.com/s/inter/v21/UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa1ZL7.woff2
https://fonts.gstatic.com/s/jetbrainsmono/v24/tDbV2o-flEEny0FZhsfKu5WU4xD7OwE.woff2
更新任一字体时同步检查 frontend/public/fonts/ 中的许可。
"""

import sys
from pathlib import Path

from fontTools import subset
from fontTools.ttLib import TTFont


ROOT = Path(__file__).resolve().parents[1]
DEST = ROOT / "frontend/src/app/fonts"


def interface_chars():
    """收集界面文案和服务端提示，避免首屏请求整套中文字库。"""
    chars = set()
    for directory in ("frontend/src", "backend/internal"):
        for path in (ROOT / directory).rglob("*"):
            if path.suffix in {".tsx", ".ts", ".css", ".go"} and not path.name.endswith("_test.go"):
                chars.update(map(ord, path.read_text(encoding="utf-8")))
    return chars


def write_subset(source, name, chars):
    font = TTFont(source, recalcTimestamp=False)
    builder = subset.Subsetter()
    builder.populate(unicodes=chars)
    builder.subset(font)
    # FontTools 会自动带上成对的镜像符号，如 ≥ 对应的 ≤。
    if not chars.issubset(font.getBestCmap()):
        raise ValueError(f"{name} 字符集不完整")
    # Adobe 在 OFL 中保留了 Source 名称。为各子集使用独立名称，保留原始版权和许可。
    family = f"OpenVOS Han {name.upper()}"
    prefix = family.replace(" ", "")
    for entry in font["name"].names:
        if entry.nameID in {1, 4, 16}:
            entry.string = family
        elif entry.nameID in {3, 6, 25} or entry.nameID > 255:
            entry.string = entry.toUnicode().replace("SourceHanSansCNVF", prefix)
    font.flavor = "woff2"
    target = DEST / f"openvos-han-{name}.woff2"
    font.save(target)
    print(target.name, len(chars), target.stat().st_size)


def main(source):
    # 英文、数字和货币符号优先使用支持等宽数字的 Inter。
    latin = set(TTFont(DEST / "inter-latin.woff2").getBestCmap())
    points = set(TTFont(source).getBestCmap()) - latin
    ui = points & interface_chars()
    remaining = points - ui
    common = {c for c in remaining if chr(c).encode("gb2312", errors="ignore")}
    write_subset(source, "ui", ui)
    write_subset(source, "common", common)
    write_subset(source, "extended", remaining - common)


if __name__ == "__main__":
    main(sys.argv[1])
