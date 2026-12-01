#!/usr/bin/env bash
# REPORT.md -> JianZhang-HW10-REPORT.pdf (pandoc to self-contained HTML, then headless Chrome)
set -euo pipefail
cd "$(dirname "$0")/.."
TMP=$(mktemp -d)
cp scripts/report.css "$TMP/report.css"
pandoc REPORT.md -f gfm -t html5 --standalone --embed-resources --css "$TMP/report.css" \
  --metadata title="HW10 Report — Jian Zhang" -o "$TMP/report.html"
"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" --headless=new --disable-gpu \
  --no-pdf-header-footer --print-to-pdf="$PWD/JianZhang-HW10-REPORT.pdf" "file://$TMP/report.html" 2>/dev/null
echo "wrote JianZhang-HW10-REPORT.pdf"
