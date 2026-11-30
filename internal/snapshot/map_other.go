//go:build !windows

package snapshot

import "os"

// mapFile reads the whole snapshot into memory on platforms without the
// Windows mapping API. Resident memory follows the file size, but the rest of
// the reader is unchanged.
func mapFile(path string) ([]byte, func(), error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return data, nil, nil
}
