#!/bin/sh
# 配布用の LiveTranscribe.app をビルドし、Developer ID で署名・公証して、GitHub Releases に下書きで上げます。
#
#	mise run release                 # wails.json の productVersion で v0.1.0 などの下書きを作る
#	mise run release -- --adhoc      # 証明書なしで、手元で動作を確かめる版だけを作る(公証も Releases もしない)
#
# 先に用意しておくもの(--adhoc では要らない):
#   - キーチェーンの「Developer ID Application」証明書(Apple Developer Program の Account Holder が作る)
#   - 公証用のプロファイル: xcrun notarytool store-credentials live-transcribe-notary \
#       --apple-id <Apple ID> --team-id <チーム ID>(App 用パスワードは appleid.apple.com で作る)
#   - gh auth login 済みで、このコミットが GitHub に push 済みであること
#
# 変えたいとき:
#   DEVELOPER_ID    署名に使う証明書の名前(デフォルトはキーチェーンにある「Developer ID Application」)
#   NOTARY_PROFILE  notarytool のプロファイル名(デフォルトは live-transcribe-notary)
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

adhoc=false
for arg in "$@"; do
  case "$arg" in
    --adhoc) adhoc=true ;;
    *) echo "知らない引数です: $arg" >&2; exit 2 ;;
  esac
done

fail() { echo "release: $*" >&2; exit 1; }

# 配るアプリの名前(wails build は wails.json の name で live-transcribe.app を作るので、付け直す)
app_name="Live Transcribe"
version=$(sed -n 's/.*"productVersion": *"\([^"]*\)".*/\1/p' wails.json)
[ -n "$version" ] || fail "wails.json に info.productVersion がありません"
tag="v$version"
zip_name="LiveTranscribe-$version-macos-arm64.zip"
out="$root/build/release"
built="$root/build/bin/live-transcribe.app"
app="$out/$app_name.app"
entitlements="$root/build/darwin/entitlements.plist"
notary_profile=${NOTARY_PROFILE:-live-transcribe-notary}

# --- 始める前に、足りないものがないか全部確かめる(途中で止まらないように) ---
[ "$(uname -s)" = Darwin ] && [ "$(uname -m)" = arm64 ] || fail "Apple シリコンの Mac で実行してください"
command -v cmake >/dev/null || fail "cmake がありません(brew install cmake)"
xcrun --find codesign >/dev/null 2>&1 || fail "Xcode の Command Line Tools がありません(xcode-select --install)"

if $adhoc; then
  identity=-
else
  if [ -n "${DEVELOPER_ID:-}" ]; then
    identity=$DEVELOPER_ID
  else
    identity=$(security find-identity -v -p codesigning | sed -n 's/.*"\(Developer ID Application: [^"]*\)".*/\1/p' | head -n 1)
  fi
  [ -n "$identity" ] || fail "キーチェーンに「Developer ID Application」の証明書がありません。
  Apple Developer の Certificates で作ってダブルクリックで入れるか、DEVELOPER_ID に名前を入れてください。
  手元で確かめるだけなら --adhoc を付けます"
  security find-identity -v -p codesigning | grep -qF "\"$identity\"" || fail "証明書「$identity」がキーチェーンにありません"
  xcrun notarytool history --keychain-profile "$notary_profile" >/dev/null 2>&1 || fail "公証用のプロファイル「$notary_profile」を使えません。
  xcrun notarytool store-credentials $notary_profile --apple-id <Apple ID> --team-id <チーム ID> で作ってください"
  command -v gh >/dev/null || fail "gh がありません(brew install gh)"
  gh auth status >/dev/null 2>&1 || fail "gh にログインしていません(gh auth login)"
  [ -z "$(git status --porcelain)" ] || fail "コミットしていない変更があります。配るものとコミットを合わせるため、先にコミットしてください"
  git fetch --quiet origin
  commit=$(git rev-parse HEAD)
  git branch -r --contains "$commit" | grep -q . || fail "このコミット($commit)がまだ GitHub にありません。先に push してください"
  if gh release view "$tag" >/dev/null 2>&1; then
    fail "$tag のリリースはもうあります。wails.json の productVersion を上げてください"
  fi
