// Package version holds the version of this build.
package version

// Dev is the version of a build that isn't a release.
const Dev = "dev"

// Version is set by the release build with -ldflags "-X niduslabs.dev/device/internal/version.Version=1.2.3".
var Version = Dev
