#!/bin/sh
# Usage: build.sh <output.app>
set -e
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$1"
xcrun --sdk iphonesimulator clang -arch arm64 -mios-simulator-version-min=17.0 \
	-isysroot "$(xcrun --sdk iphonesimulator --show-sdk-path)" -fobjc-arc -Wall -Werror \
	-framework UIKit -framework Foundation -framework CoreLocation -framework LocalAuthentication \
	-framework UserNotifications -o "$1/ExploreTest" "$here/main.m"
cp "$here/Info.plist" "$1/"
codesign -s - -f "$1"
