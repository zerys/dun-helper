package main

import (
	"encoding/base64"
	"errors"
)

// Keep the upstream single-password record independent of managed accounts.
func (st *State) validateSS() error {
	ss := st.SS
	if ss == nil {
		return nil
	}
	if ss.Port < 1 || ss.Port > 65535 || ss.PubPort < 1 || ss.PubPort > 65535 ||
		st.usedPorts("ss")[ss.Port] != "" || st.udpPortBusy(ss.Port, "ss") ||
		st.ssPublicConflict("ss", ss.PubPort) {
		return errors.New("SS 端口无效或与其他协议冲突")
	}
	for _, method := range ss2022Methods {
		if method.name == ss.Method && len(ss.Password) == base64.StdEncoding.EncodedLen(method.size) {
			raw, err := base64.StdEncoding.Strict().DecodeString(ss.Password)
			if err == nil && len(raw) == method.size {
				return nil
			}
		}
	}
	return errors.New("SS 加密方式或密码无效，请检查受保护的状态文件")
}

func (ss *SS) ready(tcp, udp func(int) string) bool {
	return ss == nil || tcp(ss.Port) == "ours" && udp(ss.Port) == "ours"
}

func supportsUpstreamSS(target upgradeVersion) bool {
	if target.upstream {
		return target.String() == "1.1.7"
	}
	floor, _ := parseUpgradeVersion("1.1.7-helper.1-rc.1")
	return target.helper && target.compare(floor) >= 0
}

// Older versions may validate another working inbound while ignoring "ss".
func checkSSRollback(st *State, target upgradeVersion) error {
	if st.SS != nil && !supportsUpstreamSS(target) {
		return errors.New("目标版本不支持上游 SS 配置，请保留至少一个其他入站，执行 dun remove ss 后再回滚")
	}
	return nil
}
