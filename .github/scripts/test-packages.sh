#!/usr/bin/env bash
# In danh sách gói Go của một phần test trong CI (matrix.part của job Test trong ci.yml), mỗi dòng một gói.
#
# Bộ test chia ba phần chạy trên ba runner song song: a và b là các gói nặng nhất (test E2E sinh nhiều tiến trình git),
# c là mọi gói còn lại, nên gói mới tự vào c và không gói nào bị bỏ sót. Cân lại khi một phần chậm hẳn các phần khác
# (xem thời gian từng gói ở log của job, docs/ci-cd.md).
set -euo pipefail

# Đo ở CI (dc290e9, Windows): workflow 838 s, tui/app 606 s, cli 381 s, evolve 195 s, app 121 s; workflow một mình là
# đường găng nên đứng riêng ở a.
part_a='^bint/internal/workflow(/|$)'
part_b='^bint/internal/(tui|app|eval)(/|$)'

all=$(go list ./...)
case "${1:-}" in
  a) sel=$(grep -E "$part_a" <<<"$all" || true) ;;
  b) sel=$(grep -E "$part_b" <<<"$all" || true) ;;
  c) sel=$(grep -vE "$part_a|$part_b" <<<"$all" || true) ;;
  *) echo "test-packages.sh: phần phải là a, b hoặc c, được '${1:-}'" >&2; exit 2 ;;
esac
if [ -z "$sel" ]; then
  echo "test-packages.sh: phần '$1' không có gói nào" >&2
  exit 1
fi
echo "$sel"
