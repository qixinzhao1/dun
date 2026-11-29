package main

import (
	"strings"
	"testing"
	"time"
)

func testState() *State {
	return &State{
		IP4:     "203.0.113.9",
		TLS:     &TLSHost{Host: "node.example.com"},
		Reality: &Reality{Port: 443, PubPort: 443, Fallback: 32100, UUID: "u-default", PrivateKey: "priv", PublicKey: "pub", ShortID: "abcd"},
		AnyTLS:  &AnyTLS{Port: 28443, PubPort: 28443, Password: "p-default"},
		Hy2: &Hy2{Port: 28443, PubPort: 28443, Password: "h-default", Obfs: "obfs-pass", MinPkt: 500, MaxPkt: 1100,
			CMinPkt: 400, CMaxPkt: 1000, HopSec: 20,
			UpMbps: 300, DownMbps: 300, ClientUpMbps: 50, ClientDownMbps: 300},
	}
}

func relayState() *State {
	st := testState()
	st.DenyDirect = true
	st.Relays = []Relay{
		{Tag: "tw", Label: "台湾", Type: "anytls", Server: "141.11.86.162", Port: 40008, Password: "tw-pass",
			SNI: "tw-any.example.com", CertPath: "/etc/dun/relay-certs/tw.crt", InUUID: "in-uuid-tw", InPassword: "in-pass-tw"},
		{Tag: "us", Label: "美国", Type: "vless", Server: "38.45.71.219", Port: 39576, UUID: "us-uuid",
			SNI: "us.example.com", PublicKey: "us-pub", ShortID: "us-sid", InUUID: "in-uuid-us", InPassword: "in-pass-us"},
	}
	return st
}

func inboundByTag(cfg map[string]any, tag string) map[string]any {
	for _, x := range cfg["inbounds"].([]any) {
		m := x.(map[string]any)
		if m["tag"] == tag {
			return m
		}
	}
	return nil
}

// 没配中转时，行为必须和 v1.0.0 一致：有 direct 出站、默认用户、没有带宽字段
func TestSbConfigLegacy(t *testing.T) {
	st := testState()
	st.Hy2.UpMbps, st.Hy2.DownMbps = 0, 0
	cfg, n := sbConfig(st)
	if n != 3 {
		t.Fatalf("入站数 %d", n)
	}
	outs := cfg["outbounds"].([]any)
	if len(outs) != 1 || outs[0].(map[string]any)["tag"] != "direct" {
		t.Fatalf("出站不对: %v", outs)
	}
	hy := inboundByTag(cfg, "hy2")
	if _, has := hy["up_mbps"]; has {
		t.Fatal("没设带宽不该有 up_mbps")
	}
	if _, has := hy["obfs"]; !has {
		t.Fatal("默认应带 gecko 混淆")
	}
	us := inboundByTag(cfg, "reality")["users"].([]any)
	if len(us) != 1 || us[0].(map[string]any)["name"] != "dun" {
		t.Fatalf("用户不对: %v", us)
	}
	if rs := cfg["route"].(map[string]any)["rules"].([]any); len(rs) != 3 {
		t.Fatalf("规则数 %d", len(rs))
	}
}

func TestSbConfigRelayDenyDirect(t *testing.T) {
	st := relayState()
	cfg, _ := sbConfig(st)
	for _, tag := range []string{"reality", "anytls", "hy2"} {
		us := inboundByTag(cfg, tag)["users"].([]any)
		if len(us) != 2 {
			t.Fatalf("%s 用户数 %d", tag, len(us))
		}
		for _, u := range us {
			if u.(map[string]any)["name"] == "dun" {
				t.Fatalf("%s 不该有默认直出用户", tag)
			}
		}
	}
	for _, o := range cfg["outbounds"].([]any) {
		if o.(map[string]any)["tag"] == "direct" {
			t.Fatal("拒绝直出时不该有 direct 出站")
		}
	}
	rules := cfg["route"].(map[string]any)["rules"].([]any)
	last := rules[len(rules)-1].(map[string]any)
	if last["action"] != "reject" || len(last) != 1 {
		t.Fatalf("最后一条应是无条件 reject: %v", last)
	}
	var routed int
	for _, r := range rules {
		m := r.(map[string]any)
		if _, ok := m["auth_user"]; ok && m["action"] == "route" {
			routed++
		}
	}
	if routed != 2 {
		t.Fatalf("账号路由规则 %d 条", routed)
	}
	hy := inboundByTag(cfg, "hy2")
	if hy["up_mbps"] != 300 || hy["down_mbps"] != 300 || hy["ignore_client_bandwidth"] != false {
		t.Fatalf("Brutal 参数不对: %v", hy)
	}
	if _, has := hy["obfs"]; !has {
		t.Fatal("应带 gecko")
	}
	st.Hy2.NoObfs = true
	cfg, _ = sbConfig(st)
	if _, has := inboundByTag(cfg, "hy2")["obfs"]; has {
		t.Fatal("NoObfs 时不该带混淆")
	}
}

