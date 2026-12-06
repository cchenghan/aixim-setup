#!/bin/sh
# Build both releases on macOS with Go and Xcode Command Line Tools.
set -eu
cd "$(dirname "$0")/.."
src=$(pwd)
out=${1:-"$src/dist"}
mkdir -p "$out"
out=$(cd "$out" && pwd)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT

app="$stage/AIXIM Setup.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp packaging/Info.plist "$app/Contents/Info.plist"
cp LICENSE "$app/Contents/Resources/LICENSE.txt"
cp -R third_party "$app/Contents/Resources/third_party"

icons="$stage/AIXIM.iconset"
mkdir "$icons"
sips -s format png -z 1024 1024 packaging/aixim.svg --out "$stage/brand.png" >/dev/null
for size in 16 32 128 256 512; do
  sips -z "$size" "$size" "$stage/brand.png" --out "$icons/icon_${size}x${size}.png" >/dev/null
  retina=$((size * 2))
  sips -z "$retina" "$retina" "$stage/brand.png" --out "$icons/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$icons" -o "$app/Contents/Resources/AIXIM.icns"

for arch in arm64 amd64; do
  clang_arch=$arch
  if [ "$arch" = amd64 ]; then clang_arch=x86_64; fi
  CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" CC="xcrun clang -arch $clang_arch" MACOSX_DEPLOYMENT_TARGET=13.0 \
    go build -mod=readonly -buildvcs=false -trimpath -ldflags="-s -w -buildid=" -o "$stage/mac-$arch" .
done
lipo -create "$stage/mac-arm64" "$stage/mac-amd64" -output "$app/Contents/MacOS/AIXIM-Setup"
codesign --force --sign - "$app"
codesign --verify --strict "$app"
ditto -c -k --norsrc --keepParent "$app" "$stage/AIXIM-Setup-macOS.zip"

win="$stage/windows"
mkdir "$win"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 \
  go build -mod=readonly -buildvcs=false -trimpath -ldflags="-H windowsgui -s -w -buildid=" -o "$win/AIXIM-Setup.exe" .
cp LICENSE "$win/LICENSE.txt"
cp -R third_party "$win/third_party"
(cd "$win" && zip -q -X -r "$stage/AIXIM-Setup-Windows-x64.zip" .)

# Package only the standalone project. Local worktrees and verification data are excluded.
project="$stage/aixim-setup"
mkdir "$project"
cp .gitignore LICENSE README.md go.mod go.sum ./*.go ./*.m "$project/"
cp -R internal ui packaging scripts third_party "$project/"
(cd "$stage" && zip -q -X -r AIXIM-Setup-source.zip aixim-setup -x '*/.DS_Store')
(cd "$stage" && shasum -a 256 AIXIM-Setup-*.zip > SHA256SUMS)
for file in "$stage"/AIXIM-Setup-*.zip "$stage/SHA256SUMS"; do
  cp "$file" "$out/"
done
