package provider

import "fmt"

// pikeway_binary.go requires a release checksum before any update is staged.
// Local rollback continues to use the previously installed executable.

func pikewayRequireReleaseChecksum(checksumURL string) error {
	if checksumURL == "" {
		return errAssetChecksum.WithCause(fmt.Errorf("release is missing checksums.txt"))
	}
	return nil
}
