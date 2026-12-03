#!/bin/sh
# Trình cài Bint cho Linux và macOS: tải binary dựng sẵn từ GitHub Release, kiểm SHA-256, cài vào một thư mục.
#
#   curl -fsSL https://raw.githubusercontent.com/qxbao/bint/main/install.sh | sh
#
# Windows dùng install.ps1 (xem docs/ci-cd.md, mục "CD (release.yml)").
#
# Biến môi trường (tất cả tuỳ chọn):
#   BINT_VERSION        phiên bản cần cài, có hoặc không có "v" đứng đầu (vd 1.0.0 hoặc v1.0.0).
#                       Mặc định: bản release mới nhất (không tính bản thử -rc).
#   BINT_INSTALL_DIR    thư mục đích. Mặc định: $HOME/.local/bin
#   BINT_DOWNLOAD_BASE  gốc URL tải tài sản, đường dẫn đầy đủ là <gốc>/v<ver>/<tệp>.
#                       Mặc định: https://github.com/qxbao/bint/releases/download (đổi để dùng bản sao/kiểm thử).
#   BINT_NO_VERIFY=1    bỏ qua kiểm SHA-256. Chỉ dùng khi máy không có sha256sum/shasum/openssl; mặc định, thiếu
#                       công cụ băm thì script dừng thay vì cài tệp chưa kiểm.
#   BINT_OS, BINT_ARCH  ép hệ điều hành (linux|darwin) và kiến trúc (amd64|arm64) thay cho tự dò; dùng khi kiểm thử.
#   BINT_LATEST_URL     URL trả JSON có "tag_name" của bản mới nhất. Mặc định:
#                       https://api.github.com/repos/qxbao/bint/releases/latest
#
# Toàn bộ mã nằm trong hàm main và chỉ được gọi ở dòng cuối: nếu đường ống bị cắt giữa chừng thì không chạy nửa script.

set -eu

REPO="qxbao/bint"

say() { printf '%s\n' "bint-install: $*"; }
warn() { printf '%s\n' "bint-install: warning: $*" >&2; }
die() {
	printf '%s\n' "bint-install: error: $*" >&2
	exit 1
}

have() { command -v "$1" >/dev/null 2>&1; }

# download URL ĐÍCH: tải về tệp. curl trước, wget dự phòng.
download() {
	if have curl; then
		curl -fsSL --retry 3 -o "$2" "$1" || return 1
	elif have wget; then
		wget -q -O "$2" "$1" || return 1
	else
		die "need curl or wget to download files"
	fi
}

# fetch_stdout URL: in nội dung URL ra stdout.
fetch_stdout() {
	if have curl; then
		curl -fsSL --retry 3 "$1"
	elif have wget; then
		wget -q -O - "$1"
	else
		die "need curl or wget to download files"
	fi
}

detect_os() {
	os=${BINT_OS:-$(uname -s)}
	case $os in
	Linux | linux) echo linux ;;
	Darwin | darwin) echo darwin ;;
	MINGW* | MSYS* | CYGWIN* | Windows_NT)
		die "this script is for Linux and macOS. On Windows run in PowerShell: irm https://raw.githubusercontent.com/$REPO/main/install.ps1 | iex"
		;;
	*) die "unsupported operating system: $os (supported: linux, darwin)" ;;
	esac
}

detect_arch() {
	arch=${BINT_ARCH:-$(uname -m)}
	case $arch in
	x86_64 | amd64 | x64) echo amd64 ;;
	aarch64 | arm64) echo arm64 ;;
	*) die "unsupported architecture: $arch (supported: amd64, arm64)" ;;
	esac
}

