#!/usr/bin/env bash
# tinyasr-mirror.sh — 把 TinyASR 模型下载到本地/内网，供 COS 语音输入离线使用。
#
# 背景：COS 工作台/助手的「语音输入」在浏览器内用 TinyASR 做本地转写，模型按需从
# 可配置 base URL 加载（默认 hf-mirror 镜像）。内网/离线部署时先用本脚本把模型拉下来，
# 再由静态文件服务把它们放到 <base>/<name>.gz 路径下，并把环境变量
#   COS_VOICE_MODEL_BASE=<该目录的 URL>
# 交给前端（见 docs/plans/2026-12-30-本地语音输入-TinyASR接入-设计与实测.md）。
#
# 用法：
#   ./scripts/tinyasr-mirror.sh /path/to/models            # 下载全部 41 个语言包 + 基础文件（约 1.5GB）
#   ONLY="zh en-ru-uk" ./scripts/tinyasr-mirror.sh /path   # 只下中文 + 英文/俄/乌（约 76MB）
#
# 模型：TelegramMessenger/TinyASR（GPL-3.0）
#   https://huggingface.co/TelegramMessenger/TinyASR/resolve/7a22af6ecb5b28aab96afb92be6b528b079a4d7d/models/
set -euo pipefail

MIRROR="${TINYASR_MIRROR:-https://hf-mirror.com}"
REPO="TelegramMessenger/TinyASR"
REV="7a22af6ecb5b28aab96afb92be6b528b079a4d7d"
DEST="${1:?用法: $0 <输出目录>}"

BASE="${MIRROR}/${REPO}/resolve/${REV}/models"

# 基础文件（任何语种都必下）
CORE=(
  silero_vad.onnx.gz
  tinypar.tpar.gz
  tinylid.bin.gz
)

# 全部语言包（来自 models.js 的 PACKS 键；每组一个 .tzf.gz）
ALL_PACKS=(
  en-ru-uk en-es-it-pt fr-de nl-sv-no-da-is-af pl-cs-sk bg-sr-hr-bs-sl-mk hu-fi-et ro-sq lt-lv el be
  ka-hy tr-az ku fa he ar am kk-ky uz tt-ba tg tk mn zh yue ja ko vi th-lo en-km my id-ms hi-mr-ur bn
  gu-bn-pa-si-or-as ta-te-kn-ml
)

PACKS=("${ALL_PACKS[@]}")
if [[ -n "${ONLY:-}" ]]; then
  PACKS=(${ONLY})
fi

mkdir -p "$DEST"
fetch() {
  local name="$1"
  local out="$DEST/$name"
  if [[ -s "$out" ]]; then
    echo "已有 $name，跳过"
    return
  fi
  echo "下载 $name …"
  curl -fL --retry 3 -C - -o "$out" "$BASE/$name"
}

for f in "${CORE[@]}"; do fetch "$f"; done
for p in "${PACKS[@]}"; do fetch "$p.tzf.gz"; done

echo
echo "完成：$DEST"
echo "内网部署：用静态文件服务把 $DEST 暴露为 <base>，每个文件在 <base>/<文件名> 可访问；"
echo "然后设 COS_VOICE_MODEL_BASE=<base>/（以 / 结尾）。"
