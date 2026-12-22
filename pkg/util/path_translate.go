package utils

import "strings"

// TranslatePath replaces a container path prefix with the real host path. Used
// when a download client (e.g. Deluge in Docker) reports file paths from inside
// its container that differ from the host filesystem. The prefix must match whole
// path components, so /data does not match /data2; trailing slashes on either
// setting don't matter. Returns path unchanged when no translation is configured
// or the prefix does not match.
func TranslatePath(path, delugePath, hostPath string) string {
	if delugePath == "" || hostPath == "" {
		return path
	}
	rest, ok := strings.CutPrefix(path, strings.TrimRight(delugePath, "/"))
	switch {
	case !ok:
		return path
	case rest == "":
		return hostPath
	case rest[0] != '/':
		return path
	}
	return strings.TrimRight(hostPath, `/\`) + rest
}
