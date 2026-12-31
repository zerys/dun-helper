# dun-helper 升级、迁移与回滚

正式版 [`v1.1.7-helper.1`](https://github.com/zerys/dun-helper/releases/tag/v1.1.7-helper.1) 的迁移、自升级和回滚适用于 Linux amd64 及 arm64 的 systemd 和 OpenRC。旧候选版 `v1.1.6-helper.1-rc.1` 的内置迁移和自升级仅适用于 systemd。仓库由 `zerys/dun` 迁至 `zerys/dun-helper`，维护分支为 `helper`，部署继续使用 `dun` 和 `/etc/dun`。[性能优化生产验收](#性能优化生产验收) · [Alpine 使用说明](#alpine-openrc) · [上游项目](https://github.com/byJoey/dun)

从 `v1.1.7-helper.1-rc.2` 或 `v1.1.7-helper.1-rc.1` 可[直接升级至正式版](#候选版与正式版)。如果在 `v1.1.6-helper.5` 或其候选版中使用过多用户 SS2022，请先阅读[旧 SS 清理步骤](#在-helper5-备份并移除旧授权)。仍需独立 SS 凭据的服务器请继续使用 helper.5。

## 从 Podman 版本迁移

`v1.1.5-podman.8` 是仓库迁移的桥接版。旧版自升级器固定使用改名前的仓库地址。仍运行 `.7` 或更早 Podman 版本的系统请从 `zerys/dun-helper` 的 `.8` 发布页下载 `dun-linux-amd64`、`SHA256SUMS` 和 `DUN-COMPAT.json`，按手工步骤校验并替换二进制。[桥接版发行页](https://github.com/zerys/dun-helper/releases/tag/v1.1.5-podman.8) · [手工安装桥接版](podman-nat.md#下载校验和备份)

桥接版的版本输出为 `dun 1.1.5-podman.8`。确认两个服务均为 `active`，已启用 NAT 回源时执行 `dun nat-origin status` 核对运行状态。此后即可使用 `dun upgrade`，继续使用原有用户、API Token、证书与 Cloudflare 规则。

## 从上游原版迁移

正式版安装器支持由 systemd 或 OpenRC 管理的上游官方 `1.1.5`、`1.1.6` 和 `1.1.7`。迁移会校验发行资产和本机上游二进制，备份原版及本地配置，然后原子替换 dun 二进制并重启 dun 服务。继续使用现有 sing-box、端口和域名、证书、节点凭据及订阅。先确认原有节点和订阅可用。以下示例用于 Debian 等 Linux amd64 和 arm64 的 systemd 环境，安装器自动选择架构。[历史 ARM64 候选版验收](#双架构候选版试用与验收) · [OpenRC 迁移命令](#alpine-openrc)

```bash
dun version
systemctl is-active dun.service dun-sb.service
bash <(curl -fsSL https://github.com/zerys/dun-helper/releases/download/v1.1.7-helper.1/install.sh) --migrate v1.1.7-helper.1
dun version
systemctl is-active dun.service dun-sb.service
dun upgrade verify-data
dun user status
dun upgrade list
```

迁移前 `dun version` 应显示原版版本号，例如 `dun 1.1.7`。迁移成功后应显示 `dun-helper 1.1.7-helper.1`。两次服务检查都应输出两行 `active`，迁移后的数据检查应输出 `dun upgrade data OK`。`dun user status` 应能识别受保护的默认账号。用原客户端通过原节点传输实际流量并刷新原订阅。`dun upgrade list` 会列出已保留的原版回滚备份。[原版回滚条件](#失败与回滚)

### 上游原版 1.1.7

原版 `1.1.7` 可以使用上面的正式版迁移命令。在没有 Bash 的系统上，也可用下列命令下载同一版本的安装器，适用于 systemd 和 OpenRC。

```sh
dun version
tag=v1.1.7-helper.1
curl -fsSLo install.sh "https://github.com/zerys/dun-helper/releases/download/$tag/install.sh" &&
  sh install.sh --migrate "$tag"
```

迁移工具核对上游官方 Linux 二进制的架构和摘要，比较现有 sing-box 配置与按原版状态生成的配置，并检查服务和节点监听。若原版 `1.1.7` 已安装 SS，沿用原有端口、加密方式和共享密码，检查 TCP 与 UDP 监听。**原版用户无需按 helper.5 流程清理 SS。** 如校验失败，请保留原安装和配置，检查报错。迁移后用 `dun version`、`dun upgrade verify-data` 和 `dun upgrade list` 检查版本、数据和备份，核对两个服务及原有节点和订阅。要验证原版回滚，请在新增用户或更改配置前进行。[原版回滚条件](#失败与回滚)

## 候选版与正式版

桥接版起的自升级器从 `zerys/dun-helper` 获取发行版。`dun upgrade latest` 选择当前架构可用的正式版。有兼容桥接版时可作为回退选项。候选版需使用 `dun upgrade install VERSION` 明确指定标签。GitHub **Latest** 为双架构正式版 `v1.1.7-helper.1`。[正式发布页](https://github.com/zerys/dun-helper/releases/tag/v1.1.7-helper.1)

[RC2](https://github.com/zerys/dun-helper/releases/tag/v1.1.7-helper.1-rc.2) 和 [RC1](https://github.com/zerys/dun-helper/releases/tag/v1.1.7-helper.1-rc.1) 已使用上游单密码 SS，可保留现有端口、密码与链接。正式版沿用 RC2 编号，`22` 安装 SS，`23` 管理 NAT 回源，`24` 管理用户。RC1 的 `22` 管理 NAT 回源，`23` 管理用户，`24` 安装 SS。

运行 `v1.1.6-helper.5` 或 `v1.1.6-helper.5-rc.1` 时，请先[核对旧 SS 授权和入站](#ss2022-升级与验证)。`v1.1.6-helper.4` 及其他兼容正式版也可执行下列命令。更早的 amd64 版本中，`v1.1.6-helper.2-rc.1` 支持 systemd 和 OpenRC，桥接版 `.8` 和 `v1.1.6-helper.1-rc.1` 仅支持 systemd。使用 Alpine 的 `v1.1.6-helper.1-rc.1` 需先[引导升级](#alpine-openrc)。

```sh
dun upgrade check
dun upgrade latest
dun version
dun upgrade verify-data
dun upgrade list
```

升级前后分别检查两个服务，使用 systemd 的 `systemctl is-active dun.service dun-sb.service` 或 OpenRC 的 `rc-service dun status` 和 `rc-service dun-sb status`。已启用 NAT 回源时，执行 `dun nat-origin status` 并用原客户端复测。已启用管理 API 时，执行 `dun api status`，再用原 Token 发起一个只读请求。[发行列表](https://github.com/zerys/dun-helper/releases) · [新机安装](../README.md#安装和迁移)

## SS2022 升级与验证

升级到 `v1.1.7-helper.1` 前，按现有版本判断是否需要清理旧授权。仍在使用 [helper.5 正式版](https://github.com/zerys/dun-helper/releases/tag/v1.1.6-helper.5) 时，可查阅[该版的升级和验证指南](https://github.com/zerys/dun-helper/blob/v1.1.6-helper.5/docs/upgrade.md#ss2022-升级与验证)。

| 现有部署 | 升级前的处理 |
| --- | --- |
| `v1.1.7-helper.1-rc.2` 或 `v1.1.7-helper.1-rc.1` | 直接[升级并检查原有服务](#升级并检查原有服务)，无需卸载或重装 SS |
| 从未启用过 helper.5 的 SS2022 | 直接[升级并检查原有服务](#升级并检查原有服务) |
| helper.5 或 helper.5-rc.1 安装过多用户 SS2022 | 先备份，在旧版本撤销所有额外用户的 `ss2022` 授权，卸载旧 SS2022。即使已经卸载，也要检查残留授权 |
| 上游官方 `1.1.7` 已有单密码 SS | 使用[原版迁移入口](#上游原版-117)，保留原 SS 配置 |

### 在 helper.5 备份并移除旧授权

**请确认可以接受旧 SS 链接失效后再操作。** 下列步骤会撤销旧 SS 凭据，后续安装上游 SS 会生成全新的共享密码。若仍需每个用户独立使用 SS，或 SS 是唯一入站且无法保留其他可用入站，请停留在 helper.5。以下操作只针对使用过旧 SS 的服务器。

1. 先执行 `dun version`、`dun upgrade verify-data`、`dun user status`，核对默认账号和所有额外账号。确认至少有一个其他可用入站，使用原客户端验证连接。数据检查有误时停止操作。建议在维护窗口进行，暂停其他管理员和 API 的配置写入。
2. **清理前先做私密备份。** 内置升级器在清理后才会创建升级备份。以下示例在 root 终端运行，先检查 `/root` 空间，再复制二进制和配置目录。空间不足时可先通过受保护的 VPS 快照备份。备份包含私钥、用户凭据及订阅地址，仅限 root 访问。

```sh
du -sh /etc/dun /usr/local/bin/dun
df -h /root
```

```sh
(
  set -eu
  umask 077
  backup=$(mktemp -d /root/dun-helper5.XXXXXXXX)
  cp -p /usr/local/bin/dun "$backup/dun"
  cp -a /etc/dun "$backup/etc-dun"
  printf '已备份到 %s\n' "$backup"
)
```

3. 确认备份成功后，逐个核对额外账号，**包括已禁用和已过期的账号**。请用真实用户名替换示例。`set-protocols` 替换整份授权，必须列出要保留的所有其他协议。若有应保留的协议当前未安装，先解决该问题。不要用 `all`，旧版会把已安装的 SS2022 重新加入授权。
   - 若 `alice` 原有 `reality,ws,ss2022`，执行 `dun user set-protocols alice reality,ws`。
   - 若 `bob` 仅有 `ss2022`，执行旧版兼容命令 `dun user set-protocols bob none`，保留账号和有效期。禁用用户仍会保留旧授权与密钥。
   - 跳过没有 `ss2022` 的账号。默认账号 `dun` 受保护，下一步卸载入站时一并移除旧 SS。
4. 再次运行 `dun user status`，确认额外账号已无 `ss2022`。若默认账号仍有该协议，在 **helper.5** 执行 `dun remove ss2022`。已卸载时跳过该命令。执行 `dun user status` 和 `dun upgrade verify-data`，检查其他用户的协议、到期时间和启用状态，复测保留的入站。变更入站认证或卸载协议时 sing-box 会重启，现有连接可能短暂中断。

旧版自身的 `verify-data` 只检查旧版能否读取数据。升级器还会在替换前调用目标二进制的 `upgrade verify-data`。新版检测到旧的 `state.json` 中存在 `ss2022`，或 `users.json` 仍含旧授权、`ss2022_key` 时，会拒绝升级并保留现有安装。若提示目标版本无法读取数据，请回到旧版检查授权和入站，保留备份，切勿直接改写 JSON 或强行覆盖二进制。

### 升级并检查原有服务

在 root 终端运行以下命令。`dun upgrade latest` 只选择正式版。如需固定本次版本，可将最后一行换为 `dun upgrade install v1.1.7-helper.1`。

```sh
dun version
dun upgrade verify-data
dun user status
dun upgrade latest
```

安装本版后，`dun version` 应显示 `dun-helper 1.1.7-helper.1`，数据检查应输出 `dun upgrade data OK`。记下本次升级生成的原版本备份 ID。

```sh
dun version
dun upgrade verify-data
dun upgrade list
dun user status
```

systemd 使用 `systemctl is-active dun.service dun-sb.service`，OpenRC 分别使用 `rc-service dun status` 和 `rc-service dun-sb status`。已启用 NAT 回源时，执行 `dun nat-origin status` 检查 TLS、规则和 WebSocket 101。已启用管理 API 时，执行 `dun api status` 并用原 Token 发起只读请求。先用原客户端验证其他节点流量和订阅刷新，再按需安装上游 SS。

### 验证 SS2022

上游 SS 默认关闭，`dun install all` 不会安装它。已有 SS 的服务器可直接验证。新装时，选择主菜单 `22` 或执行 `dun install ss`，阅读风险提示后确认。该协议没有 TLS 伪装，节点会显示服务器公网 IP。请确认同一端口可用 TCP 和 UDP，NAT 需要同时转发两种协议。卸载使用 `dun remove ss`。

1. 在可信终端执行 `dun links` 查看默认账号节点。原版 `1.1.7` 迁入的 SS 可用原客户端验收。由 helper.5 切换后需重新导入新节点或刷新默认订阅，旧的双密钥链接无法使用。
2. 用支持所选加密方式的客户端验证 TCP 和 UDP 真实流量。双栈时核对 IPv4、IPv6 节点及端口。已有 Reality 或 WS 站点时刷新默认订阅。混合协议下 Clash 的自动选择组会排除 SS，纯 SS 时仍可选择 SS 节点。
3. 进入主菜单 `24. 用户管理`，选择 `8. 设置可用协议`，确认列表只展示可授权的多用户协议。检查普通用户的单独链接和独立订阅，确认只含原有授权协议。**任何持有 SS 共享密码的人都能使用此入站。** 请勿分发默认账号的订阅或链接。[用户权限说明](users.md#ss2022-授权)

### 需要回滚时

先运行 `dun upgrade list`，核对目标备份。回滚到 `v1.1.7-helper.1-rc.2` 或 `v1.1.7-helper.1-rc.1` 时可保留单密码 SS。若新版已安装上游 SS，回滚到 helper.5 或更早的定制版前，需先备份并保留至少一个其他可用入站，再用新版的 `dun remove ss` 卸载。保留上游 SS 时，回滚到无法识别它的版本会被阻止。另有上游 `1.1.7` 迁移备份时，也会阻止切换到无法读取该备份的旧定制版。

将 `BACKUP-ID` 替换为本次升级前的定制版备份 ID。回到上游原版时按[原版回滚条件](#失败与回滚)操作。

```sh
dun upgrade rollback BACKUP-ID
dun version
dun upgrade verify-data
```

定制版回滚沿用当前兼容配置及用户数据，**不会恢复升级前主动撤销的 SS2022 授权和旧密钥**。保留清理前的私密备份，避免用过时快照覆盖后续用户变更。回滚后再次检查两个服务和原客户端流量。

## 双架构候选版试用与验收

以下历史记录保留 `v1.1.6-helper.3-rc.1` 的双架构验收命令。新机安装和日常升级使用上文的正式版入口。安装器和升级器自动选择本机二进制。`x86_64` 对应 `dun-linux-amd64`，`aarch64` 对应 `dun-linux-arm64`。同一个发布版本共用 `SHA256SUMS`、`DUN-COMPAT.json` 和 `install.sh`。复验该历史候选版时，在 root 交互式终端明确指定候选版本。ARM64 可直接试用候选版。[历史发布页](https://github.com/zerys/dun-helper/releases/tag/v1.1.6-helper.3-rc.1)

**ARM64 新机。** 当前系统应显示 `aarch64`。以下命令使用默认 Shell 下载并安装，适用于 Debian 和 Alpine。装好后选择一个现有协议并用客户端检查真实流量，再运行下文的服务和数据检查。

```sh
uname -m
tag=v1.1.6-helper.3-rc.1
curl -fsSLo install.sh "https://github.com/zerys/dun-helper/releases/download/$tag/install.sh" && sh install.sh "$tag"
```

**ARM64 原版迁移。** 适用于官方 `1.1.5` 或 `1.1.6` 的本机 arm64 二进制。安装器会核对原版的架构和上游发布摘要，并保留原版备份。迁移前记录 `dun version`，用原客户端确认原节点和订阅可用，检查对应的两个服务。执行以下历史验收命令后再次确认版本。

```sh
dun version
tag=v1.1.6-helper.3-rc.1
curl -fsSLo install.sh "https://github.com/zerys/dun-helper/releases/download/$tag/install.sh" &&
  sh install.sh --migrate "$tag" && dun version
```

**amd64 回归升级。** 在已有正式版 `v1.1.6-helper.2` 的试用服务器上运行以下命令，检查实际代理流量、订阅、已启用的 NAT 回源及管理 API。

```sh
dun upgrade install v1.1.6-helper.3-rc.1
```

**安装和迁移后检查。** `dun version` 应显示 `dun-helper 1.1.6-helper.3-rc.1`。systemd 下两个服务应为 `active`，OpenRC 下应为 `started`。迁移后复测原节点实际流量与原订阅。

```sh
# 使用 systemd 的服务器
systemctl is-active dun.service dun-sb.service
# 使用 OpenRC 的服务器
rc-service dun status
rc-service dun-sb status
```

确认正在运行候选版后再执行数据检查。原版迁移后 `dun user status` 应识别受保护的默认账号，`dun upgrade list` 应列出原版备份。

```sh
dun upgrade verify-data
dun user status
dun upgrade list
```

**ARM64 原版回滚。** 在增加增强版配置前，将 `BACKUP-ID` 替换为 `dun upgrade list` 显示的原版备份 ID。回滚后核对版本与迁移前一致，重新检查服务，用原客户端传输实际流量并刷新原订阅。[回滚条件](#失败与回滚)

```sh
dun upgrade rollback BACKUP-ID && dun version
```

## 性能优化候选版验收

以下命令保留 `v1.1.6-helper.4-rc.1` 的历史验收步骤。已经运行这个候选版的系统使用上文的 `dun upgrade latest` 进入正式版。复验历史候选版时，在 root 终端先记录当前版本和用户状态，然后明确指定候选标签。安装器和升级器按本机架构选择二进制，校验下载、备份二进制及核对现有数据。NAT 回源可保持原状态。[候选发布页](https://github.com/zerys/dun-helper/releases/tag/v1.1.6-helper.4-rc.1)

```sh
dun version
dun upgrade verify-data
dun user status
dun upgrade install v1.1.6-helper.4-rc.1
dun version
dun upgrade verify-data
dun user status
dun api status
dun upgrade list
```

systemd 用 `systemctl is-active dun.service dun-sb.service`，OpenRC 分别用 `rc-service dun status` 和 `rc-service dun-sb status`。已启用 NAT 回源时，执行 `dun nat-origin status`。用现有客户端传输实际流量并刷新默认及受管用户订阅。已开启远程管理时，用原有 Token 试一次只读 `status` 请求。

需要试回滚时，先从 `dun upgrade list` 选出这次升级前的备份 ID，在修改用户、API 或其他配置之前执行。回滚会核对备份后数据是否有变化。

```sh
dun upgrade rollback BACKUP-ID
dun version
dun upgrade verify-data
```

若要测禁用、到期、续期、协议授权和 API 停用，完成回滚验证并再次升级后，在测试机或使用临时用户验证。启用中的独立 HTTPS API 停用后，原管理端口应停止监听，原节点流量和订阅应继续工作。[用户和 API 命令](users.md) · [性能报告](../perf/optimization-report.md)

## 性能优化生产验收

两台 amd64 生产 VPS 已通过 `v1.1.6-helper.4-rc.1` 的实际部署验收。

| 环境与升级路径 | 已验证 |
| --- | --- |
| Netcup Debian 13.8，953 MiB RAM。从 `helper.2` 经 `helper.3` 升到候选版 | 回滚至 `helper.3` 并重新升级候选版均成功。用户创建、禁用、删除和独立订阅通过，原有节点、订阅、配置、服务和数据均正常 |
| Podman NAT Debian 13.7，128 MiB RAM、128 MiB Swap、1 GiB 磁盘。从 `helper.2` 直升候选版 | NAT 配置完整，TLS、Cloudflare 规则和 WebSocket 101 通过。默认用户 Reality 和 CF WS 实际流量，原独立用户的节点与订阅以及数据完整性均通过。验收期间未观察到不必要的 sing-box 重启或新增服务错误日志 |

生产验收跳过了订阅缓存专项自动化，独立 HTTPS API 的生产专项及本版 ARM64 真机验收仍待完成。对应的本地测试和 CI 已通过，详见验证记录。[性能报告及验证范围](../perf/optimization-report.md) · [候选版发行记录](https://github.com/zerys/dun-helper/releases/tag/v1.1.6-helper.4-rc.1)

## 候选版验收

`v1.1.6-helper.2-rc.1` 已在生产 Podman NAT 和 Netcup Debian 两台 VPS 上通过验收。两台服务器的原客户端均能通过原节点传输实际流量并刷新原订阅。后续可用下表复查，分享结果时隐藏凭据、订阅 URL 和私钥。

| 路径 | 通过条件 |
| --- | --- |
| 生产 Debian/NAT 定制版升级 | 两个服务为 `active`，现有 NAT 回源通过检查。用原节点传输实际流量并刷新原订阅。已启用管理 API 时，用原 Token 完成只读请求 |
| 生产 Netcup 原版 `1.1.6` 迁移 | 两个服务为 `active`，默认账号保留。用原节点传输实际流量并刷新原订阅 |
| Alpine OpenRC | CI 的隔离环境运行 OpenRC 实际服务，覆盖原版迁移、升级、回滚及本地 HTTPS / WebSocket。Alpine 公网 Cloudflare NAT 回源仍需在部署环境验证 |

## 检查与安装

以 root 身份运行 `dun`，选择 `19`，也可直接运行 `dun upgrade` 进入同一个菜单。新版优先读取正式发行版。准备试用候选版时，通过 `install VERSION` 明确指定标签。

| 命令 | 操作 |
| --- | --- |
| `dun upgrade check` | 查看已安装版本及可用正式版 |
| `dun upgrade latest` | 确认后更新到最新正式版 |
| `dun upgrade install VERSION` | 确认后安装指定发布标签，将 `VERSION` 换成实际标签 |
| `dun upgrade list` | 查看本地可用的回滚备份 |
| `dun upgrade rollback [BACKUP-ID]` | 确认后回滚到最近或指定的本地备份 |
| `dun upgrade help` | 查看帮助 |

检查更新只查询版本。安装和回滚均需在终端确认。远程 HTTPS 用户管理 API 没有升级入口。`dun update` 和主菜单 `14` 继续用于更新 sing-box。

## 检查、备份与数据兼容

升级前检查系统架构和可用磁盘空间，从同一发布版本下载本机架构的预编译二进制、`SHA256SUMS` 和 `DUN-COMPAT.json`。检查文件摘要、二进制架构与兼容性后，dun 备份当前二进制及本地配置，原子替换二进制，然后通过 systemd 或 OpenRC 重启 dun 服务。升级后核对主进程已载入新二进制、两个服务仍在运行，且新二进制可读取已有用户及回源配置。启用独立 HTTPS 管理 API 时，也会验证本地 HTTPS 接入。已启用 NAT 回源时，会核验本地 TLS 和公网 WebSocket 握手。由 dun 管理的回源另外核对 Cloudflare Full (strict) 和认证请求头。已有用户、节点、订阅、有效期、管理凭据、证书及 Cloudflare 规则继续使用。

自升级只安装声明支持当前数据格式的定制版。遇到不兼容的格式时会停止，历史版本没有兼容性声明时也不会自动安装。需要转换数据格式的版本须先按对应发行说明处理。

本地备份保存在 `/etc/dun/upgrade-backups`，包含原二进制及配置快照，包括存在的用户库、管理 API 配置及 NAT 文件。备份中可能含有节点凭据和私钥，应仅由 root 访问。正常情况下最多保留两份成功备份，操作期间会暂时保留本次回滚所需的额外备份。

## 失败与回滚

SS2022 跨版本变更须按[专门的回滚说明](#需要回滚时)核对。上游单密码 SS 使用 `ss`，helper.5 多用户 SS2022 使用 `ss2022`。不要直接用不识别当前配置的旧二进制覆盖现有安装。

升级后的检查失败时，dun 会核对数据是否变化，再尝试恢复刚备份的二进制并重启 dun 服务。如果更新被中断，可在核对提示后用 `dun upgrade rollback` 恢复。遇到配置差异或回滚失败时，保留受保护的备份，用 `systemctl status dun.service` 或 `rc-service dun status` 检查服务状态，查看日志并查明差异。分享日志时移除凭据、节点路径和订阅链接。

手工发起回滚时，可先用 `dun upgrade list` 查找备份 ID。定制版回滚保留当前用户和配置，避免用历史快照覆盖后续修改，也避免让已撤销的凭据重新生效。若备份的二进制不支持当前数据，回滚会被拒绝。存在独立 HTTPS 配置时，`podman.7` 会阻止回退至 `podman.6` 或更早版本。回退至 `podman.4` 或更早版本前还需按用户指南处理新增用户和远程 API。[旧版回滚要求](users.md#升级与回滚)

从 `.7` 升到桥接版 `.8` 后，如尚未安装 helper 系列且有可用的 `.7` 备份，可从菜单或命令行回滚。如果当前运行 helper 版本，或保留的升级备份中已有 helper 版本，手工回滚须选择 `.8` 或更新版本。`.7` 和更早版本的更新器无法读取含有 helper 版本标签的升级备份记录。

通过迁移入口保存的上游原版备份也可回滚。回滚要求现有配置与迁移快照一致，且未创建增强版用户、API 或 NAT 文件。保留原版迁移备份期间，回滚目标也必须能读取该备份格式。Netcup 测试机可在改动配置前完成回滚验证。将 `BACKUP-ID` 换成 `dun upgrade list` 显示的原版备份 ID，回滚后复测原客户端的节点及订阅。[管理数据与更早版本的兼容要求](users.md#升级与回滚)

```sh
dun upgrade list
dun upgrade rollback BACKUP-ID
dun version
systemctl is-active dun.service dun-sb.service
```

## Alpine OpenRC

在 Alpine 的 root 终端运行安装器。安装器需要 `curl` 和系统信任库，精简系统可用 `apk add --no-cache curl ca-certificates` 补齐。amd64 和 arm64 均可用下列 **Latest** 入口。复验历史候选版时明确指定标签。[历史性能优化候选版](#性能优化候选版验收)

```sh
curl -fsSLo install.sh https://github.com/zerys/dun-helper/releases/latest/download/install.sh
```

新机执行下列命令。进入菜单后，配置一个节点再检查两个服务。

```sh
sh install.sh
```

已运行官方原版 `1.1.5`、`1.1.6` 或 `1.1.7` 时，先确认服务及原客户端连接正常，再执行迁移。迁移后核对原有节点、订阅和默认账号。原版 `1.1.7` 已安装 SS 时请[复测 TCP 和 UDP](#验证-ss2022)。

```sh
dun version
rc-service dun status
rc-service dun-sb status
sh install.sh --migrate
dun version
dun upgrade verify-data
dun user status
dun upgrade list
```

已安装 `v1.1.6-helper.1-rc.1` 的 Alpine 需要用经过校验的新版启动升级流程。新版会再次校验待安装资产、为现有版本备份并在确认后原子替换。下例保留当时使用的 `v1.1.6-helper.2` 引导步骤，完成后可使用 `dun upgrade latest` 安装当前正式版。

```sh
(
  set -eu
  umask 077
  tag=v1.1.6-helper.2
  release="https://github.com/zerys/dun-helper/releases/download/$tag"
  download_dir=$(mktemp -d /usr/local/bin/.dun-helper-bootstrap.XXXXXXXX)
  trap 'rm -f -- "$download_dir/dun-linux-amd64" "$download_dir/SHA256SUMS" "$download_dir/DUN-COMPAT.json"; rmdir -- "$download_dir"' EXIT
  cd "$download_dir"
  for asset in dun-linux-amd64 SHA256SUMS DUN-COMPAT.json; do
    curl -fsSLo "$asset" "$release/$asset"
  done
  for asset in dun-linux-amd64 DUN-COMPAT.json; do
    expected=$(awk -v file="$asset" '$2 == file { print $1 }' SHA256SUMS)
    actual=$(sha256sum "$asset")
    test "$expected" = "${actual%% *}"
  done
  chmod 0755 ./dun-linux-amd64
  test "$(./dun-linux-amd64 version)" = "dun-helper ${tag#v}"
  test "$(./dun-linux-amd64 upgrade manifest)" = "$(cat DUN-COMPAT.json)"
  ./dun-linux-amd64 upgrade install "$tag"
)
```

OpenRC 使用 `dun` 和 `dun-sb` 服务。可用以下命令检查运行状态与开机自启。升级只重启 `dun`，备份沿用 `/etc/dun/upgrade-backups` 并包含现有的服务脚本和 `/etc/conf.d/` 中对应的服务配置。

```sh
dun version
rc-service dun status
rc-service dun-sb status
rc-update show default
dun upgrade verify-data
```

验收迁移回滚时，在增加增强版配置前，从 `dun upgrade list` 选出原版备份 ID，执行 `dun upgrade rollback BACKUP-ID`，再检查版本、两个服务及原客户端。已运行增强版的服务器按[版本说明](#候选版与正式版)使用内置升级器。

用户管理、有效期、订阅和 HTTPS API 在两种服务管理器下使用相同命令。NAT 自动配置使用 `/etc/conf.d/dun` 读取受保护的回源环境文件。已有自定义 OpenRC 配置时，自动配置会停止并提示。已启用 NAT 的测试机在升级后运行 `dun nat-origin status`，并用原客户端复测 WebSocket 节点。[NAT 自动配置](podman-nat.md#自动配置)

## 上游同步

`Prepare an upstream release integration` 工作流每天检查 byJoey/dun 的正式 Release，也可在 `helper` 分支通过 Actions 手动运行。它只快进 `main`，并为尚未合入 `helper` 的上游版本创建或复用 `sync/upstream-vX.Y.Z` PR。发现冲突时需要维护者在 PR 分支解决。可合并候选会执行 Debian 和 Alpine 检查、Go 竞态及依赖漏洞检查，并将结果写入 PR 对应的提交状态。

使用仓库的 Actions Token 自动创建 PR 需要在 **Settings → Actions → General → Workflow permissions** 启用 **Allow GitHub Actions to create and approve pull requests**。分支规则还需允许该工作流向 `main` 快进及创建 `sync/upstream-*` 分支。维护者审核 PR 后，选用 **Create a merge commit** 手动合并，以保留上游提交历史，再删除已合入的临时同步分支。候选版标签及正式发布由维护者按验收结果单独决定。

项目在 `v1.1.7-helper.1` 发布后继续稳定维护。上游同步仍按上述流程准备集成 PR。
