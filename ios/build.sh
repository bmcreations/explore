#!/bin/sh
# Usage: build.sh <output.dylib>
set -e
here=$(cd "$(dirname "$0")" && pwd)
sdk=$(xcrun --sdk iphonesimulator --show-sdk-path)
xcrun --sdk iphonesimulator clang -arch arm64 -mios-simulator-version-min=17.0 -isysroot "$sdk" \
	-fobjc-arc -O2 -Wall -Werror -Wno-deprecated-declarations -dynamiclib \
	-framework UIKit -framework Foundation -framework QuartzCore -framework WebKit -framework CoreGraphics \
	-o "$1" "$here"/*.m
codesign -s - -f "$1"
