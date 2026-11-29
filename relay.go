package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var reRelayTag = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// add-json 的输入：Relay 字段 + 可选的 cert_pem（落地服务器的证书，固定校验用）
type relayIn struct {
	Relay
	CertPEM string `json:"cert_pem,omitempty"`
}

func relayCertPath(tag string) string { return relayCertDir + "/" + tag + ".crt" }

func findRelay(st *State, tag string) int {
	for i, r := range st.Relays {
		if r.Tag == tag {
			return i
		}
	}
	return -1
}

func relayList(st *State) {
	d := "关（没匹配到中转账号的流量会从本机直出）"
	if st.DenyDirect {
		d = "开（只有中转账号能用，其余一律拒绝）"
	}
	fmt.Printf("拒绝直出：%s\n", d)
	if len(st.Relays) == 0 {
		fmt.Println("还没有中转出口")
		return
	}
	for _, r := range st.Relays {
		lb := r.Label
		if lb == "" {
			lb = r.Tag
		}
		fmt.Printf("  %-8s %-6s %-8s → %s:%d\n", r.Tag, lb, r.Type, r.Server, r.Port)
	}
}

func relayAdd(st *State, raw []byte) {
	var in relayIn
	if err := json.Unmarshal(raw, &in); err != nil {
		die("JSON 解析失败: %v", err)
	}
	r := in.Relay
	r.Tag = strings.ToLower(strings.TrimSpace(r.Tag))
	switch {
	case !reRelayTag.MatchString(r.Tag):
		die("tag 只能用小写字母、数字和中划线")
	case r.Type != "vless" && r.Type != "anytls":
		die("type 只能是 vless 或 anytls")
	case r.Server == "" || r.Port < 1 || r.Port > 65535 || r.SNI == "":
		die("server、port、sni 必填")
	case r.Type == "vless" && (r.UUID == "" || r.PublicKey == "" || r.ShortID == ""):
		die("vless（Reality）出口需要 uuid、public_key、short_id")
	case r.Type == "anytls" && r.Password == "":
		die("anytls 出口需要 password")
	}
	if i := findRelay(st, r.Tag); i >= 0 {
		r.InUUID, r.InPassword = st.Relays[i].InUUID, st.Relays[i].InPassword
	}
	if r.InUUID == "" {
		r.InUUID = newUUID()
	}
	if r.InPassword == "" {
		r.InPassword = randHex(16)
	}
	if in.CertPEM != "" {
		os.MkdirAll(relayCertDir, 0700)
		if err := os.WriteFile(relayCertPath(r.Tag), []byte(in.CertPEM), 0600); err != nil {
			die("写证书失败: %v", err)
		}
		r.CertPath = relayCertPath(r.Tag)
	}
	if i := findRelay(st, r.Tag); i >= 0 {
		st.Relays[i] = r
	} else {
		st.Relays = append(st.Relays, r)
	}
	applyAll(st)
	ok("中转出口 %s 已保存（%s:%d）", r.Tag, r.Server, r.Port)
}

func relayRemove(st *State, tag string) {
	i := findRelay(st, tag)
	if i < 0 {
		warn("没有叫 %s 的中转出口", tag)
		return
	}
	st.Relays = append(st.Relays[:i], st.Relays[i+1:]...)
	os.Remove(relayCertPath(tag))
	applyAll(st)
	ok("中转出口 %s 已删除", tag)
}

func relayCmd(st *State, args []string) {
	switch args[0] {
	case "", "list":
		relayList(st)
	case "add-json":
		var b []byte
		var err error
		if args[1] == "" || args[1] == "-" {
			b, err = io.ReadAll(os.Stdin)
		} else {
			b, err = os.ReadFile(args[1])
		}
		if err != nil {
			die("读不到 JSON: %v", err)
		}
		relayAdd(st, b)
	case "remove":
		if args[1] == "" {
			die("用法：dun relay remove <tag>")
		}
		relayRemove(st, args[1])
	case "deny-direct":
		switch args[1] {
		case "on":
			st.DenyDirect = true
		case "off":
			st.DenyDirect = false
		default:
			die("用法：dun relay deny-direct <on|off>")
		}
		applyAll(st)
		ok("拒绝直出：%s", args[1])
	default:
		die("用法：dun relay [list|add-json <文件|->|remove <tag>|deny-direct <on|off>]")
	}
}

