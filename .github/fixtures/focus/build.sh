#!/bin/sh
# build.sh <directory>: builds focus.apk there with the Android SDK's own tools, for the emulator check.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
out=$1
tools=$ANDROID_HOME/build-tools/36.0.0
jar=$ANDROID_HOME/platforms/android-36/android.jar
mkdir -p "$out/classes"
javac -nowarn -Xlint:-options -source 8 -target 8 -bootclasspath "$jar" -d "$out/classes" "$here/Form.java"
"$tools/d8" --min-api 33 --lib "$jar" --output "$out" $(find "$out/classes" -name '*.class')
"$tools/aapt2" link -o "$out/raw.apk" -I "$jar" --manifest "$here/AndroidManifest.xml"
(cd "$out" && zip -q raw.apk classes.dex)
"$tools/zipalign" -f 4 "$out/raw.apk" "$out/focus.apk"
keytool -genkeypair -keystore "$out/debug.jks" -storepass android -alias debug -keyalg RSA -validity 30 -dname CN=debug 2>/dev/null
"$tools/apksigner" sign --ks "$out/debug.jks" --ks-pass pass:android "$out/focus.apk"
