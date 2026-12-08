#!/bin/sh
# transcribe.cpp(文字起こしと話者分離のエンジン)を固定のバージョンで取ってきて、
# 静的ライブラリとしてビルドし、.native/ にインストールします。Go の engine パッケージが cgo でリンクします。
# すでに同じバージョンが入っていれば何もしません。
set -eu

VERSION=v0.6.0
COMMIT=fcdf11ce393741db1bf7a84c9d3b6d74c6684866
# 配るアプリが動く最も古い macOS(Info.plist の LSMinimumSystemVersion と合わせる)
MIN_MACOS=14.0
# ビルドの設定を変えたら上げる(できているものを作り直させる)
BUILD_REV=2

root=$(cd "$(dirname "$0")/.." && pwd)
dest="$root/.native"
stamp="$dest/VERSION"

if [ -f "$stamp" ] && [ "$(cat "$stamp")" = "$COMMIT $MIN_MACOS $BUILD_REV" ]; then
  exit 0
fi

if [ "$(uname -s)" != Darwin ] || [ "$(uname -m)" != arm64 ]; then
  echo "transcribe.cpp のビルドは Apple Silicon の Mac だけに対応しています" >&2
  exit 1
fi

work="$dest/src"
rm -rf "$dest"
mkdir -p "$dest"
git -c advice.detachedHead=false clone --quiet --depth 1 --branch "$VERSION" https://github.com/handy-computer/transcribe.cpp "$work"
got=$(git -C "$work" rev-parse HEAD)
if [ "$got" != "$COMMIT" ]; then
  echo "transcribe.cpp $VERSION のコミットが想定と違います($got)。タグが付け替えられた可能性があるので止めます" >&2
  exit 1
fi

# エラーメッセージに入るソースのパス(__FILE__)から手元のフォルダを消す(配るバイナリにユーザー名を残さない)
prefix_map="-ffile-prefix-map=$work/=transcribe.cpp/"
cmake -S "$work" -B "$work/build" \
  -DCMAKE_BUILD_TYPE=Release \
  -DCMAKE_C_FLAGS="$prefix_map" \
  -DCMAKE_CXX_FLAGS="$prefix_map" \
  -DCMAKE_OBJC_FLAGS="$prefix_map" \
  -DCMAKE_OSX_ARCHITECTURES=arm64 \
  -DCMAKE_OSX_DEPLOYMENT_TARGET="$MIN_MACOS" \
  -DCMAKE_INSTALL_PREFIX="$dest" \
  -DTRANSCRIBE_BUILD_SHARED=OFF \
  -DTRANSCRIBE_BUILD_TESTS=OFF \
  -DTRANSCRIBE_BUILD_EXAMPLES=OFF \
  -DTRANSCRIBE_INSTALL=ON >/dev/null
cmake --build "$work/build" -j "$(sysctl -n hw.ncpu)" >"$dest/build.log" 2>&1 || { tail -30 "$dest/build.log" >&2; exit 1; }
cmake --install "$work/build" >/dev/null

# 静的リンクするので、ライセンス表記をアプリに同梱できるよう残しておく
mkdir -p "$dest/licenses"
cp "$work/LICENSE" "$dest/licenses/transcribe.cpp-LICENSE"
cp "$work/THIRD-PARTY-LICENSES.md" "$dest/licenses/transcribe.cpp-THIRD-PARTY-LICENSES.md"
cp "$work/ggml/LICENSE" "$dest/licenses/ggml-LICENSE"

rm -rf "$work"
echo "$COMMIT $MIN_MACOS $BUILD_REV" > "$stamp"
echo "transcribe.cpp $VERSION を $dest にビルドしました"