func hy2OptsShow(h *Hy2) {
	ob := "开（gecko）"
	if h.NoObfs {
		ob = "关"
	}
	fmt.Printf("混淆 %s   服务端 up %d / down %d Mbps   忽略客户端带宽 %v   订阅里客户端 up %d / down %d Mbps\n",
		ob, h.UpMbps, h.DownMbps, h.IgnoreClientBW, h.ClientUpMbps, h.ClientDownMbps)
}

// dun hy2-opts [--up N] [--down N] [--client-up N] [--client-down N] [--ignore-client-bw on|off] [--obfs on|off]
func hy2OptsCmd(st *State, args []string) {
	h := st.Hy2
	if h == nil {
		die("Hysteria2 还没装")
	}
	changed := false
	for i := 0; i+1 < len(args) && args[i] != ""; i += 2 {
		v := args[i+1]
		if v == "" {
			die("缺少参数值: %s", args[i])
		}
		n, nerr := strconv.Atoi(v)
		switch args[i] {
		case "--up", "--down", "--client-up", "--client-down":
			if nerr != nil || n < 0 {
				die("%s 要是非负整数（Mbps），0 表示不设置", args[i])
			}
			switch args[i] {
			case "--up":
				h.UpMbps = n
			case "--down":
				h.DownMbps = n
			case "--client-up":
				h.ClientUpMbps = n
			case "--client-down":
				h.ClientDownMbps = n
			}
		case "--ignore-client-bw":
			if v != "on" && v != "off" {
				die("--ignore-client-bw 只能是 on 或 off")
			}
			h.IgnoreClientBW = v == "on"
		case "--obfs":
			if v != "on" && v != "off" {
				die("--obfs 只能是 on 或 off")
			}
			h.NoObfs = v == "off"
		default:
			die("不认识的参数 %s", args[i])
		}
		changed = true
	}
	if changed {
		applyAll(st)
		ok("Hysteria2 参数已更新，订阅会自动更新，单独导入的链接要重新导入")
	}
	hy2OptsShow(h)
}

func relayMenu(st *State) {
	for {
		relayList(st)
		i := choose([]string{"添加/更新中转出口（粘贴 JSON 文件路径）", "删除中转出口", "切换拒绝直出", "Hysteria2 混淆与带宽"}, 1)
		switch i {
		case 0:
			p := ask("JSON 文件路径", "")
			b, err := os.ReadFile(p)
			if err != nil {
				warn("读不到 %s: %v", p, err)
				continue
			}
			relayAdd(st, b)
		case 1:
			relayRemove(st, ask("要删除的 tag", ""))
		case 2:
			st.DenyDirect = !st.DenyDirect
			applyAll(st)
			ok("拒绝直出：%v", st.DenyDirect)
		case 3:
			if st.Hy2 == nil {
				warn("Hysteria2 还没装")
				continue
			}
			hy2OptsShow(st.Hy2)
			st.Hy2.UpMbps = askInt("服务端 up（Mbps，0 不设置）", st.Hy2.UpMbps, 0, 100000)
			st.Hy2.DownMbps = askInt("服务端 down（Mbps，0 不设置）", st.Hy2.DownMbps, 0, 100000)
			st.Hy2.ClientUpMbps = askInt("订阅里客户端 up（Mbps，0 不写）", st.Hy2.ClientUpMbps, 0, 100000)
			st.Hy2.ClientDownMbps = askInt("订阅里客户端 down（Mbps，0 不写）", st.Hy2.ClientDownMbps, 0, 100000)
			st.Hy2.NoObfs = !confirm("启用 gecko 混淆？", !st.Hy2.NoObfs)
			applyAll(st)
		default:
			return
		}
	}
}
