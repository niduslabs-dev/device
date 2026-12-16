#!/bin/sh
# Rebuilds helper.dex next to this script from Helper.java with javac and the Android SDK's d8.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
sdk=${ANDROID_HOME:-$HOME/Library/Android/sdk}
jar=$sdk/platforms/android-36/android.jar
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
javac -nowarn -Xlint:-options -source 8 -target 8 -bootclasspath "$jar" -d "$out" "$here/Helper.java"
"$sdk/build-tools/36.0.0/d8" --release --min-api 34 --lib "$jar" --output "$out" $(find "$out" -name '*.class' | LC_ALL=C sort)
mv "$out/classes.dex" "$here/helper.dex"
