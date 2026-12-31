#!/bin/sh
# Usage: build.sh <output directory>. Needs the Android SDK with its NDK, and a
# JDK: JAVA_HOME, the system's, Android Studio's or Homebrew's.
set -e
here=$(cd "$(dirname "$0")" && pwd)
sdk=${ANDROID_HOME:-$HOME/Library/Android/sdk}
newest() { ls -d "$@" 2>/dev/null | sort -V | tail -1; }
tools=$(newest "$sdk"/build-tools/*)
platform=$(newest "$sdk"/platforms/android-*)/android.jar
ndk=$(newest "$sdk"/ndk/*)/toolchains/llvm/prebuilt/darwin-x86_64/bin
[ -x "$tools/d8" ] || { echo "error: no Android build-tools in $sdk"; exit 1; }
[ -f "$platform" ] || { echo "error: no Android platform in $sdk"; exit 1; }
[ -d "$ndk" ] || { echo "error: no Android NDK in $sdk/ndk"; exit 1; }
for java in "$JAVA_HOME" "$(/usr/libexec/java_home 2>/dev/null)" \
	"/Applications/Android Studio.app/Contents/jbr/Contents/Home" /opt/homebrew/opt/openjdk /opt/homebrew/opt/openjdk@*; do
	[ -n "$java" ] && [ -x "$java/bin/javac" ] && break
	java=
done
[ -n "$java" ] || { echo "error: no JDK: set JAVA_HOME"; exit 1; }
export JAVA_HOME="$java" PATH="$java/bin:$PATH"

mkdir -p "$1"
for abi in arm64-v8a:aarch64 x86_64:x86_64; do
	"$ndk/${abi#*:}-linux-android28-clang" -shared -fPIC -O2 -Wall -Werror -Wl,-z,max-page-size=16384 \
		-o "$1/${abi%:*}.so" "$here/agent.c" -llog
done
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
javac -nowarn -Xlint:-options --release 11 -cp "$platform" -d "$work/classes" "$here"/*.java
"$tools/d8" --release --min-api 28 --lib "$platform" --output "$work" "$work"/classes/explore/*.class
mv "$work/classes.dex" "$1/explore.dex"
