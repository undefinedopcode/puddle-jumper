package rex

import "golang.org/x/sys/unix"

// renameNoReplace renames from to to, failing with EEXIST if to is there
// (EINVAL or ENOSYS: the filesystem can't promise that).
func renameNoReplace(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}
