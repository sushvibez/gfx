//go:build !windows

package files

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// beside makes a file in the same folder. Its mode is what any new file
// gets, which os.CreateTemp's is not.
func beside(path string) (*os.File, error) {
	for try := 0; ; try++ {
		name := path + "." + strconv.FormatInt(time.Now().UnixNano()+int64(try), 36) + ".tmp"
		if base := filepath.Base(name); len(base) > 250 {
			name = filepath.Join(filepath.Dir(path), base[len(base)-40:])
		}
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o666)
		if !os.IsExist(err) || try > 100 {
			return f, err
		}
	}
}

// keep gives the new file the owner and the mode of the old.
func keep(_, to string, old fs.FileInfo) error {
	if st, ok := old.Sys().(*syscall.Stat_t); ok {
		if os.Chown(to, int(st.Uid), int(st.Gid)) != nil {
			os.Chown(to, -1, int(st.Gid)) // the group alone, if one is in it
		}
	}
	return os.Chmod(to, old.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky))
}
