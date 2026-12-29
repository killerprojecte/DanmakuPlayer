package bili

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
)

const event = `{"cmd":"DANMU_MSG:4:0:2:2:2:0","info":[[0,1,25,1,1700000000000,11],"点歌 测试",[12,"听众"]]}`

func TestCompressedBatch(t *testing.T) {
	for _, version := range []uint16{2, 3} {
		var buf bytes.Buffer
		var w io.WriteCloser
		if version == 2 {
			w = zlib.NewWriter(&buf)
		} else {
			w = brotli.NewWriter(&buf)
		}
		batch := append(packet(opEvent, []byte(`{"cmd":"LIVE"}`)), packet(opEvent, []byte(event))...)
		if _, err := w.Write(batch); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		p := packet(opEvent, buf.Bytes())
		binary.BigEndian.PutUint16(p[6:], version)
		var got []chat
		err := unpack(p, false, func(op uint32, body []byte) error {
			if m, ok := parseChat(body); ok {
				got = append(got, m)
			}
			return nil
		})
		if err != nil || len(got) != 1 || got[0].text != "点歌 测试" || got[0].user != "听众" || got[0].key == "" {
			t.Fatalf("version %d: got %+v, err=%v", version, got, err)
		}
	}
}

func TestChatWithOptionalName(t *testing.T) {
	for _, data := range []string{"", `,null`, `,[]`, `,[12]`, `,[12,null]`, `,[12,{}]`, `,{}`} {
		body := `{"cmd":"DANMU_MSG","info":[null,"点歌 测试"` + data + `]}`
		m, ok := parseChat([]byte(body))
		if !ok || m.user != "" || m.text != "点歌 测试" || m.key != "" {
			t.Errorf("缺少昵称时未保留正文：%s", body)
		}
	}
	m, ok := parseChat([]byte(strings.Replace(event, "听众", "听***", 1)))
	if !ok || m.user != "听***" {
		t.Error("应原样传递平台返回的昵称")
	}
}

func TestInvalidChatIDsNeverDeduplicate(t *testing.T) {
	for _, field := range []string{"1700000000000", "11", "12"} {
		for _, bad := range []string{`0`, `null`, `-1`, `""`, `"0"`, `"unknown"`, `[]`, `{}`, `true`, `0.5`} {
			m, ok := parseChat([]byte(strings.Replace(event, field, bad, 1)))
			if !ok || m.key != "" {
				t.Errorf("标识 %s 为 %s 时不应丢弃或去重", field, bad)
			}
		}
	}
}

func TestMalformedPackets(t *testing.T) {
	bad := packet(opEvent, []byte("broken"))
	binary.BigEndian.PutUint16(bad[6:], 2)
	for _, raw := range [][]byte{{1}, make([]byte, headerSize), packet(opEvent, []byte("x"))[:headerSize], bad} {
		if unpack(raw, false, func(uint32, []byte) error { return nil }) == nil {
			t.Errorf("接受了无效包 %x", raw)
		}
	}
	for _, body := range []string{`{"cmd":"DANMU_MSG","info":[[]]}`, `{"cmd":"DANMU_MSG","info":[[],null,null]}`, `{"cmd":"OTHER","info":[[],"x",[1,"y"]]}`} {
		if _, ok := parseChat([]byte(body)); ok {
			t.Errorf("误识别弹幕 %s", body)
		}
	}
}
