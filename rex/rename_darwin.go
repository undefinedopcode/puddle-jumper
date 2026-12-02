package rex

import "golang.org/x/sys/unix"

// renameNoReplace renames from to to, failing with EEXIST if to is there
// (EINVAL or ENOSYS: the filesystem can't promise that).
func renameNoReplace(from, to string) error {
	return unix.RenamexNp(from, to, unix.RENAME_EXCL)
}
