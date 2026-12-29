//go:build !windows

package music

// 无 DPAPI 时仅支持进程内登录，不降级为明文存储。
func sessionData([]byte, bool) ([]byte, error) { return nil, ErrSessionStore }