fi

# --- ビルド ---
echo "==> エンジン(transcribe.cpp)"
sh scripts/build-native.sh
echo "==> アプリ $tag"
# -trimpath: 手元のフォルダのパスをバイナリに残さない
wails build -clean -platform darwin/arm64 -trimpath
[ -d "$built" ] || fail "$built ができていません"
rm -rf "$out"
mkdir -p "$out"
ditto "$built" "$app"

# 一緒に配るライセンス(このアプリと、静的リンクしたエンジン)
licenses="$app/Contents/Resources/licenses"
mkdir -p "$licenses"
cp LICENSE "$licenses/LiveTranscribe-LICENSE"
cp .native/licenses/* "$licenses/"

# --- 署名 ---
echo "==> 署名($identity)"
# 時刻の証明(--timestamp)は Developer ID のときだけ(ad-hoc では付けられない)
if $adhoc; then timestamp=--timestamp=none; else timestamp=--timestamp; fi
codesign --force --options runtime "$timestamp" --entitlements "$entitlements" --sign "$identity" "$app"
codesign --verify --strict --verbose=2 "$app"
# マイクの許可が entitlements に入っているか
codesign -d --entitlements - --xml "$app" 2>/dev/null | grep -q "com.apple.security.device.audio-input" ||
  fail "署名にマイクの entitlement が入っていません"

if $adhoc; then
  ditto -c -k --keepParent "$app" "$out/$zip_name"
  echo
  echo "手元で確かめる版を作りました(公証していないので、ほかの Mac ではそのままでは開けません)"
  echo "  $app"
  echo "  $out/$zip_name"
  exit 0
fi

# --- 公証 ---
echo "==> 公証(数分かかります)"
ditto -c -k --keepParent "$app" "$out/notarize.zip"
result=$(xcrun notarytool submit "$out/notarize.zip" --keychain-profile "$notary_profile" --wait --output-format json)
rm -f "$out/notarize.zip"
id=$(printf '%s' "$result" | sed -n 's/.*"id" *: *"\([^"]*\)".*/\1/p')
status=$(printf '%s' "$result" | sed -n 's/.*"status" *: *"\([^"]*\)".*/\1/p')
if [ "$status" != Accepted ]; then
  echo "$result" >&2
  [ -n "$id" ] && xcrun notarytool log "$id" --keychain-profile "$notary_profile" >&2 || true
  fail "公証が通りませんでした(status: ${status:-不明})"
fi
xcrun stapler staple "$app"
xcrun stapler validate "$app"
spctl --assess --type execute --verbose=2 "$app"

# 公証の結果をつけた .app を配る zip にする
ditto -c -k --keepParent "$app" "$out/$zip_name"
(cd "$out" && shasum -a 256 "$zip_name" > "$zip_name.sha256")

# --- GitHub Releases(下書き) ---
echo "==> GitHub Releases に下書きを作る"
notes="$out/notes.md"
cat > "$notes" <<NOTES
macOS 14 以降・Apple シリコン(M1 以降)の Mac 用です。

1. \`$zip_name\` をダウンロードして開き、「$app_name」を「アプリケーション」に移します。
2. 起動して、表示に従って文字起こしのモデル(約 2.4 GB、軽い nano は約 530 MB)をダウンロードします。
   ダウンロードのあとは、ネットにつながなくても使えます。

Developer ID で署名し、Apple の公証を受けています。

SHA-256: \`$(cut -d' ' -f1 "$out/$zip_name.sha256")\`
NOTES
gh release create "$tag" --draft --target "$commit" --title "Live Transcribe $version" --notes-file "$notes" \
  "$out/$zip_name" "$out/$zip_name.sha256"
echo
echo "下書きを作りました。GitHub で中身を確かめてから「Publish release」で公開してください"
gh release view "$tag" --json url --jq .url
