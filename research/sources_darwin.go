//go:build darwin

package research

import (
	"io/fs"
	"syscall"
)

// isCloudPlaceholder checks Darwin SF_DATALESS (0x40000000) or zero allocated blocks.
func isCloudPlaceholder(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return (st.Flags&0x40000000) != 0 || st.Blocks == 0
}
