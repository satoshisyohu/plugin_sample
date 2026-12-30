#!/bin/sh
# ゲートを使う作業中だけ、Goの判定を呼び出す。プラグインは無関係なプロジェクトでも読み込まれるため、先に安く絞り込む。
root=${CLAUDE_PROJECT_DIR:-.}
found=
for f in "$root"/.work/*/state.json "$root"/*/.work/*/state.json; do
  if [ -e "$f" ]; then found=1; break; fi
done
[ -n "$found" ] || exit 0

input=$(cat)
case $input in
  *push*|*" pr "*|*" mr "*|*.work*|*approve*|*reset*|*-skip*|*api-implementer*|*code-reviewer*|*'"Stop"'*) ;;
  *) exit 0 ;;
esac
printf '%s' "$input" | go run -C "$(dirname "$0")/../skills/implement-api/scripts/gate" . hook
