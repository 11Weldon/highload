#!/usr/bin/env bash
# Сборка отчёта и презентации из шаблонов.
# Скриншоты берутся из screenshots/ (см. docs/SCREENSHOTS_GUIDE.md):
# если файла нет — в документе остаётся заглушка с подсказкой.
set -euo pipefail
cd "$(dirname "$0")"

CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"

python3 tools/build_report.py

# DOCX через textutil (HTML -> docx)
textutil -convert docx -output "report/Отчет.docx" "report/otchet.html"
echo "built report/Отчет.docx"

# PDF отчёта и презентации через headless Chrome
"$CHROME" --headless --disable-gpu --no-pdf-header-footer \
  --print-to-pdf="report/Отчет.pdf" "file://$PWD/report/otchet.html" 2>/dev/null
echo "built report/Отчет.pdf"

"$CHROME" --headless --disable-gpu --no-pdf-header-footer \
  --print-to-pdf="report/Презентация.pdf" "file://$PWD/report/slides.html" 2>/dev/null
echo "built report/Презентация.pdf"

ls -la report/
