package bili

import (
	"bytes"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 用当前 Windows 用户的 DPAPI 保护，应用标识只用于隔离不同用途的会话。
func sessionData(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 || len(data) > maxSessionSize {
		return nil, ErrSessionStore
	}
	app := []byte("DanmakuPlayer/bilibili/v1")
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
