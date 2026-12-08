#!/bin/sh
# E2E 用のアプリを開発モード(-tags dev)+ 差し替えフック(-tags e2e)でビルドして起動する。
# `wails dev` は配布用と同じ build/bin に書き出して終了時に消すので使わない。
set -eu
cd "$(dirname "$0")/../.."
# 文字起こしのエンジン(transcribe.cpp)を静的リンクするので、先にビルドしておく(できていれば何もしない)
sh scripts/build-native.sh
# main.go が frontend/dist を embed するので、ビルド前のクローンでも通るように置いておく
mkdir -p frontend/dist
[ -n "$(ls -A frontend/dist)" ] || touch frontend/dist/.gitkeep
# リンクフラグ(UniformTypeIdentifiers と、対応する macOS 14)は mise.toml の [env] で入る
mise exec -- go build -tags dev,e2e -o frontend/e2e/.bin/live-transcribe-e2e .
exec frontend/e2e/.bin/live-transcribe-e2e