# latest_version: in tag của bản release mới nhất, bỏ "v" đầu.
latest_version() {
	url=${BINT_LATEST_URL:-https://api.github.com/repos/$REPO/releases/latest}
	body=$(fetch_stdout "$url") || die "cannot query the latest release ($url). Set BINT_VERSION (e.g. BINT_VERSION=1.0.0) to skip this lookup"
	# Không có jq: lấy "tag_name": "vX.Y.Z" bằng sed.
	tag=$(printf '%s\n' "$body" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
	[ -n "$tag" ] || die "no published release found at $url. Set BINT_VERSION to install a specific version"
	echo "${tag#v}"
}

# sha256_of TỆP: in băm SHA-256 (hex thường).
sha256_of() {
	if have sha256sum; then
		sha256sum "$1" | cut -d ' ' -f 1
	elif have shasum; then
		shasum -a 256 "$1" | cut -d ' ' -f 1
	elif have openssl; then
		openssl dgst -sha256 "$1" | sed 's/^.*= *//'
	else
		return 1
	fi
}

cleanup() {
	if [ -n "${BINT_TMP:-}" ] && [ -d "$BINT_TMP" ]; then
		rm -rf "$BINT_TMP"
	fi
}

main() {
	os=$(detect_os)
	arch=$(detect_arch)

	if [ -n "${BINT_VERSION:-}" ]; then
		version=${BINT_VERSION#v}
	else
		say "looking up the latest release"
		version=$(latest_version)
	fi
	case $version in
	[0-9]*.[0-9]*.[0-9]*) ;;
	*) die "invalid version '$version' (expected X.Y.Z or X.Y.Z-rc.N)" ;;
	esac
	case $version in
	*[!0-9A-Za-z.-]*) die "invalid version '$version' (expected X.Y.Z or X.Y.Z-rc.N)" ;;
	esac

	base=${BINT_DOWNLOAD_BASE:-https://github.com/$REPO/releases/download}
	base=${base%/}
	name="bint_${version}_${os}_${arch}"
	asset="$name.tar.gz"
	dir=${BINT_INSTALL_DIR:-$HOME/.local/bin}

	BINT_TMP=$(mktemp -d "${TMPDIR:-/tmp}/bint-install.XXXXXX") || die "cannot create a temporary directory"
	trap cleanup EXIT
	trap 'exit 1' HUP INT TERM

	say "installing bint v$version ($os/$arch) to $dir"
	download "$base/v$version/$asset" "$BINT_TMP/$asset" || die "download failed: $base/v$version/$asset (does release v$version exist for $os/$arch?)"

	if [ "${BINT_NO_VERIFY:-}" = 1 ]; then
		warn "BINT_NO_VERIFY=1: skipping SHA-256 verification"
	else
		download "$base/v$version/SHA256SUMS" "$BINT_TMP/SHA256SUMS" || die "download failed: $base/v$version/SHA256SUMS"
		want=$(awk -v f="$asset" '$2 == f || $2 == "*" f { print $1; exit }' "$BINT_TMP/SHA256SUMS")
		[ -n "$want" ] || die "$asset is not listed in SHA256SUMS"
		got=$(sha256_of "$BINT_TMP/$asset") || die "no sha256sum, shasum or openssl found, cannot verify the download. Install one of them or set BINT_NO_VERIFY=1 to skip verification"
		if [ "$got" != "$want" ]; then
			die "SHA-256 mismatch for $asset (expected $want, got $got). Nothing was installed"
		fi
		say "SHA-256 verified"
	fi

	mkdir "$BINT_TMP/x"
	tar -xzf "$BINT_TMP/$asset" -C "$BINT_TMP/x" || die "cannot extract $asset"
	[ -f "$BINT_TMP/x/$name/bint" ] || die "archive does not contain $name/bint"

	mkdir -p "$dir" || die "cannot create $dir (set BINT_INSTALL_DIR to a writable directory)"
	# Chép sang tên tạm cùng thư mục rồi mv: thay nguyên tử, kể cả khi bint cũ đang chạy.
	new="$dir/.bint.new.$$"
	cp "$BINT_TMP/x/$name/bint" "$new" || die "cannot write to $dir (set BINT_INSTALL_DIR to a writable directory)"
	chmod 755 "$new"
	mv -f "$new" "$dir/bint" || {
		rm -f "$new"
		die "cannot replace $dir/bint"
	}

	say "installed $dir/bint"
	if out=$("$dir/bint" --version </dev/null 2>&1); then
		say "$out"
	else
		warn "installed, but '$dir/bint --version' failed: $out"
	fi

	case ":$PATH:" in
	*":$dir:"*) ;;
	*)
		say "$dir is not in your PATH. Add this line to your shell profile (~/.profile, ~/.bashrc or ~/.zshrc):"
		say "  export PATH=\"$dir:\$PATH\""
		;;
	esac
}

main "$@"
