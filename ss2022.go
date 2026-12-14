package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
)

const ss2022Method = "2022-blake3-aes-128-gcm"

// SS2022 始终使用多用户模式。服务端密钥由客户端共享，不能用作用户凭据。
type SS2022 struct {
	Port      int    `json:"port"`
	PubPort   int    `json:"pub_port"`
	ServerKey string `json:"server_key"`
	UserKey   string `json:"user_key"`
}

func newSS2022Key() string {
	var raw [16]byte
	rand.Read(raw[:])
	return base64.StdEncoding.EncodeToString(raw[:])
}

func validSS2022Key(key string) bool {
	if len(key) != base64.StdEncoding.EncodedLen(16) {
		return false
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(key)
	return err == nil && len(raw) == 16
}

func (ss *SS2022) acceptsUserKey(key string) bool {
	return key != ss.ServerKey && key != ss.UserKey && validSS2022Key(key)
}

func (ss *SS2022) ready(tcp, udp func(int) string) bool {
	return ss == nil || tcp(ss.Port) == "ours" && udp(ss.Port) == "ours"
}

func (st *State) validateSS2022() error {
	ss := st.SS2022
	if ss == nil {
		return nil
	}
	if !validSS2022Key(ss.ServerKey) || !validSS2022Key(ss.UserKey) || ss.ServerKey == ss.UserKey {
		return errors.New("SS2022 密钥无效或重复，请检查受保护的状态文件")
	}
	if ss.Port < 1 || ss.Port > 65535 || ss.PubPort < 1 || ss.PubPort > 65535 ||
		st.usedPorts("ss2022")[ss.Port] != "" || st.ss2022UDPConflict(ss.Port) ||
		st.ss2022PublicConflict("ss2022", ss.PubPort) {
		return errors.New("SS2022 端口无效或与其他协议冲突")
	}
	return nil
}

// SS2022 同时使用 TCP 和 UDP，外网映射不能和任一其他节点共用。
func (st *State) ss2022PublicConflict(protocol string, port int) bool {
	if protocol != "ss2022" {
		return st.SS2022 != nil && port == st.SS2022.PubPort
	}
	for _, other := range userProtocols {
		if _, pub := curPorts(st, other); other != protocol && pub == port {
			return true
		}
	}
	return false
}

func (st *State) ss2022UDPConflict(port int) bool {
	if h := st.Hy2; h != nil && (port == h.Port || port >= h.HopStart && port <= h.HopEnd) {
		return true
	}
	for _, out := range st.Outbounds {
		if out.Endpoint && toInt(out.Config["listen_port"]) == port {
			return true
		}
	}
	return false
}

func askSS2022Port(st *State, current int) int {
	api, err := loadUserAPIHTTPSConfig()
	if err != nil {
		die("%v", err)
	}
	var apiPort int
	if api != nil {
		bind, _ := netip.ParseAddrPort(api.Listen)
		apiPort = int(bind.Port())
	}
	def := current
	if def == 0 {
		for range 100 {
			def = randPort(st)
			if def != apiPort && !st.ss2022UDPConflict(def) && udpOwner(def) == "" {
				break
			}
			def = 0
		}
		if def == 0 {
			die("找不到 TCP 和 UDP 均可用的 SS2022 端口")
		}
	}
	for {
		p := askPort(st, "SS2022 监听端口（TCP 和 UDP）", def, "ss2022")
		if p == apiPort || st.ss2022UDPConflict(p) ||
			p != current && (portOwner(p) != "" || udpOwner(p) != "") {
			warn("端口 %d 与其他服务或 UDP 跳跃范围冲突，请换一个", p)
			continue
		}
		return p
	}
}

// 旧版在有其他入站时可能忽略未知的 state.json 字段并通过 verify-data。
func checkSS2022Rollback(st *State, target upgradeVersion) error {
	legacy, _ := parseUpgradeVersion("1.1.6-helper.4")
	if st.SS2022 != nil && (!target.helper || target.compare(legacy) <= 0) {
		return errors.New("目标版本不支持 SS2022，请先撤销相关用户的 SS2022 授权并卸载该协议")
	}
	return nil
}

func installSS2022(st *State) {
	if st.SS2022 != nil {
		warn("SS2022 已安装，改端口或重置密钥请使用管理菜单")
		return
	}
	hr()
	info("安装 Shadowsocks 2022（%s），直连公网 IP，不需要域名或证书", ss2022Method)
	info("请确认同一端口可用 TCP 和 UDP，客户端和服务器的系统时间应同步")
	port := askSS2022Port(st, 0)
	pub := askPubPort(st, port, "ss2022")
	st.SS2022 = &SS2022{Port: port, PubPort: pub, ServerKey: newSS2022Key(), UserKey: newSS2022Key()}
	applySS2022Port(st)
}

func applySS2022Port(st *State) {
	ss := st.SS2022
	applyAll(st)
	fwOpen(ss.Port)
	fwOpenProto(fmt.Sprint(ss.Port), "udp")
	ok("SS2022 监听端口 %d，外网端口 %d，请在安全组或端口映射中放行 TCP 和 UDP", ss.Port, ss.PubPort)
}

func removeSS2022(st *State) {
	if st.SS2022 == nil {
		warn("SS2022 未安装")
		return
	}
	st.SS2022 = nil
	applyAll(st)
	ok("SS2022 已卸载，重新安装会生成新的服务端密钥")
}
