# dun

基于 [byJoey/dun](https://github.com/byJoey/dun) 的个人复刻与自用维护仓库（`qixinzhao1/dun`）。

`dun` 是一个 Go 编写的单文件节点管理工具，底层由官方 `sing-box` 驱动，后台服务自带伪装站、本地订阅生成与证书自动续期。一条命令即可部署 **Reality（偷自己）**、**AnyTLS**、**Cloudflare VLESS + WS**，并可按需加装 **Hysteria2**。

## 环境要求

- 一台具备 `root` 权限的 Linux VPS（支持 `amd64` / `arm64`，需使用 `systemd` 或 `OpenRC`）
- 一个已接入 Cloudflare 的域名
- Cloudflare **Global API Key**（在 Cloudflare 控制台右上角头像 →「我的个人资料」→「API 令牌」→「Global API Key」中查看）

## 快速开始

在 VPS 上以 `root` 身份执行：

```bash
bash <(curl -fsSL https://github.com/qixinzhao1/dun/releases/latest/download/install.sh)
```

> 首次使用本仓库安装前，需先在 `qixinzhao1/dun` 推送一个 `v*` 标签（例如 `v1.0.0`）触发 GitHub Actions 发布 Release；也可以直接在本地编译后上传到 VPS 运行，见下方「自行编译与发布」。

进入交互菜单后选择 `4` 可一次安装 Reality、AnyTLS 和 CF WS。按提示输入 Cloudflare 邮箱、Global API Key 并选择域名，其余选项直接回车使用默认值即可。安装完成后终端会输出订阅链接与节点信息。

后续管理直接运行：

```bash
dun
```

## 常用命令

除交互菜单外，也支持命令行直接操作：

```bash
dun install <reality|anytls|ws|all|hy2>  # 安装指定协议或一次安装三协议
dun remove  <reality|anytls|ws|hy2>      # 卸载指定协议（同步清理解析与 CF 规则）
dun links                                # 查看订阅地址、节点链接和二维码
dun mihomo                               # 输出 mihomo / Clash 配置
dun cfip                                 # 立即刷新 Cloudflare 优选 IP
dun restart | stop | start               # 管理服务运行状态
dun log                                  # 查看运行日志
dun update                               # 更新 sing-box 内核
dun upgrade                              # 更新 dun 本体
dun renew                                # 手动续期证书
dun bbr                                  # 开启 BBR
dun syncip                               # VPS 更换 IP 后同步 DNS 解析
dun rehost                               # 更换节点域名并重新签发证书
dun relay [list|add-json|remove|deny-direct]  # 管理中转出口与拒绝直出
dun hy2-opts [--up N --down N --obfs on|off]  # 调整 Hysteria2 带宽与混淆
dun traffic [status|set|reset|off]       # 管理每月出站/双向流量限额
dun uninstall                            # 全部卸载并清理配置
```

## 订阅与分流

安装完成后会本地生成两个订阅地址（不经过第三方订阅转换服务），包含所有已安装协议的节点：

- `…/sub`：适用于 v2rayN、Shadowrocket、NekoBox 等客户端
- `…/clash`：适用于 Clash Verge Rev、FlClash 等 mihomo 内核客户端，自带「自动选择」分组

### Cloudflare 优选地址

启用 CF WS 后，订阅默认走 CF WS 域名，即使 VPS 直连 IP 受限也能更新订阅。订阅中除原始节点外，还会自动附加：

- wetest 三网优选 IP（每 3 小时自动刷新）
- 内置优选域名（刷新时逐个校验，自动剔除失效记录）
- 自定义优选地址（在菜单「优选地址和订阅」中添加，格式为 `地址[:端口][#备注]`）

订阅链接带随机 token，如怀疑泄露可在菜单中一键重置。

### 分流与防 DNS 泄露

`/clash` 订阅内置分流规则（基于 MetaCubeX 的 geosite / geoip，从 jsDelivr 每日自动更新）：

| 分组 | 默认策略 | 说明 |
| --- | --- | --- |
| 广告拦截 | 拦截 | 常见广告与跟踪域名 |
| AI | 走代理 | ChatGPT、Claude、Gemini 等 |
| Telegram / YouTube / 流媒体 / 谷歌 | 走代理 | 对应服务域名与 IP |
| 微软 / 苹果 | 直连 | 兼顾系统与软件更新速度 |
| 国内网站和 IP | 直连 | 国内直连流量 |
| 漏网之鱼 | 走代理 | 未命中以上规则的流量 |

订阅默认配置了国外 DoH 并让 DNS 查询跟随分流规则，国内 DNS 仅用于国内域名与直连流量，避免常见 DNS 泄露。使用 `/sub` 的客户端建议直接开启客户端自带的「绕过大陆」类分流。

服务端默认拦截 BT 下载流量以及通过节点访问内网地址的请求。

## 协议与抗探测设计

- **Reality（偷自己）**：复用自有域名的真实证书与伪装站，Vision 流控 + Chrome 指纹，适合日常主力直连
- **AnyTLS**：直连备用协议，每台机器独立随机生成填充方案（重置密码时同步更换），避免统一默认包长特征
- **CF WS**：走 Cloudflare 中转保底，路径随机；回源端口仅响应 Cloudflare IP，直连探测无回应
- **Hysteria2**：菜单第 `5` 项单独安装，走 UDP，适合高丢包或晚高峰拥堵线路；默认启用 gecko 混淆与随机端口跳跃，无密码探测不回应（需 mihomo 1.19.34+ 或 sing-box 1.14+，并记得在云厂商安全组放行 UDP）
- **通配符证书**：签发 `*.<随机>.<你的域名>`，证书透明度日志不直接暴露实际节点域名；需要更换时执行 `dun rehost`
- **伪装站**：直接访问节点域名返回随机生成的登录页，支持在菜单中切换样式或改为 HTTP 层反代其他站点（TLS 仍使用自有域名真证书）

## 交互菜单一览

| 序号 | 功能 |
| --- | --- |
| 1-4 | 单独安装 Reality / AnyTLS / CF WS，或三协议一起安装 |
| 5 | 单独安装 Hysteria2 |
| 6 / 7 | 查看订阅、节点链接、二维码，以及 mihomo 配置 |
| 8 | 优选地址与订阅管理（刷新、查看、增删自选、开关来源、重置订阅地址） |
| 9 | 伪装站设置（登录页、切换样式、反代网站） |
| 10 / 11 | 修改端口、重置密码与 UUID |
| 12 | 卸载单个协议并清理对应的解析与 CF 规则 |
| 13 | 重启、停止、查看日志 |
| 14 / 19 | 更新 sing-box、更新 dun |
| 15 | 开启 BBR |
| 16 | IP 变更后同步解析 |
| 17 | 更换节点域名与证书 |
| 18 | 更换 Cloudflare 账号 |
| 20 | 全部卸载 |
| 21 | 中转出口与 Hysteria2 带宽/混淆设置 |
| 22 | 每月流量限额管理 |

## 常见问题

**1. 协议怎么选？**

日常直连优先 Reality，AnyTLS 作为直连备用，CF WS 用于 IP 受限时的兜底；线路丢包严重时加装 Hysteria2。导入订阅后可直接在客户端切换。

**2. Cloudflare Global API Key 的使用范围与安全性**

Key 保存在 VPS 的 `/etc/dun/cf.json`（仅 root 可读），用于自动配置解析、规则及证书续期，执行 `dun uninstall` 时会一并删除。由于 Global API Key 权限覆盖整个 Cloudflare 账号，如果介意，建议使用独立 Cloudflare 账号托管节点域名。

**3. 会修改 Cloudflare 域名的哪些配置？**

仅添加：
- 两条 DNS 解析（一条灰云给 Reality / AnyTLS / Hysteria2，一条橙云给 CF WS）
- 针对 CF WS 子域名的一条 Origin Rule（指定回源端口）
- 针对 CF WS 子域名的一条 Configuration Rule（单独将该子域名 SSL 设为 Flexible 并降低安全级别）

不会改动整个域名的全局 SSL 模式或已有规则；若目标子域名已有记录，覆盖前会询问并备份，卸载时还原。

**4. 443 端口已被占用怎么办？**

安装时会提示更换其他端口。`dun` 的伪装站默认只监听 `127.0.0.1`，仅在 80 端口空闲时才用于跳转，不影响宿主机已有站点。

**5. 安装后连不上怎么排查？**

1. 检查云厂商安全组 / 防火墙是否放行对应 TCP/UDP 端口（`dun` 只处理本机防火墙）
2. CF WS 新建解析通常需要 1–2 分钟生效
3. 确认客户端内核版本满足 AnyTLS / Hysteria2（gecko）要求
4. 运行 `dun log` 查看详细报错，必要时在本仓库提交 Issue 记录排查信息

**6. 证书续期、NAT 机器与 IP 变更**

- **证书续期**：后台每 12 小时自动检查，剩余不足 30 天自动续期并生效，也可手动执行 `dun renew`
- **NAT 机器**：检测到 NAT 环境时会提示填写外部映射端口；内外端口一致直接回车即可
- **IP 变更**：执行 `dun syncip` 同步解析后，在客户端刷新订阅即可

## 自行编译与发布

本地交叉编译 Linux `amd64` 二进制：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=dev" -o dun .
```

推送 `v*` 标签到本仓库后，GitHub Actions（`.github/workflows/release.yml`）会自动运行测试、编译 `amd64` / `arm64` 二进制、附带 `install.sh` 与 `sha256sums.txt` 并发布 Release：

```bash
git tag v1.0.0
git push origin v1.0.0
```

## 致谢

原项目来自 [byJoey/dun](https://github.com/byJoey/dun)。
