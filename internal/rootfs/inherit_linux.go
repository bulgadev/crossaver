package rootfs

import (
	"os"
	"path/filepath"
	"syscall"
)

// inherit gives p its parent folder's owner, group, permissions and
// SELinux label.
func inherit(p string, dir bool) error {
	parent := filepath.Dir(p)
	st, err := os.Stat(parent)
	if err != nil {
		return err
	}
	perm := st.Mode().Perm()
	if !dir {
		perm = perm&0o666 | 0o600
	}
	if err := os.Chmod(p, perm); err != nil {
		return err
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		if err := os.Lchown(p, int(sys.Uid), int(sys.Gid)); err != nil {
			return err
		}
	}
	return copyLabel(parent, p)
}

// copyLabel copies the SELinux label. Where the parent has none (a system
// without SELinux) there is nothing to copy.
func copyLabel(from, to string) error {
	buf := make([]byte, 256)
	n, err := syscall.Getxattr(from, "security.selinux", buf)
	if err != nil {
		return nil
	}
	return syscall.Setxattr(to, "security.selinux", buf[:n], 0)
}
