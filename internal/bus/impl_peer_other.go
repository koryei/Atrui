//go:build !linux && !darwin

package bus

import "errors"

// peerCredUID has no pure-Go answer on this platform (Windows), so the caller
// falls back to the socket's file permissions alone.
func peerCredUID(fd int) (uint32, error) {
	return 0, errors.New("peer credentials are not available on this platform")
}
