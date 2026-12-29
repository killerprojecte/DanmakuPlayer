package music

import (
	"bytes"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 仅限当前 Windows 用户，禁止系统弹窗，不启用 CRYPTPROTECT_LOCAL_MACHINE。
// 应用标识用来隔离用途，不作为密钥。
func sessionData(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 || len(data) > maxSessionSize {
		return nil, ErrSessionStore
	}
	app := []byte("DanmakuPlayer/qq-music/v1")
	entropy := windows.DataBlob{Data: &app[0], Size: uint32(len(app))}
	in := windows.DataBlob{Data: &data[0], Size: uint32(len(data))}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, ErrSessionStore
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	buf := unsafe.Slice(out.Data, out.Size)
	defer clear(buf)
	return bytes.Clone(buf), nil
}
