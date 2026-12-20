//go:build !darwin

package research

import (
	"io/fs"
	"syscall"
)

func isCloudPlaceholder(info fs.FileInfo) bool {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && info.Size() > 0 && st.Blocks == 0 {
		return true
	}
	return false
}
