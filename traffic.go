package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

// 每月流量限额：读网卡内核计数器累计，达限后停掉 dun-sb（SSH 不受影响），下个周期自动恢复。

const gbBytes = 1_000_000_000 // 十进制 GB

type TrafficState struct {
	CycleKey  string `json:"cycle_key"` // 当前周期起始日（UTC）
	Iface     string `json:"iface"`
	LastRX    uint64 `json:"last_rx"`
	LastTX    uint64 `json:"last_tx"`
	UsedRX    uint64 `json:"used_rx"`
	UsedTX    uint64 `json:"used_tx"`
	Tripped   bool   `json:"tripped"`
	TrippedAt string `json:"tripped_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

func loadTraffic() *TrafficState {
	ts := &TrafficState{}
	if b, err := os.ReadFile(trafficPath); err == nil {
		json.Unmarshal(b, ts)
	}
	return ts
}

func (t *TrafficState) save() {
	b, _ := json.MarshalIndent(t, "", "  ")
	writeFileAtomic(trafficPath, b, 0600)
}

// 默认路由所在的网卡
func detectDefaultIface() string {
	b, _ := os.ReadFile("/proc/net/route")
	for i, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if i > 0 && len(f) > 2 && f[1] == "00000000" {
			return f[0]
		}
	}
	return "eth0"
}

func readIfaceBytes(iface string) (rx, tx uint64, err error) {
	rd := func(name string) (uint64, error) {
		b, err := os.ReadFile("/sys/class/net/" + iface + "/statistics/" + name)
		if err != nil {
			return 0, err
		}
		return strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	}
	if rx, err = rd("rx_bytes"); err != nil {
		return
	}
	tx, err = rd("tx_bytes")
	return
}

func daysIn(y int, m time.Month) int {
	return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func clampDay(y int, m time.Month, d int) int {
	if n := daysIn(y, m); d > n {
		return n
	}
	return d
}

// 当前周期的起始时刻（UTC 00:00）
func cycleStart(now time.Time, resetDay int) time.Time {
	now = now.UTC()
	y, m := now.Year(), now.Month()
	st := time.Date(y, m, clampDay(y, m, resetDay), 0, 0, 0, 0, time.UTC)
	if st.After(now) {
		p := time.Date(y, m-1, 1, 0, 0, 0, 0, time.UTC)
		st = time.Date(p.Year(), p.Month(), clampDay(p.Year(), p.Month(), resetDay), 0, 0, 0, 0, time.UTC)
	}
	return st
}

func nextReset(now time.Time, resetDay int) time.Time {
	s := cycleStart(now, resetDay)
	n := time.Date(s.Year(), s.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	return time.Date(n.Year(), n.Month(), clampDay(n.Year(), n.Month(), resetDay), 0, 0, 0, 0, time.UTC)
}

func cycleKey(now time.Time, resetDay int) string {
	return cycleStart(now, resetDay).Format("2006-01-02")
}

func delta(cur, last uint64) uint64 {
	if cur >= last {
		return cur - last
	}
	return cur // 机器重启后内核计数从 0 开始
}

func usedBytes(q *TrafficQuota, ts *TrafficState) uint64 {
	if q.Mode == "both" {
		return ts.UsedRX + ts.UsedTX
	}
	return ts.UsedTX
}

// 纯函数：根据新读到的计数器更新状态，返回应该停还是应该起
func trafficTick(q *TrafficQuota, ts *TrafficState, now time.Time, rx, tx uint64) (stop, start bool) {
	key := cycleKey(now, q.ResetDay)
	ts.Iface = q.Iface
	ts.UpdatedAt = now.UTC().Format(time.RFC3339)
	switch {
	case ts.CycleKey == "":
		ts.CycleKey, ts.LastRX, ts.LastTX = key, rx, tx
		ts.UsedRX, ts.UsedTX, ts.Tripped = 0, 0, false
	case ts.CycleKey != key:
		ts.CycleKey, ts.LastRX, ts.LastTX = key, rx, tx
		ts.UsedRX, ts.UsedTX = 0, 0
		if ts.Tripped {
			ts.Tripped, ts.TrippedAt = false, ""
			start = true
		}
	default:
		ts.UsedRX += delta(rx, ts.LastRX)
		ts.UsedTX += delta(tx, ts.LastTX)
		ts.LastRX, ts.LastTX = rx, tx
	}
	if usedBytes(q, ts) >= uint64(q.LimitGB)*gbBytes {
		if !ts.Tripped {
			ts.Tripped, ts.TrippedAt = true, ts.UpdatedAt
		}
		return true, false
	}
	return false, start
}

func trafficEnabled(st *State) bool {
	return st.Traffic != nil && st.Traffic.Enabled && st.Traffic.LimitGB > 0
}

func trafficTripped(st *State) bool {
	if !trafficEnabled(st) {
		return false
	}
	ts := loadTraffic()
	return ts.Tripped && ts.CycleKey == cycleKey(time.Now(), st.Traffic.ResetDay)
}

// 采样一次并落盘
func trafficSample(st *State) (*TrafficState, bool, bool, error) {
	q := st.Traffic
	rx, tx, err := readIfaceBytes(q.Iface)
	if err != nil {
		return nil, false, false, fmt.Errorf("读不到网卡 %s 的计数: %v", q.Iface, err)
	}
	ts := loadTraffic()
	stop, start := trafficTick(q, ts, time.Now(), rx, tx)
	ts.save()
	return ts, stop, start, nil
}

func trafficCheck(st *State) {
	ts, stop, start, err := trafficSample(st)
	if err != nil {
		log.Printf("流量统计失败: %v", err)
		return
	}
	if stop && svcActive(svcBox) {
		log.Printf("本月流量 %.2f GB 已达上限 %d GB，停止 %s", float64(usedBytes(st.Traffic, ts))/gbBytes, st.Traffic.LimitGB, svcBox)
		svcDisable(svcBox)
	}
	if start && st.installed() {
		log.Printf("新周期开始，恢复 %s", svcBox)
		svcEnable(svcBox)
		svcDo("start", svcBox)
	}
}

func trafficLoop() {
	for {
		if st := loadState(); trafficEnabled(st) {
			trafficCheck(st)
		}
		time.Sleep(30 * time.Second)
	}
}

func trafficStatus(st *State) {
	if !trafficEnabled(st) {
		info("没有开启流量限额，用 dun traffic set <GB> 开启")
		return
	}
	ts, _, _, err := trafficSample(st)
	if err != nil {
		warn("%v", err)
		return
	}
	q := st.Traffic
	used := usedBytes(q, ts)
	limit := uint64(q.LimitGB) * gbBytes
	mode := "出站 TX"
	if q.Mode == "both" {
		mode = "进出站 RX+TX"
	}
	state := "正常"
	if ts.Tripped {
		state = "已超限，节点服务已停止"
	}
	now := time.Now()
	fmt.Printf("网卡 %s   口径 %s   上限 %d GB（十进制）\n", q.Iface, mode, q.LimitGB)
	fmt.Printf("本周期 %s 起（UTC），下次重置 %s\n", cycleStart(now, q.ResetDay).Format("2006-01-02"), nextReset(now, q.ResetDay).Format("2006-01-02 15:04 UTC"))
	fmt.Printf("已用 %.3f GB / %d GB（%.2f%%）   状态 %s\n", float64(used)/gbBytes, q.LimitGB, float64(used)*100/float64(limit), state)
}

func restoreAfterTrafficChange(st *State, wasTripped bool) {
	if wasTripped && st.installed() && !trafficTripped(st) {
		svcEnable(svcBox)
		svcDo("start", svcBox)
	}
}

func trafficSet(st *State, limit int64, mode string, day int, iface string) {
	was := trafficTripped(st)
	if iface == "" {
		iface = detectDefaultIface()
	}
	st.Traffic = &TrafficQuota{Enabled: true, LimitGB: limit, Mode: mode, ResetDay: day, Iface: iface}
	rx, tx, err := readIfaceBytes(iface)
	if err != nil {
		die("读不到网卡 %s 的计数: %v", iface, err)
	}
	ts := &TrafficState{CycleKey: cycleKey(time.Now(), day), Iface: iface, LastRX: rx, LastTX: tx,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
	ts.save()
	st.save()
	svcDo("restart", svcWeb)
	restoreAfterTrafficChange(st, was)
	ok("已开启：%s 每月 %d GB，每月 %d 号 00:00 UTC 重置，从现在开始从 0 累计", iface, limit, day)
}

func trafficCmd(st *State, args []string) {
	sub := args[0]
	switch sub {
	case "", "status":
		trafficStatus(st)
	case "set":
		if args[1] == "" {
			die("用法：dun traffic set <GB> [tx|both] [重置日 1-31] [网卡]")
		}
		limit, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil || limit < 1 {
			die("GB 要是正整数")
		}
		mode, day, iface := "tx", 1, ""
		for _, a := range args[2:] {
			if a == "" {
				continue
			}
			if a == "tx" || a == "both" {
				mode = a
			} else if n, err := strconv.Atoi(a); err == nil && n >= 1 && n <= 31 {
				day = n
			} else {
				iface = a
			}
		}
		trafficSet(st, limit, mode, day, iface)
	case "reset":
		if !trafficEnabled(st) {
			die("没有开启流量限额")
		}
		was := trafficTripped(st)
		rx, tx, err := readIfaceBytes(st.Traffic.Iface)
		if err != nil {
			die("%v", err)
		}
		ts := &TrafficState{CycleKey: cycleKey(time.Now(), st.Traffic.ResetDay), Iface: st.Traffic.Iface, LastRX: rx, LastTX: tx,
			UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
		ts.save()
		restoreAfterTrafficChange(st, was)
		ok("本周期计数已清零")
	case "off":
		was := trafficTripped(st)
		if st.Traffic != nil {
			st.Traffic.Enabled = false
			st.save()
		}
		restoreAfterTrafficChange(st, was)
		ok("流量限额已关闭")
	default:
		die("用法：dun traffic [status|set <GB> [tx|both] [重置日] [网卡]|reset|off]")
	}
}

func trafficMenu(st *State) {
	trafficStatus(st)
	i := choose([]string{"设置每月限额", "清零本周期计数", "关闭限额"}, 1)
	switch i {
	case 0:
		limit := askInt("每月限额（GB，十进制）", 99, 1, 1000000)
		m := "tx"
		if confirm("连入站流量一起算（默认只算出站）？", false) {
			m = "both"
		}
		day := askInt("每月几号 00:00 UTC 重置", 1, 1, 31)
		trafficSet(st, int64(limit), m, day, "")
	case 1:
		trafficCmd(st, []string{"reset", "", ""})
	case 2:
		trafficCmd(st, []string{"off", "", ""})
	}
}
