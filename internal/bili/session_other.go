//go:build !windows

package bili

// 不支持 DPAPI 的平台只保留本次进程的授权，不退回明文文件。
func sessionData([]byte, bool) ([]byte, error) { return nil, ErrSessionStore }
