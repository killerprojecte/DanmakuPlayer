package bili

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/andybalholm/brotli"
)

const (
	headerSize       = 16
	maxSize          = 8 << 20
	opHeartbeat      = 2
	opHeartbeatReply = 3
	opEvent          = 5
	opJoin           = 7
	opJoined         = 8
)

func packet(op uint32, data []byte) []byte {
	p := make([]byte, headerSize+len(data))
	binary.BigEndian.PutUint32(p, uint32(len(p)))
	binary.BigEndian.PutUint16(p[4:], headerSize)
	binary.BigEndian.PutUint16(p[6:], 1)
	binary.BigEndian.PutUint32(p[8:], op)
	binary.BigEndian.PutUint32(p[12:], 1)
	copy(p[headerSize:], data)
	return p
}

// 一个 WebSocket 消息可含多个协议包；压缩包内仍是完整的协议包序列。
func unpack(data []byte, inner bool, handle func(uint32, []byte) error) error {
	for len(data) > 0 {
		if len(data) < headerSize {
			return io.ErrUnexpectedEOF
		}
		n := int(binary.BigEndian.Uint32(data))
		h := int(binary.BigEndian.Uint16(data[4:]))
		version := binary.BigEndian.Uint16(data[6:])
		op := binary.BigEndian.Uint32(data[8:])
		if h < headerSize || n < h || n > len(data) {
			return errors.New("弹幕包长度无效")
		}
		body := data[h:n]
		data = data[n:]
		if version == 2 || version == 3 {
			if inner {
				return errors.New("弹幕包压缩层数异常")
			}
			plain, err := decompress(version, body)
			if err != nil {
				return err
			}
			if err = unpack(plain, true, handle); err != nil {
				return err
			}
		} else if err := handle(op, body); err != nil {
			return err
		}
	}
	return nil
}

func decompress(version uint16, body []byte) ([]byte, error) {
	src := bytes.NewReader(body)
	var r io.Reader
	if version == 2 {
		zr, err := zlib.NewReader(src)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		r = zr
	} else {
		r = brotli.NewReader(src)
	}
	plain, err := io.ReadAll(io.LimitReader(r, maxSize+1))
	if len(plain) > maxSize {
		return nil, errors.New("解压后弹幕包过大")
	}
	return plain, err
}

type chat struct {
	user, text, key string
	uid             uint64
}

func parseChat(data []byte) (chat, bool) {
	var event struct {
		Cmd  string
		Info [3]json.RawMessage
	}
	if json.Unmarshal(data, &event) != nil || len(event.Info[1]) == 0 {
		return chat{}, false
	}
	cmd, _, _ := strings.Cut(event.Cmd, ":")
	if cmd != "DANMU_MSG" {
		return chat{}, false
	}
	var m chat
	if json.Unmarshal(event.Info[1], &m.text) != nil || m.text == "" {
		return chat{}, false
	}
	// 游客收到的昵称可能缺失或已脱敏；保留原值，缺失时由界面显示访客。
	var user [2]json.RawMessage
	if json.Unmarshal(event.Info[2], &user) != nil {
		return m, true
	}
	_ = json.Unmarshal(user[1], &m.user)
	m.uid = positiveID(user[0])
	// 只缓存完整标识与常规大小的正文，避免少数异常包长时间占用去重窗口。
	var meta [6]json.RawMessage
	if len(m.text) > 4096 || json.Unmarshal(event.Info[0], &meta) != nil {
		return m, true
	}
	ms, seq := positiveID(meta[4]), positiveID(meta[5])
	if ms >= 1e12 && ms < 1e13 && seq != 0 && m.uid != 0 {
		// 同一毫秒内序号也可能碰撞，需再核对正文。
		m.key = fmt.Sprintf("%d/%d/%d/%s", ms, seq, m.uid, m.text)
	}
	return m, true
}

// 只接受十进制整数和对应字符串，不经浮点数转换以免大 ID 丢精度。
func positiveID(raw json.RawMessage) uint64 {
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		raw = raw[1 : len(raw)-1]
	}
	if len(raw) == 0 || len(raw) > 20 {
		return 0
	}
	n, err := strconv.ParseUint(string(raw), 10, 64)
	if err != nil {
		return 0
	}
	return n
}
