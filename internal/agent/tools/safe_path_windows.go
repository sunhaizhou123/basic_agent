//go:build windows

package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// filepath.EvalSymlinks does not consistently resolve every Windows reparse
// point (notably directory junctions). Resolve the path from an opened handle
// so both symlinks and junctions are checked against the allowed root.
func resolveExistingPath(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	buffer := make([]uint16, 32768)
	length, err := windows.GetFinalPathNameByHandle(
		windows.Handle(file.Fd()),
		&buffer[0],
		uint32(len(buffer)),
		0,
	)
	if err != nil {
		return "", fmt.Errorf("resolve Windows reparse point: %w", err)
	}
	if length == 0 || length >= uint32(len(buffer)) {
		return "", fmt.Errorf("resolved Windows path is too long")
	}

	resolved := windows.UTF16ToString(buffer[:length])
	resolved = strings.TrimPrefix(resolved, `\\?\`)
	if strings.HasPrefix(resolved, `UNC\`) {
		resolved = `\\` + strings.TrimPrefix(resolved, `UNC\`)
	}
	return filepath.Clean(resolved), nil
}
