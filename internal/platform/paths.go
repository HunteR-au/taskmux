package platform

import (
	"path/filepath"
	"strings"
)

func SameFolder(a, b string) bool {
	return a != "" && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func InsideFolder(dir, parent string) bool {
	if dir == "" || parent == "" {
		return false
	}
	norm := func(p string) string {
		return strings.TrimRight(strings.ToLower(filepath.Clean(p)), `\/`) + string(filepath.Separator)
	}
	return strings.HasPrefix(norm(dir), norm(parent))
}
