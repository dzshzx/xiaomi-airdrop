#!/usr/bin/env bash
# xiaomi-airdrop 仓库合入前检查脚本
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

echo "=== 1. Check Go version & go.mod ==="
GO_MOD_VER=$(awk '/^go / {print $2; exit}' go.mod)
if grep -q '^toolchain ' go.mod; then
    echo "FAIL: go.mod 不得包含 toolchain 行" >&2
    exit 1
fi
GO_ENV_VER=$(go env GOVERSION)
if [ "$GO_ENV_VER" != "go${GO_MOD_VER}" ]; then
    echo "FAIL: go env GOVERSION ($GO_ENV_VER) != go.mod (go${GO_MOD_VER})" >&2
    exit 1
fi
echo "OK: Go $GO_ENV_VER"

echo "=== 2. Check gofmt ==="
GOFMT="$(go env GOROOT)/bin/gofmt"
UNFMT=$("$GOFMT" -l cmd/)
if [ -n "$UNFMT" ]; then
    echo "FAIL: 以下 Go 文件未格式化：" >&2
    echo "$UNFMT" >&2
    exit 1
fi
echo "OK: gofmt clean"

echo "=== 3. Run go vet, staticcheck & go test ==="
go vet ./...
GOPROXY="file://$(go env GOMODCACHE)/cache/download,$(go env GOPROXY)" go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
go test -count=1 ./...

echo "=== 4. Shell syntax check (sh -n / bash -n) ==="
while IFS= read -r f; do
    IFS= read -r first_line <"$f" || true
    case "$first_line" in
        *bash*) bash -n "$f" ;;
        *) sh -n "$f" ;;
    esac
done < <(find module-template tools scripts -type f \( -name '*.sh' -o -name 'update-binary' \) | sort)
echo "OK: all shell scripts pass syntax check"

echo "=== 5. Public repo hygiene (no proprietary binaries / no local paths) ==="
list_repo_files() {
    if [ -e .git ]; then
        git ls-files --cached --others --exclude-standard -z
    else
        find . -path ./.git -prune -o -type f -print0
    fi
}

mapfile -d '' ALL_FILES < <(list_repo_files)
EXISTING_FILES=()
for f in "${ALL_FILES[@]}"; do
    if [ -f "$f" ]; then
        EXISTING_FILES+=("$f")
    fi
done
if [ "${#EXISTING_FILES[@]}" -eq 0 ]; then
    echo "FAIL: 未枚举到任何仓库文件，拒绝跳过检查" >&2
    exit 1
fi

BAD_BIN=$(printf '%s\n' "${EXISTING_FILES[@]}" | grep -E '(^|/)([^/]+\.(ko|so|img|zip|tar\.gz)|DomesticXOsComm)$' || true)
if [ -n "$BAD_BIN" ]; then
    echo "FAIL: 仓内发现禁止提交的二进制/压缩产物：" >&2
    echo "$BAD_BIN" >&2
    exit 1
fi

GREP_RC=0
BAD_PATH=$(grep -nE '(/home/[a-zA-Z0-9._-]+(/|$|[^a-zA-Z0-9._-])|/Users/[a-zA-Z0-9._-]+(/|$|[^a-zA-Z0-9._-])|C:\\Users\\)' -- "${EXISTING_FILES[@]}") || GREP_RC=$?
if [ "$GREP_RC" -eq 0 ]; then
    echo "FAIL: 仓内发现硬编码本机路径：" >&2
    echo "$BAD_PATH" >&2
    exit 1
elif [ "$GREP_RC" -ne 1 ]; then
    echo "FAIL: 路径扫描命令异常退出 (rc=$GREP_RC)" >&2
    exit 1
fi
echo "OK: public hygiene clean"
echo "ALL_CHECKS_PASSED"
