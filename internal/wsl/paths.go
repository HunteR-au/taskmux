// Package wsl knows the Linux distros of WSL: which run, what a folder there
// is called on Windows, and the helper that taskmux puts into each.
package wsl

import (
	"regexp"
	"strings"
)

// DefaultMount is where a distro shows the drives of Windows, unless its
// /etc/wsl.conf says otherwise.
const DefaultMount = "/mnt/"

// HostPrefix starts the name of a distro as a place where sessions run.
const HostPrefix = "wsl:"

// distroName is what a name may look like before it becomes part of a path or
// a file name. Windows allows little else in them.
var distroName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func ValidName(name string) bool { return distroName.MatchString(name) }

// ToWindows is the name that Windows has for a folder of a distro: a drive for
// what is mounted from Windows, and the distro's share for the rest. It is ""
// for what cannot be a full path there.
func ToWindows(distro, mount, p string) string {
	if !strings.HasPrefix(p, "/") || !ValidName(distro) || strings.ContainsRune(p, 0) {
		return ""
	}
	if mount == "" {
		mount = DefaultMount
	}
	if !strings.HasSuffix(mount, "/") {
		mount += "/"
	}
	if rest, ok := strings.CutPrefix(p, mount); ok && len(rest) > 0 && isLetter(rest[0]) && (len(rest) == 1 || rest[1] == '/') {
		return strings.ToUpper(rest[:1]) + `:\` + strings.ReplaceAll(strings.Trim(rest[1:], "/"), "/", `\`)
	}
	out := `\\wsl.localhost\` + distro
	if rest := strings.Trim(p, "/"); rest != "" {
		out += `\` + strings.ReplaceAll(rest, "/", `\`)
	}
	return out
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// FromShare splits a folder on a distro's share into the distro and the path
// there. Windows has two names for the share.
func FromShare(p string) (distro, linux string, ok bool) {
	p = strings.ReplaceAll(p, "/", `\`)
	var rest string
	for _, share := range []string{`\\wsl.localhost\`, `\\wsl$\`} {
		if len(p) >= len(share) && strings.EqualFold(p[:len(share)], share) {
			rest, ok = p[len(share):], true
		}
	}
	if !ok {
		return "", "", false
	}
	distro, rest, _ = strings.Cut(rest, `\`)
	if !ValidName(distro) {
		return "", "", false
	}
	return distro, "/" + strings.ReplaceAll(strings.Trim(rest, `\`), `\`, "/"), true
}

// ToLinux is what a distro calls a folder of Windows, or "" when it cannot
// reach it: another distro's share, or a network folder.
func ToLinux(distro, mount, p string) string {
	if d, linux, ok := FromShare(p); ok {
		if strings.EqualFold(d, distro) {
			return linux
		}
		return ""
	}
	if len(p) < 2 || p[1] != ':' || !isLetter(p[0]) {
		return ""
	}
	if mount == "" {
		mount = DefaultMount
	}
	if !strings.HasSuffix(mount, "/") {
		mount += "/"
	}
	out := mount + strings.ToLower(p[:1])
	if rest := strings.Trim(strings.ReplaceAll(p[2:], `\`, "/"), "/"); rest != "" {
		out += "/" + rest
	}
	return out
}

// Host names a distro as a place where sessions run.
func Host(distro string) string { return HostPrefix + distro }

// DistroOf is the distro that a host names, or "".
func DistroOf(host string) string {
	d, _ := strings.CutPrefix(host, HostPrefix)
	if d == host {
		return ""
	}
	return d
}

// Launcher tells whether a program opens a shell in a distro, by its name
// without ".exe" and its full path. bash.exe does when it is the one of
// Windows, not Git's.
func Launcher(name, path string) bool {
	switch name {
	case "wsl":
		return true
	case "bash":
		p := strings.ToLower(strings.ReplaceAll(path, "/", `\`))
		return strings.HasSuffix(p, `\system32\bash.exe`) || strings.Contains(p, `\windowsapps\`)
	}
	return false
}

// DistroIn is the distro that a wsl.exe command line asks for, or "" for the
// default one.
func DistroIn(argv []string) string {
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "-d" || a == "--distribution":
			if i+1 < len(argv) {
				return argv[i+1]
			}
			return ""
		case strings.HasPrefix(a, "--distribution="):
			return strings.TrimPrefix(a, "--distribution=")
		case a == "--" || a == "-e" || a == "--exec":
			return "" // the rest is the command
		case a == "-u" || a == "--user" || a == "--cd" || a == "--shell-type" || a == "--distribution-id":
			i++ // has a value
		case a == "~": // start in the home folder
		case !strings.HasPrefix(a, "-"):
			return "" // the command
		}
	}
	return ""
}