func TestBuildNodesRelay(t *testing.T) {
	st := relayState()
	ns := buildNodes(st)
	if len(ns) != 6 {
		t.Fatalf("节点数 %d", len(ns))
	}
	var all strings.Builder
	for _, n := range ns {
		all.WriteString(n.clash)
		all.WriteString(n.link + "\n")
	}
	s := all.String()
	for _, want := range []string{"in-uuid-tw", "in-pass-us", `up: "50 Mbps"`, `down: "300 Mbps"`, "obfs: gecko"} {
		if !strings.Contains(s, want) {
			t.Errorf("缺少 %q", want)
		}
	}
	for _, bad := range []string{"u-default", "p-default", "h-default"} {
		if strings.Contains(s, bad) {
			t.Errorf("拒绝直出时不该出现默认凭据 %q", bad)
		}
	}
}

func TestCycleKey(t *testing.T) {
	d := func(y int, m time.Month, day int) time.Time { return time.Date(y, m, day, 12, 0, 0, 0, time.UTC) }
	cases := []struct {
		now time.Time
		day int
		key string
	}{
		{d(2026, 11, 29), 29, "2026-11-29"},
		{d(2026, 12, 28), 29, "2026-11-29"},
		{d(2026, 12, 29), 29, "2026-12-29"},
		{d(2027, 2, 27), 29, "2027-01-29"},
		{d(2027, 2, 28), 29, "2027-02-28"},
		{d(2027, 3, 1), 29, "2027-02-28"},
		{d(2027, 3, 29), 29, "2027-03-29"},
		{d(2028, 2, 28), 29, "2028-01-29"},
		{d(2028, 2, 29), 29, "2028-02-29"},
		{d(2026, 4, 30), 31, "2026-04-30"},
		{d(2026, 5, 1), 31, "2026-04-30"},
	}
	for _, c := range cases {
		if got := cycleKey(c.now, c.day); got != c.key {
			t.Errorf("%s day=%d => %s, want %s", c.now.Format("2006-01-02"), c.day, got, c.key)
		}
	}
	if n := nextReset(d(2026, 11, 29), 29); n.Format("2006-01-02") != "2026-12-29" {
		t.Errorf("nextReset = %v", n)
	}
	if n := nextReset(d(2027, 1, 30), 29); n.Format("2006-01-02") != "2027-02-28" {
		t.Errorf("nextReset = %v", n)
	}
}

func TestTrafficTick(t *testing.T) {
	q := &TrafficQuota{Enabled: true, LimitGB: 99, Mode: "tx", ResetDay: 29, Iface: "eth0"}
	ts := &TrafficState{}
	t0 := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	if stop, start := trafficTick(q, ts, t0, 1000, 5000); stop || start || ts.UsedTX != 0 || ts.CycleKey != "2026-11-29" {
		t.Fatalf("初始化不对: %+v", ts)
	}
	if stop, _ := trafficTick(q, ts, t0.Add(time.Minute), 3000, 7000); stop || ts.UsedTX != 2000 || ts.UsedRX != 2000 {
		t.Fatalf("增量不对: %+v", ts)
	}
	// 机器重启，计数器归零
	trafficTick(q, ts, t0.Add(2*time.Minute), 10, 500)
	if ts.UsedTX != 2500 {
		t.Fatalf("回绕处理不对: %+v", ts)
	}
	// 99 GB 刚好触发
	limit := uint64(99_000_000_000)
	stop, _ := trafficTick(q, ts, t0.Add(3*time.Minute), 10, 500+limit)
	if !stop || !ts.Tripped {
		t.Fatalf("应触发停止: %+v", ts)
	}
	if stop, _ := trafficTick(q, ts, t0.Add(4*time.Minute), 10, 500+limit); !stop {
		t.Fatal("超限后每次 tick 都应保持停止")
	}
	// 下个周期自动清零并恢复
	next := time.Date(2026, 12, 29, 0, 0, 5, 0, time.UTC)
	stop, start := trafficTick(q, ts, next, 20, 600+limit)
	if stop || !start || ts.Tripped || ts.UsedTX != 0 {
		t.Fatalf("新周期应恢复: stop=%v start=%v %+v", stop, start, ts)
	}
	// both 口径
	q2 := &TrafficQuota{Enabled: true, LimitGB: 1, Mode: "both", ResetDay: 1, Iface: "eth0"}
	ts2 := &TrafficState{}
	trafficTick(q2, ts2, t0, 0, 0)
	if stop, _ := trafficTick(q2, ts2, t0.Add(time.Second), 600_000_000, 400_000_000); !stop {
		t.Fatal("RX+TX 达到 1 GB 应触发")
	}
}
