package wsl

// MountOf is where a distro shows the drives of Windows: what its helper
// said last, or else the usual place.
func MountOf(distro string) string {
	if st, ok := Latest(distro); ok && st.Snap != nil && st.Snap.Mount != "" {
		return st.Snap.Mount
	}
	return DefaultMount
}

// Mounts are the places where the distros that were looked at show the drives
// of Windows, the usual one first.
func Mounts() []string {
	mu.Lock()
	defer mu.Unlock()
	list := []string{DefaultMount}
	for _, st := range latest {
		if st.Snap == nil || st.Snap.Mount == "" {
			continue
		}
		known := false
		for _, m := range list {
			known = known || m == st.Snap.Mount
		}
		if !known {
			list = append(list, st.Snap.Mount)
		}
	}
	return list
}

// Canonical is the one name for a folder that Windows has several for: a
// distro's share is called \\wsl.localhost, and a drive that is reached
// through a distro is called by its letter.
func Canonical(p string) string {
	if distro, linux, ok := FromShare(p); ok {
		if w := ToWindows(distro, MountOf(distro), linux); w != "" {
			return w
		}
	}
	return p
}
