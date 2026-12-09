//go:build darwin

package bus

import "golang.org/x/sys/unix"

// peerCredUID asks the kernel which user opened the other end of the socket.
// macOS wants SOL_LOCAL here; SOL_SOCKET silently answers with zeros.
func peerCredUID(fd int) (uint32, error) {
	cred, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil {
		return 0, err
	}
	return cred.Uid, nil
}
