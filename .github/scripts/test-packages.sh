#!/usr/bin/env bash
# In danh sách gói Go của một phần test trong CI (matrix.part của job Test trong ci.yml), mỗi dòng một gói.
#
# Bộ test chia bốn phần chạy trên bốn runner song song: a1/a2 (nửa này, nửa kia của internal/workflow) và b là các gói
# nặng nhất (test E2E sinh nhiều tiến trình git), c là mọi gói còn lại, nên gói mới tự vào c và không gói nào bị bỏ sót.
# Cân lại khi một phần chậm hẳn các phần khác (xem thời gian từng gói ở log của job, docs/ci-cd.md).
set -euo pipefail

# Đo ở CI (Windows): workflow 924 s khi chạy một mình trên runner (7c451d3), tui/app 249 s, cli 236 s, app 162 s.
# workflow một mình vẫn là đường găng nên a1 và a2 cùng chạy gói này, mỗi phần nửa số test (BINT_TEST_SPLIT, đặt ở
# ci.yml; testutil.RunTests chia theo tên test).
part_a='^bint/internal/workflow(/|$)'
part_b='^bint/internal/(tui|app|eval)(/|$)'

all=$(go list ./...)
case "${1:-}" in
  a1|a2) sel=$(grep -E "$part_a" <<<"$all" || true) ;;
  b) sel=$(grep -E "$part_b" <<<"$all" || true) ;;
  c) sel=$(grep -vE "$part_a|$part_b" <<<"$all" || true) ;;
  *) echo "test-packages.sh: phần phải là a1, a2, b hoặc c, được '${1:-}'" >&2; exit 2 ;;
esac
if [ -z "$sel" ]; then
  echo "test-packages.sh: phần '$1' không có gói nào" >&2
  exit 1
fi
echo "$sel"
