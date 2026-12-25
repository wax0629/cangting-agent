//go:build !embedweb

package webui

import "io/fs"

// DistFS returns nil and false when built without the embedweb build tag.
func DistFS() (fs.FS, bool) {
	return nil, false
}
