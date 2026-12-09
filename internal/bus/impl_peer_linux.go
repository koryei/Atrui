//go:build linux

package bus

import "syscall"

// peerCredUID asks the kernel which user opened the other end of the socket.
func peerCredUID(fd int) (uint32, error) {
	cred, err := syscall.GetsockoptUcred(fd, syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	if err != nil {
		return 0, err
	}
	return uint32(cred.Uid), nil
}
