#!/bin/sh
# Usage: build.sh <output.apk>. Needs the Android SDK and a JDK in JAVA_HOME.
set -e
here=$(cd "$(dirname "$0")" && pwd)
sdk=${ANDROID_HOME:-$HOME/Library/Android/sdk}
tools=$(ls -d "$sdk"/build-tools/* | sort -V | tail -1)
platform=$(ls -d "$sdk"/platforms/android-* | sort -V | tail -1)/android.jar
PATH="$JAVA_HOME/bin:$PATH"
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
"$tools/aapt2" link -I "$platform" --manifest "$here/AndroidManifest.xml" -o "$out/base.apk"
javac -nowarn --release 11 -cp "$platform" -d "$out/classes" $(find "$here/src" -name '*.java')
"$tools/d8" --min-api 28 --lib "$platform" --output "$out" $(find "$out/classes" -name '*.class')
(cd "$out" && zip -q base.apk classes.dex)
"$tools/zipalign" -f 4 "$out/base.apk" "$out/aligned.apk"
[ -f "$HOME/.android/debug.keystore" ] || keytool -genkeypair -keystore "$HOME/.android/debug.keystore" -storepass android \
	-keypass android -alias androiddebugkey -dname "CN=Android Debug" -keyalg RSA -validity 10000
"$tools/apksigner" sign --ks "$HOME/.android/debug.keystore" --ks-pass pass:android --out "$1" "$out/aligned.apk"
rm -f "$1.idsig"
