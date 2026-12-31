package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

const userCLIHelp = `dun user status [USER]
dun user add [NAME] [--protocols reality,ws,anytls,hy2] [--expires VALUE]
dun user disable|enable|delete|links USER
dun user set-expire USER permanent|30|+30|-10|YYYY-MM-DD|RFC3339
dun user set-protocols USER all|reality,ws,anytls,hy2
dun user check-downgrade
dun api status|enable|rotate|disable|help`

func userCommand(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(userCLIHelp)
		return nil
	}
	if len(args) == 1 && args[0] == "check-downgrade" {
		if err := verifyUserDowngrade(false); err != nil {
			return err
		}
		fmt.Println("用户配置允许降级，请按指南备份并替换二进制")
		return nil
	}
	req, err := parseUserCLI(args)
	if err != nil {
		return err
	}
	resp, err := runUserRequest(req)
	if err != nil {
		return err
	}
	return printUserResponse(resp)
}

func parseUserCLI(args []string) (UserRequest, error) {
	req := UserRequest{Action: strings.ReplaceAll(args[0], "-", "_")}
	invalid := func() (UserRequest, error) {
		return UserRequest{}, fmt.Errorf("%w，请运行 dun user help", errUserInvalid)
	}
	values := args[1:]
	switch req.Action {
	case "status":
		if len(values) > 1 {
			return invalid()
		}
	case "add":
		for len(values) > 0 {
			arg := values[0]
			values = values[1:]
			switch arg {
			case "--protocols", "--expires":
				if len(values) == 0 || strings.HasPrefix(values[0], "--") {
					return invalid()
				}
				if arg == "--protocols" {
					if req.Protocols != nil {
						return invalid()
					}
					req.Protocols = splitUserProtocols(values[0])
				} else {
					if req.Expires != "" {
						return invalid()
					}
					req.Expires = values[0]
				}
				values = values[1:]
			default:
				if req.Name != "" || strings.HasPrefix(arg, "-") {
					return invalid()
				}
				req.Name = arg
			}
		}
	case "disable", "enable", "delete", "links":
		if len(values) != 1 {
			return invalid()
		}
	case "set_expire", "set_protocols":
		if len(values) != 2 {
			return invalid()
		}
		if req.Action == "set_expire" {
			req.Expires = values[1]
		} else {
			req.Protocols = splitUserProtocols(values[1])
		}
	default:
		return invalid()
	}
	if req.Action != "add" && len(values) > 0 {
		req.User = values[0]
	}
	return req, nil
}

func splitUserProtocols(raw string) []string {
	// 保留旧脚本显式清空授权的用法。菜单中暂停访问用「禁用用户」。
	if strings.EqualFold(raw, "none") {
		return []string{}
	}
	return strings.Split(raw, ",")
}

func printUserResponse(resp UserResponse) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(resp)
}

// 从同一次只读查询取得已安装协议和当前授权，等待输入时不持有配置锁。
func askUserProtocols(req *UserRequest, users []UserInfo) bool {
	var available []string
	var current *UserInfo
	for i := range users {
		u := &users[i]
		if u.Protected {
			available = u.Protocols
		} else if u.ID == req.User || strings.EqualFold(u.Name, req.User) {
			current = u
		}
	}
	if len(available) == 0 {
		warn("暂无可用协议，请先在主菜单安装 Reality、CF WS、AnyTLS 或 Hysteria2")
		return false
	}
	def := "all"
	if req.Action == "set_protocols" {
		if userIsDefault(req.User) {
			warn("%v", errUserProtected)
			return false
		}
		if current == nil {
			warn("%v", errUserNotFound)
			return false
		}
		// 交互期间若同名账号被删除重建，不把旧授权应用到新账号。
		req.User = current.ID
		grants := strings.Join(current.Protocols, ",")
		if grants == "" {
			grants = "无"
		}
		info("%s 当前授权：%s", current.Name, grants)
		info("设置会替换原授权。暂停访问请选择「4. 禁用用户」")
		def = "0"
	}
	info("可用协议：%s", strings.Join(available, ","))
	for {
		raw := ask("选择协议（all 全部，多个用逗号分隔，0 返回）", def)
		if raw == "0" {
			return false
		}
		// 展开为刚刚展示的列表，避免等待输入时新安装的协议被意外授权。
		protocols, err := requestedUserProtocols(strings.Split(strings.ReplaceAll(raw, "，", ","), ","), available)
		if err == nil {
			req.Protocols = protocols
			return true
		}
		warn("请输入上方列出的协议名或 all，协议名不能重复")
		def = "0"
	}
}

func userMenu(request func(UserRequest) (UserResponse, error)) {
	for {
		hr()
		info("用户管理")
		i := choose([]string{"用户列表", "用户详情", "新增用户", "禁用用户", "恢复用户", "删除用户", "设置或调整有效期", "设置可用协议", "获取节点链接及订阅", "远程 API 管理", "返回主菜单"}, 11)
		req := UserRequest{}
		switch i {
		case -1, 10:
			return
		case 9:
			userAPIMenu()
			continue
		case 0:
			req.Action = "status"
		case 2:
			req.Action = "add"
			req.Name = ask("用户名（回车自动生成，0 返回）", "自动")
			if req.Name == "0" {
				continue
			}
			if req.Name == "自动" {
				req.Name = ""
			}
		default:
			actions := map[int]string{1: "status", 3: "disable", 4: "enable", 5: "delete", 6: "set_expire", 7: "set_protocols", 8: "links"}
			req.Action = actions[i]
			req.User = ask("用户名或 ID（0 返回）", "0")
			if req.User == "0" {
				continue
			}
			if req.Action == "delete" && !confirm("确定删除该用户并撤销其代理认证？", false) {
				continue
			}
			if req.Action == "set_expire" {
				req.Expires = ask("有效期（30、+30、-10、UTC 到期时间或 permanent）", "返回")
				if req.Expires == "返回" {
					continue
				}
			}
		}
		if req.Action == "add" || req.Action == "set_protocols" {
			status, err := request(UserRequest{Action: "status"})
			if err != nil {
				warn("%v", err)
				continue
			}
			if !askUserProtocols(&req, status.Users) {
				continue
			}
		}
		if req.Action == "add" {
			req.Expires = ask("有效期（天数、UTC 到期时间或 permanent）", "permanent")
		}
		resp, err := request(req)
		if err == nil {
			err = printUserResponse(resp)
		}
		if err != nil {
			warn("%v", err)
		}
	}
}

func userAPIMenu() {
	for {
		hr()
		i := choose([]string{"查看状态", "启用远程 HTTPS API", "轮换管理 Token", "停用 API", "帮助", "返回用户管理"}, 6)
		if i < 0 || i == 5 {
			return
		}
		if i >= 1 && i <= 3 && !confirm("确定更改管理 API 设置？", false) {
			continue
		}
		if err := userAPICommand([]string{[]string{"status", "enable", "rotate", "disable", "help"}[i]}); err != nil {
			warn("%v", err)
		}
	}
}
