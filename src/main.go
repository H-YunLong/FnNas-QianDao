package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/tls"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

//go:embed web/index.html
var webFS embed.FS

const appVersion = "1.8.0"
const defaultPort = 18086
const defaultUpdateSource = "https://github.com/H-YunLong/FnNas-QianDao"

var builtinChangeLog = []map[string]string{
	{"version": "1.8.0", "date": "2026-12-04", "items": "新增阿里 mtop 接口支持（淘宝/天猫的 h5api 接口）：步骤可勾选「阿里 mtop」，程序每次执行先用登录 Cookie 换一个新的 _m_h5_tk（mtop token 只有 90 分钟），再按 token+t+appKey+data 自动算 sign 发请求，不用再手工抓一次「只能成功一次」的签名请求；配合「已签到也算成功」可直接做淘宝淘金币签到"},
	{"version": "1.7.1", "date": "2026-12-04", "items": "自动清理占空间的文件：update 目录只保留当前版本和最新下载的那一个安装包（旧的每版 6～7MB 的 fpk 自动删除）；热更新成功后删掉 signcenter-*.old 备份（自检失败仍保留用于回滚）；info.log 超过 1MB 时截断为最近 200KB"},
	{"version": "1.7.0", "date": "2026-12-04", "items": "按同类开源实现（QD 框架、DailyCheckin）补齐实战中缺的三件事：① 响应编码自动识别，遇到 Discuz 这类 GBK 站点先把中文还原再比对关键字，中文关键字终于可靠；② 支持直接导入浏览器 HAR（Network 面板「全部另存为 .har」），并自动把请求体里从页面动态取到的隐藏字段（formhash、csrf、token 等）转成 ${变量} + 提取规则，不必再手动抓；③ 新增「已签到也算成功」关键字与登录态失效提示，避免重复签到被判失败、Cookie 过期看不出原因"},
	{"version": "1.6.1", "date": "2026-12-04", "items": "录制新建增加「登录 Cookie」输入框和 Discuz 签到模板（签到页取 formhash 再提交），解决 52pojie 这类论坛登录态是 HttpOnly、脚本读不到 Cookie 导致创建的任务不生效的问题"},
	{"version": "1.6.0", "date": "2026-12-04", "items": "新增自动更新开关：在「关于」页设置检查间隔，到点自动检查更新源，有新版本就下载到 NAS 并自动热更新重启；正在跑签到任务时跳过本轮，上次检查结果与时间会显示在页面上"},
	{"version": "1.5.1", "date": "2026-12-04", "items": "修复「一键安装提示成功但版本没变」：安装命令返回后核对磁盘上的程序版本，仍是旧版就自动改走热更新；已是新版但进程还是旧的，则自动重启切换；页面同步显示安装器的原始输出"},
	{"version": "1.5.0", "date": "2026-12-04", "items": "新增「录制新建」：在自己浏览器里登录一次、点一次签到，把这次请求粘回应用就自动生成任务；任务新增「登录凭证 Cookie」字段，执行前自动带上，不用再手填登录步骤"},
	{"version": "1.4.0", "date": "2026-12-04", "items": "新增热更新：下载完可直接替换程序文件并自动重启，不经过应用中心；只接受本仓库 Release 的包，替换前会校验应用标识、架构与版本，并用新二进制的 -version 自检，失败自动回滚"},
	{"version": "1.3.1", "date": "2026-12-04", "items": "修复自动安装提示“找不到 trim-cli”：应用启动时 PATH 很干净，现在会额外在 /usr/trim/bin 等固定目录里查找安装命令，并用绝对路径调用；手动命令也改为绝对路径"},
	{"version": "1.3.0", "date": "2026-12-04", "items": "应用改为 root 身份运行（package/config/privilege 的 run-as 改为 root，不再创建应用专用用户），因此「立即安装」可直接调用 trim-cli 完成升级；关于页显示当前运行身份"},
	{"version": "1.2.0", "date": "2026-12-04", "items": "更新包改为下载到 NAS：在“关于”页点“下载到 NAS”，安装包直接落在应用数据目录（显示进度与路径），随后可尝试一键安装，失败时给出 SSH 安装命令"},
	{"version": "1.1.1", "date": "2026-12-04", "items": "桌面入口改为窗口模式：在飞牛桌面点「签到中心」直接以应用窗口打开，不再跳转新浏览器标签页"},
	{"version": "1.1.0", "date": "2026-12-03", "items": "新增在线检查更新：在“关于”页填写更新源（GitHub 仓库或 version.json 直链），一键检查新版本、查看更新说明并跳转下载安装包"},
	{"version": "1.0.0", "date": "2026-12-03", "items": "首个版本：多步骤签到任务（登录取 Cookie→签到串联）、每天/间隔/Cron 三种定时、随机延迟、失败重试、变量与正则提取、Webhook/Bark/Server酱/钉钉/飞书/Telegram 通知、执行记录与统计、配置导入导出"},
}

// ---------------- 数据结构 ----------------

type Step struct {
	Name           string `json:"name"`
	Method         string `json:"method"`
	URL            string `json:"url"`
	Headers        string `json:"headers"`
	Body           string `json:"body"`
	Timeout        int    `json:"timeout"`
	ExpectStatus   string `json:"expectStatus"`
	MustContain    string `json:"mustContain"`
	MustNotContain string `json:"mustNotContain"`
	AlreadyWords   string `json:"alreadyWords"` // 命中即视为成功（今日已签到、请勿重复等）
	Charset        string `json:"charset"`      // auto(默认) | utf-8 | gbk | gb18030
	ExtractName    string `json:"extractName"`
	ExtractRegex   string `json:"extractRegex"`
	ExtractMore    string `json:"extractMore"` // 每行「变量名|正则」，一次抓多个隐藏字段
	GlobalVar      bool   `json:"globalVar"`
	CookieVar      string `json:"cookieVar"`
	Mtop           bool   `json:"mtop"`      // 阿里 mtop 接口：自动取 token、算 sign
	MtopAppKey     string `json:"mtopAppKey"` // 默认 12574478（淘宝网页版 h5）
}

type Schedule struct {
	Mode     string `json:"mode"`     // daily | interval | cron | manual
	Time     string `json:"time"`     // HH:MM
	Interval int    `json:"interval"` // 小时
	Cron     string `json:"cron"`
	Jitter   int    `json:"jitter"` // 随机延迟上限（秒）
}

type Task struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Site        string   `json:"site"`
	Enabled     bool     `json:"enabled"`
	Schedule    Schedule `json:"schedule"`
	Steps       []Step   `json:"steps"`
	CookieSeed  string   `json:"cookieSeed"` // 登录凭证：每次执行前预置到 Cookie 罐
	Retry       int      `json:"retry"`
	NotifyOn    string   `json:"notifyOn"` // always | fail | never
	LastRun     string   `json:"lastRun"`
	LastStatus  string   `json:"lastStatus"` // ok | fail | ""
	LastMessage string   `json:"lastMessage"`
	LastCost    int      `json:"lastCost"`
	NextRun     string   `json:"nextRun"`
	CreatedAt   string   `json:"createdAt"`
}

type Channel struct {
	Type    string `json:"type"` // webhook | bark | serverchan | dingtalk | feishu | telegram
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	Token   string `json:"token"`
	Chat    string `json:"chat"`
}

type Settings struct {
	Channels        []Channel `json:"channels"`
	LogLimit        int       `json:"logLimit"`
	UpdateSource    string    `json:"updateSource"`
	AutoUpdate      bool      `json:"autoUpdate"`
	AutoUpdateHours int       `json:"autoUpdateHours"`
	AutoUpdateLast  string    `json:"autoUpdateLast"`
	AutoUpdateNote  string    `json:"autoUpdateNote"`
}

type LogEntry struct {
	ID       int64  `json:"id"`
	Time     string `json:"time"`
	TaskID   string `json:"taskId"`
	TaskName string `json:"taskName"`
	OK       bool   `json:"ok"`
	Trigger  string `json:"trigger"`
	Cost     int    `json:"cost"`
	Message  string `json:"message"`
	Detail   string `json:"detail"`
}

type State struct {
	Tasks    []*Task           `json:"tasks"`
	Vars     map[string]string `json:"vars"`
	Settings Settings          `json:"settings"`
	Logs     []LogEntry        `json:"logs"`
}

type Store struct {
	mu      sync.Mutex
	file    string
	state   State
	running map[string]bool
	startAt time.Time
}

// ---------------- 持久化 ----------------

func newStore(dataDir string) *Store {
	s := &Store{
		file:    filepath.Join(dataDir, "config.json"),
		running: map[string]bool{},
		startAt: time.Now(),
	}
	s.state = State{
		Tasks: []*Task{},
		Vars:  map[string]string{},
		Settings: Settings{
			Channels:     []Channel{},
			LogLimit:     500,
			UpdateSource: defaultUpdateSource,
		},
		Logs: []LogEntry{},
	}
	if b, err := os.ReadFile(s.file); err == nil {
		_ = json.Unmarshal(b, &s.state)
	}
	if s.state.Vars == nil {
		s.state.Vars = map[string]string{}
	}
	if s.state.Tasks == nil {
		s.state.Tasks = []*Task{}
	}
	if s.state.Logs == nil {
		s.state.Logs = []LogEntry{}
	}
	if s.state.Settings.LogLimit <= 0 {
		s.state.Settings.LogLimit = 500
	}
	if s.state.Settings.UpdateSource == "" {
		s.state.Settings.UpdateSource = defaultUpdateSource
	}
	return s
}

func (s *Store) save() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saveLocked()
}

func (s *Store) saveLocked() {
	b, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return
	}
	tmp := s.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err == nil {
		_ = os.Rename(tmp, s.file)
	}
}

// ---------------- 工具函数 ----------------

var varRe = regexp.MustCompile(`\${([A-Za-z0-9_\-\.]+)}`)
var varRe2 = regexp.MustCompile(`\{\{([A-Za-z0-9_\-\.]+)\}\}`)

func substitute(text string, vars map[string]string) string {
	if text == "" {
		return text
	}
	rep := func(m string, name string) string {
		if v, ok := vars[name]; ok {
			return v
		}
		return m
	}
	text = varRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := varRe.FindStringSubmatch(m)
		return rep(m, sub[1])
	})
	text = varRe2.ReplaceAllStringFunc(text, func(m string) string {
		sub := varRe2.FindStringSubmatch(m)
		return rep(m, sub[1])
	})
	return text
}

func statusMatch(expect string, code int) bool {
	expect = strings.TrimSpace(expect)
	if expect == "" {
		return code >= 200 && code < 400
	}
	lower := strings.ToLower(expect)
	if strings.HasSuffix(lower, "xx") && len(lower) == 3 {
		if d, err := strconv.Atoi(lower[:1]); err == nil {
			return code/100 == d
		}
	}
	for _, p := range strings.Split(expect, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if n, err := strconv.Atoi(p); err == nil && n == code {
			return true
		}
	}
	return false
}

var charsetRe = regexp.MustCompile(`(?i)charset\s*=\s*["']?([a-z0-9_\-]+)`)

// decodeResp 把响应体统一转成 UTF-8：Discuz 论坛返回 GBK，直接按字符串比对会永远匹配不到中文关键字。
func decodeResp(body []byte, contentType, forced string) string {
	body = bytes.TrimPrefix(body, []byte{0xEF, 0xBB, 0xBF})
	cs := strings.ToLower(strings.TrimSpace(forced))
	if cs == "" || cs == "auto" {
		cs = ""
		if m := charsetRe.FindStringSubmatch(contentType); m != nil {
			cs = strings.ToLower(m[1])
		}
	}
	if strings.Contains(cs, "gb") {
		dec := simplifiedchinese.GBK
		if strings.Contains(cs, "18030") {
			dec = simplifiedchinese.GB18030
		}
		if out, err := dec.NewDecoder().Bytes(body); err == nil {
			return string(out)
		}
	}
	if (cs == "" || cs == "utf-8" || cs == "utf8") && !utf8.Valid(body) {
		// 没声明编码又不是合法 UTF-8，多半是 GBK 站点漏写 charset
		if out, err := simplifiedchinese.GBK.NewDecoder().Bytes(body); err == nil && utf8.Valid(out) {
			return string(out)
		}
	}
	return string(body)
}

// normalizeCookie 兼容三种粘贴方式：裸 Cookie、带「Cookie:」前缀、Netscape cookies.txt 的多行。
func normalizeCookie(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "cookie:"), "Cookie:")
	if strings.Contains(s, "\n") {
		var pairs []string
		for _, line := range strings.Split(s, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			f := strings.Split(line, "\t")
			if len(f) >= 7 {
				if strings.TrimSpace(f[5]) != "" {
					pairs = append(pairs, strings.TrimSpace(f[5])+"="+strings.TrimSpace(f[6]))
				}
				continue
			}
			pairs = append(pairs, strings.TrimSuffix(line, ";"))
		}
		s = strings.Join(pairs, "; ")
	}
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(s), ";"))
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// headerValue 从「每行 Key: Value」的请求头文本里取某个头的值
func headerValue(headers, key string) string {
	for _, line := range strings.Split(headers, "\n") {
		line = strings.TrimSpace(line)
		i := strings.Index(line, ":")
		if i <= 0 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(line[:i]), key) {
			return strings.TrimSpace(line[i+1:])
		}
	}
	return ""
}

// mtopParts 把 mtop 地址拆成「基础地址 + 接口名」，接口名就是 /h5/ 后面那段
func mtopParts(raw string) (string, string) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", ""
	}
	path := strings.Trim(u.Path, "/")
	segs := strings.Split(path, "/")
	api := ""
	for i, s := range segs {
		if s == "h5" && i+1 < len(segs) {
			api = segs[i+1]
			break
		}
	}
	if api == "" && len(segs) >= 2 {
		api = segs[len(segs)-2]
	}
	base := u.Scheme + "://" + u.Host + "/"
	if path != "" {
		base += path
		if !strings.HasSuffix(base, "/") {
			base += "/"
		}
	}
	return base, api
}

func jarToken(jar http.CookieJar, rawURL, name string) string {
	u, err := url.Parse(rawURL)
	if err != nil || jar == nil {
		return ""
	}
	for _, c := range jar.Cookies(u) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

// mtopToken 用一次「不带 sign」的请求换新 token（服务端通过 Set-Cookie 下发 _m_h5_tk）
func mtopToken(client *http.Client, base, api, appKey, referer, ua string, timeout int) string {
	q := url.Values{}
	q.Set("jsv", "2.5.1")
	q.Set("appKey", appKey)
	q.Set("t", strconv.FormatInt(time.Now().UnixMilli(), 10))
	q.Set("api", api)
	q.Set("v", "1.0")
	q.Set("type", "originaljson")
	q.Set("dataType", "jsonp")
	req, err := http.NewRequest("GET", base+"?"+q.Encode(), nil)
	if err != nil {
		return ""
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()
	resp, err := client.Do(req.WithContext(ctx))
	if err != nil {
		return ""
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	return jarToken(client.Jar, base, "_m_h5_tk")
}

func parseHHMM(s string) (int, int, bool) {	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}

// ---------------- Cron ----------------

type cronSpec struct {
	min, hour, dom, mon, dow []int
	domAny, dowAny           bool
}

func parseCronField(expr string, lo, hi int) ([]int, bool, bool) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, false, false
	}
	anyFlag := expr == "*"
	var out []int
	for _, part := range strings.Split(expr, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		step := 1
		if idx := strings.Index(part, "/"); idx >= 0 {
			n, err := strconv.Atoi(part[idx+1:])
			if err != nil || n <= 0 {
				return nil, false, false
			}
			step = n
			part = part[:idx]
		}
		rngLo, rngHi := lo, hi
		if part != "*" {
			if idx := strings.Index(part, "-"); idx >= 0 {
				a, err1 := strconv.Atoi(part[:idx])
				b, err2 := strconv.Atoi(part[idx+1:])
				if err1 != nil || err2 != nil {
					return nil, false, false
				}
				rngLo, rngHi = a, b
			} else {
				a, err := strconv.Atoi(part)
				if err != nil {
					return nil, false, false
				}
				rngLo, rngHi = a, a
			}
		}
		if rngLo < lo {
			rngLo = lo
		}
		if rngHi > hi {
			rngHi = hi
		}
		for v := rngLo; v <= rngHi; v += step {
			out = append(out, v)
		}
	}
	return out, anyFlag, true
}

func parseCron(spec string) (*cronSpec, bool) {
	fields := strings.Fields(strings.TrimSpace(spec))
	if len(fields) != 5 {
		return nil, false
	}
	var c cronSpec
	var ok bool
	c.min, _, ok = parseCronField(fields[0], 0, 59)
	if !ok {
		return nil, false
	}
	c.hour, _, ok = parseCronField(fields[1], 0, 23)
	if !ok {
		return nil, false
	}
	c.dom, c.domAny, ok = parseCronField(fields[2], 1, 31)
	if !ok {
		return nil, false
	}
	c.mon, _, ok = parseCronField(fields[3], 1, 12)
	if !ok {
		return nil, false
	}
	c.dow, c.dowAny, ok = parseCronField(fields[4], 0, 6)
	if !ok {
		return nil, false
	}
	return &c, true
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (c *cronSpec) match(t time.Time) bool {
	if !containsInt(c.mon, int(t.Month())) {
		return false
	}
	if !containsInt(c.hour, t.Hour()) || !containsInt(c.min, t.Minute()) {
		return false
	}
	domOK := containsInt(c.dom, t.Day())
	dowOK := containsInt(c.dow, int(t.Weekday()))
	switch {
	case c.domAny && c.dowAny:
		return true
	case c.domAny:
		return dowOK
	case c.dowAny:
		return domOK
	default:
		return domOK || dowOK
	}
}

// ---------------- 计划计算 ----------------

func (t *Task) nextRun(now time.Time) time.Time {
	sch := t.Schedule
	var base time.Time
	switch sch.Mode {
	case "daily":
		h, m, ok := parseHHMM(sch.Time)
		if !ok {
			h, m = 8, 0
		}
		base = time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
		if !base.After(now) {
			base = base.AddDate(0, 0, 1)
		}
	case "interval":
		hours := sch.Interval
		if hours <= 0 {
			hours = 24
		}
		if t.LastRun != "" {
			if lr, err := parseTime(t.LastRun); err == nil {
				base = lr.Add(time.Duration(hours) * time.Hour)
				for !base.After(now) {
					base = base.Add(time.Duration(hours) * time.Hour)
				}
			}
		}
		if base.IsZero() {
			base = now.Add(time.Duration(hours) * time.Hour)
		}
	case "cron":
		c, ok := parseCron(sch.Cron)
		if !ok {
			return time.Time{}
		}
		cur := now.Truncate(time.Minute).Add(time.Minute)
		for i := 0; i < 366*24*60; i++ {
			if c.match(cur) {
				base = cur
				break
			}
			cur = cur.Add(time.Minute)
		}
	default:
		return time.Time{}
	}
	if base.IsZero() {
		return base
	}
	if sch.Jitter > 0 {
		base = base.Add(time.Duration(rand.Intn(sch.Jitter+1)) * time.Second)
	}
	return base
}

func parseTime(s string) (time.Time, error) {
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local); err == nil {
		return t, nil
	}
	return time.ParseInLocation(time.RFC3339, s, time.Local)
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}

func scheduleText(t *Task) string {
	switch t.Schedule.Mode {
	case "daily":
		s := "每天 " + t.Schedule.Time
		if t.Schedule.Jitter > 0 {
			s += fmt.Sprintf("（随机延迟 0-%ds）", t.Schedule.Jitter)
		}
		return s
	case "interval":
		return fmt.Sprintf("每 %d 小时", t.Schedule.Interval)
	case "cron":
		return "Cron: " + t.Schedule.Cron
	default:
		return "仅手动"
	}
}

// ---------------- 任务执行 ----------------

func (s *Store) getVarsCopy() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.state.Vars))
	for k, v := range s.state.Vars {
		out[k] = v
	}
	return out
}

func (s *Store) setVar(name, value string, global bool, local map[string]string) {
	if name == "" {
		return
	}
	local[name] = value
	if global {
		s.mu.Lock()
		s.state.Vars[name] = value
		s.mu.Unlock()
	}
}

func (s *Store) execTask(t *Task, trigger string) LogEntry {
	start := time.Now()
	vars := s.getVarsCopy()

	jar, _ := cookiejar.New(nil)
	tr := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives: true,
	}
	client := &http.Client{Transport: tr, Jar: jar, Timeout: 30 * time.Second}
	defer tr.CloseIdleConnections()

	// 登录凭证：把录制时抓到的 Cookie 预置进 Cookie 罐，省掉登录步骤
	seededHosts := map[string]bool{}
	seedCookies := func(rawURL string) {
		seed := normalizeCookie(t.CookieSeed)
		if seed == "" {
			return
		}
		u, err := url.Parse(rawURL)
		if err != nil || u.Host == "" || seededHosts[u.Host] {
			return
		}
		seededHosts[u.Host] = true
		var cs []*http.Cookie
		for _, kv := range strings.Split(seed, ";") {
			kv = strings.TrimSpace(kv)
			if kv == "" {
				continue
			}
			i := strings.Index(kv, "=")
			if i <= 0 {
				continue
			}
			cs = append(cs, &http.Cookie{Name: strings.TrimSpace(kv[:i]), Value: strings.TrimSpace(kv[i+1:])})
		}
		if len(cs) > 0 {
			jar.SetCookies(u, cs)
		}
	}

	entry := LogEntry{
		ID:       time.Now().UnixNano(),
		Time:     start.Format("2006-01-02 15:04:05"),
		TaskID:   t.ID,
		TaskName: t.Name,
		Trigger:  trigger,
		OK:       true,
	}
	var details []string

	for i, st := range t.Steps {
		stepStart := time.Now()
		method := strings.ToUpper(strings.TrimSpace(st.Method))
		if method == "" {
			method = "GET"
		}
		rawURL := strings.TrimSpace(substitute(st.URL, vars))
		if rawURL == "" {
			entry.OK = false
			details = append(details, fmt.Sprintf("%d. 未填写 URL，跳过", i+1))
			entry.Detail = strings.Join(details, "\n")
			entry.Message = "第" + strconv.Itoa(i+1) + "步未填写 URL"
			break
		}
		if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
			rawURL = "https://" + rawURL
		}
		seedCookies(rawURL)
		body := substitute(st.Body, vars)
		mtopNote := ""
		if st.Mtop {
			base, api := mtopParts(rawURL)
			if base == "" || api == "" {
				entry.OK = false
				details = append(details, fmt.Sprintf("%d. mtop 步骤的 URL 无法识别接口名（应形如 https://h5api.m.taobao.com/h5/<api>/1.0/）", i+1))
				entry.Detail = strings.Join(details, "\n")
				entry.Message = "第" + strconv.Itoa(i+1) + "步 mtop 地址无效"
				break
			}
			appKey := strings.TrimSpace(st.MtopAppKey)
			if appKey == "" {
				appKey = "12574478"
			}
			dataJSON := strings.TrimSpace(body)
			if dataJSON == "" {
				dataJSON = "{}"
			}
			tmo := st.Timeout
			if tmo <= 0 {
				tmo = 20
			}
			// mtop 的 token 只有 90 分钟，每次执行先换一个新的，再按 token 算 sign
			tok := mtopToken(client, base, api, appKey, headerValue(st.Headers, "Referer"), headerValue(st.Headers, "User-Agent"), tmo)
			if tok == "" {
				tok = jarToken(jar, base, "_m_h5_tk")
			}
			if tok == "" {
				entry.OK = false
				details = append(details, fmt.Sprintf("%d. mtop 取 token 失败（通常是登录 Cookie 已失效）", i+1))
				entry.Detail = strings.Join(details, "\n")
				entry.Message = "第" + strconv.Itoa(i+1) + "步取 mtop token 失败"
				break
			}
			ts := time.Now().UnixMilli()
			sign := md5Hex(strings.SplitN(tok, "_", 2)[0] + "&" + strconv.FormatInt(ts, 10) + "&" + appKey + "&" + dataJSON)
			q := url.Values{}
			q.Set("jsv", "2.5.1")
			q.Set("appKey", appKey)
			q.Set("t", strconv.FormatInt(ts, 10))
			q.Set("sign", sign)
			q.Set("v", "1.0")
			q.Set("timeout", "5000")
			q.Set("dataType", "jsonp")
			q.Set("valueType", "original")
			q.Set("jsonpIncPrefix", "tbbe")
			q.Set("api", api)
			q.Set("type", "originaljson")
			rawURL = base + "?" + q.Encode()
			body = "data=" + url.QueryEscape(dataJSON)
			method = "POST"
			mtopNote = "（mtop 自动签名）"
		}
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, rawURL, reader)
		if err != nil {
			entry.OK = false
			details = append(details, fmt.Sprintf("%d. %s %s → 请求构造失败: %v", i+1, method, rawURL, err))
			entry.Detail = strings.Join(details, "\n")
			entry.Message = "第" + strconv.Itoa(i+1) + "步请求构造失败"
			break
		}
		for _, line := range strings.Split(st.Headers, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || !strings.Contains(line, ":") {
				continue
			}
			k := strings.TrimSpace(line[:strings.Index(line, ":")])
			v := strings.TrimSpace(substitute(line[strings.Index(line, ":")+1:], vars))
			if k != "" {
				req.Header.Set(k, v)
			}
		}
		if body != "" && req.Header.Get("Content-Type") == "" {
			if strings.HasPrefix(strings.TrimSpace(body), "{") || strings.HasPrefix(strings.TrimSpace(body), "[") {
				req.Header.Set("Content-Type", "application/json")
			} else {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
		}
		timeout := st.Timeout
		if timeout <= 0 {
			timeout = 20
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
		resp, err := client.Do(req.WithContext(ctx))
		if err != nil {
			cancel()
			entry.OK = false
			details = append(details, fmt.Sprintf("%d. %s %s → 网络错误: %v", i+1, method, rawURL, err))
			entry.Detail = strings.Join(details, "\n")
			entry.Message = "第" + strconv.Itoa(i+1) + "步网络错误"
			break
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		cancel()
		text := decodeResp(respBody, resp.Header.Get("Content-Type"), st.Charset)
		cost := time.Since(stepStart).Milliseconds()

		okStep := statusMatch(st.ExpectStatus, resp.StatusCode)
		failMsg := ""
		already := false
		if !okStep {
			failMsg = fmt.Sprintf("状态码 %d 不符合", resp.StatusCode)
		}
		// 「今天已签到」「请勿重复」这类提示不代表任务失败
		if okStep && st.AlreadyWords != "" {
			for _, kw := range strings.Split(st.AlreadyWords, "|") {
				kw = strings.TrimSpace(substitute(kw, vars))
				if kw != "" && strings.Contains(text, kw) {
					already = true
					break
				}
			}
		}
		if okStep && st.MustContain != "" && !already {
			for _, kw := range strings.Split(st.MustContain, "|") {
				kw = strings.TrimSpace(substitute(kw, vars))
				if kw != "" && !strings.Contains(text, kw) {
					okStep = false
					failMsg = "响应中缺少关键字: " + kw
					break
				}
			}
		}
		if okStep && st.MustNotContain != "" {
			for _, kw := range strings.Split(st.MustNotContain, "|") {
				kw = strings.TrimSpace(substitute(kw, vars))
				if kw != "" && strings.Contains(text, kw) {
					okStep = false
					failMsg = "响应中出现异常关键字: " + kw
					break
				}
			}
		}
		if !okStep {
			if hint := failureHint(text, resp.StatusCode); hint != "" {
				failMsg += hint
			}
		}

		preview := strings.Join(strings.Fields(text), " ")
		if len(preview) > 160 {
			preview = preview[:160] + "..."
		}
		line := fmt.Sprintf("%d. %s %s → HTTP %d (%dms)%s", i+1, method, rawURL, resp.StatusCode, cost, mtopNote)
		if okStep {
			if already {
				line += " ✓ 今日已签到（按成功处理）"
			}
			details = append(details, line+"\n   响应: "+preview)
		} else {
			details = append(details, line+" ✗ "+failMsg+"\n   响应: "+preview)
			entry.OK = false
			entry.Message = "第" + strconv.Itoa(i+1) + "步失败：" + failMsg
			break
		}

		for _, msg := range extractVars(s, st, text, vars) {
			details = append(details, "   "+msg)
		}
		if st.CookieVar != "" {
			if u, err := url.Parse(rawURL); err == nil {
				var parts []string
				for _, c := range jar.Cookies(u) {
					parts = append(parts, c.Name+"="+c.Value)
				}
				if len(parts) > 0 {
					s.setVar(st.CookieVar, strings.Join(parts, "; "), true, vars)
					details = append(details, "   已写入 Cookie 变量 "+st.CookieVar)
				}
			}
		}
	}

	if entry.OK {
		entry.Message = fmt.Sprintf("%d 个步骤全部成功", len(t.Steps))
	}
	entry.Cost = int(time.Since(start).Milliseconds())
	if entry.Detail == "" {
		entry.Detail = strings.Join(details, "\n")
	}

	nowStr := time.Now().Format("2006-01-02 15:04:05")
	s.mu.Lock()
	t.LastRun = nowStr
	t.LastCost = entry.Cost
	t.LastMessage = entry.Message
	if entry.OK {
		t.LastStatus = "ok"
	} else {
		t.LastStatus = "fail"
	}
	s.state.Logs = append([]LogEntry{entry}, s.state.Logs...)
	limit := s.state.Settings.LogLimit
	if limit <= 0 {
		limit = 500
	}
	if len(s.state.Logs) > limit {
		s.state.Logs = s.state.Logs[:limit]
	}
	s.saveLocked()
	s.mu.Unlock()
	return entry
}

// 把「变量名|正则」规则批量应用到响应文本（兼容旧的单条提取字段）
func extractVars(s *Store, st Step, text string, vars map[string]string) []string {
	var out []string
	apply := func(name, pattern string) {
		name = strings.TrimSpace(name)
		pattern = strings.TrimSpace(pattern)
		if name == "" || pattern == "" {
			return
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			out = append(out, "提取规则无效("+name+"): "+err.Error())
			return
		}
		m := re.FindStringSubmatch(text)
		switch {
		case len(m) > 1:
			s.setVar(name, strings.TrimSpace(m[1]), st.GlobalVar, vars)
			out = append(out, "已提取变量 "+name)
		case len(m) == 1:
			s.setVar(name, strings.TrimSpace(m[0]), st.GlobalVar, vars)
			out = append(out, "已提取变量 "+name)
		default:
			out = append(out, "未匹配到变量 "+name+" 的提取规则")
		}
	}
	apply(st.ExtractName, st.ExtractRegex)
	for _, line := range strings.Split(st.ExtractMore, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.Index(line, "|")
		if i <= 0 {
			out = append(out, "无法识别的提取规则: "+line)
			continue
		}
		apply(line[:i], line[i+1:])
	}
	return out
}

// failureHint 从响应内容猜失败原因，省得用户对着 200 的提示页猜
func failureHint(text string, code int) string {
	low := strings.ToLower(text)
	for _, k := range []string{"请先登录", "请登录", "登录后", "重新登录", "登录已过期", "login required", "not logged in", "please login"} {
		if strings.Contains(low, strings.ToLower(k)) {
			return "（疑似登录态失效：请在任务里更新登录 Cookie 后重试）"
		}
	}
	if strings.Contains(low, "验证码") || strings.Contains(low, "captcha") {
		return "（站点要求验证码，纯请求回放难以通过，建议先手工登录再更新 Cookie）"
	}
	if code == 403 {
		return "（403：可能被风控拦截，可增大随机延迟或更换 User-Agent）"
	}
	return ""
}

func (s *Store) runTaskWithRetry(t *Task, trigger string) LogEntry {
	entry := s.execTask(t, trigger)
	for i := 0; i < t.Retry && !entry.OK; i++ {
		time.Sleep(5 * time.Second)
		entry = s.execTask(t, trigger+"-重试")
	}
	s.notifyIfNeeded([]LogEntry{entry})
	return entry
}

// ---------------- 通知 ----------------

func (s *Store) notifyIfNeeded(entries []LogEntry) {
	if len(entries) == 0 {
		return
	}
	s.mu.Lock()
	taskMap := map[string]*Task{}
	for _, t := range s.state.Tasks {
		taskMap[t.ID] = t
	}
	channels := append([]Channel{}, s.state.Settings.Channels...)
	s.mu.Unlock()

	title := "签到中心 " + time.Now().Format("2006-01-02 15:04")
	var lines []string
	succ, fail := 0, 0
	for _, e := range entries {
		t := taskMap[e.TaskID]
		if t != nil {
			switch t.NotifyOn {
			case "never":
				continue
			case "fail":
				if e.OK {
					continue
				}
			}
		}
		if e.OK {
			succ++
			lines = append(lines, "✅ "+e.TaskName+" 成功 "+fmtCost(e.Cost))
		} else {
			fail++
			lines = append(lines, "❌ "+e.TaskName+" 失败："+e.Message+" "+fmtCost(e.Cost))
		}
	}
	if len(lines) == 0 {
		return
	}
	content := fmt.Sprintf("%s\n成功 %d / 失败 %d\n%s", time.Now().Format("01-02 15:04"), succ, fail, strings.Join(lines, "\n"))

	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		if err := sendChannel(ch, title, content); err != nil {
			log.Printf("通知发送失败 [%s]: %v", ch.Name, err)
		}
	}
}

func fmtCost(ms int) string {
	if ms < 1000 {
		return fmt.Sprintf("(%dms)", ms)
	}
	return fmt.Sprintf("(%.1fs)", float64(ms)/1000)
}

func sendChannel(ch Channel, title, content string) error {
	client := &http.Client{Timeout: 15 * time.Second}
	post := func(u string, payload interface{}) error {
		b, _ := json.Marshal(payload)
		resp, err := client.Post(u, "application/json", strings.NewReader(string(b)))
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return nil
	}
	get := func(u string) error {
		resp, err := client.Get(u)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return nil
	}
	switch ch.Type {
	case "bark":
		u := strings.TrimRight(ch.URL, "/")
		if u == "" {
			u = "https://api.day.app"
		}
		return get(fmt.Sprintf("%s/%s/%s?group=签到中心", u, url.PathEscape(title), url.PathEscape(content)))
	case "serverchan":
		token := ch.Token
		if token == "" {
			token = strings.TrimPrefix(ch.URL, "https://sctapi.ftqq.com/")
			token = strings.TrimSuffix(token, ".send")
		}
		return get(fmt.Sprintf("https://sctapi.ftqq.com/%s.send?title=%s&desp=%s", token, url.QueryEscape(title), url.QueryEscape(content)))
	case "dingtalk":
		return post(ch.URL, map[string]interface{}{
			"msgtype": "text",
			"text":    map[string]string{"content": title + "\n" + content},
		})
	case "feishu":
		return post(ch.URL, map[string]interface{}{
			"msg_type": "text",
			"content":  map[string]string{"text": title + "\n" + content},
		})
	case "telegram":
		token := ch.Token
		u := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", token)
		return post(u, map[string]string{"chat_id": ch.Chat, "text": title + "\n" + content})
	default:
		return post(ch.URL, map[string]string{"title": title, "content": content, "text": title + "\n" + content})
	}
}

// ---------------- 调度 ----------------

func (s *Store) tick() {
	now := time.Now()
	s.mu.Lock()
	var due []*Task
	for _, t := range s.state.Tasks {
		if !t.Enabled || t.Schedule.Mode == "" || t.Schedule.Mode == "manual" {
			continue
		}
		if t.NextRun == "" {
			t.NextRun = fmtTime(t.nextRun(now))
			continue
		}
		nr, err := parseTime(t.NextRun)
		if err != nil {
			t.NextRun = fmtTime(t.nextRun(now))
			continue
		}
		if !now.Before(nr) {
			due = append(due, t)
			t.NextRun = fmtTime(t.nextRun(now.Add(time.Minute)))
		}
	}
	s.saveLocked()
	s.mu.Unlock()

	if len(due) == 0 {
		return
	}
	var wg sync.WaitGroup
	var entries []LogEntry
	var emu sync.Mutex
	for _, t := range due {
		s.mu.Lock()
		if s.running[t.ID] {
			s.mu.Unlock()
			continue
		}
		s.running[t.ID] = true
		s.mu.Unlock()
		wg.Add(1)
		go func(task *Task) {
			defer wg.Done()
			e := s.execTask(task, "定时")
			for i := 0; i < task.Retry && !e.OK; i++ {
				time.Sleep(5 * time.Second)
				e = s.execTask(task, "定时-重试")
			}
			emu.Lock()
			entries = append(entries, e)
			emu.Unlock()
			s.mu.Lock()
			delete(s.running, task.ID)
			s.mu.Unlock()
		}(t)
	}
	wg.Wait()
	s.notifyIfNeeded(entries)
}

func (s *Store) scheduler() {
	for {
		next := time.Now().Truncate(15 * time.Second).Add(15 * time.Second)
		time.Sleep(time.Until(next))
		s.tick()
	}
}

// ---------------- HTTP API ----------------

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func errJSON(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]interface{}{"ok": false, "error": msg})
}

// ---------------- 版本检查 ----------------

func versionParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	out := []int{}
	for _, p := range strings.Split(v, ".") {
		n := 0
		for _, r := range p {
			if r >= '0' && r <= '9' {
				n = n*10 + int(r-'0')
			}
		}
		out = append(out, n)
	}
	return out
}

func compareVersion(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < 4; i++ {
		x, y := 0, 0
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x > y {
			return 1
		}
		if x < y {
			return -1
		}
	}
	return 0
}

func resolveLatest(src string) (latest, dlURL, note string, err error) {
	client := &http.Client{Timeout: 20 * time.Second}
	lower := strings.ToLower(src)
	switch {
	case strings.HasSuffix(lower, ".json"):
		resp, e := client.Get(src)
		if e != nil {
			return "", "", "", fmt.Errorf("读取 version.json 失败: %v", e)
		}
		defer resp.Body.Close()
		var v struct {
			Version string `json:"version"`
			URL     string `json:"url"`
			Note    string `json:"note"`
		}
		if e := json.NewDecoder(resp.Body).Decode(&v); e != nil {
			return "", "", "", fmt.Errorf("version.json 格式不正确: %v", e)
		}
		return v.Version, v.URL, v.Note, nil
	case strings.Contains(lower, "github.com"):
		p := src
		if i := strings.Index(lower, "github.com/"); i >= 0 {
			p = src[i+len("github.com/"):]
		}
		segs := strings.Split(strings.Trim(p, "/"), "/")
		if len(segs) < 2 || segs[1] == "" {
			return "", "", "", fmt.Errorf("仓库地址格式应为 https://github.com/用户名/仓库名")
		}
		api := "https://api.github.com/repos/" + segs[0] + "/" + segs[1] + "/releases/latest"
		req, _ := http.NewRequest(http.MethodGet, api, nil)
		req.Header.Set("User-Agent", "signcenter")
		req.Header.Set("Accept", "application/vnd.github+json")
		resp, e := client.Do(req)
		if e != nil {
			return "", "", "", fmt.Errorf("访问 GitHub 失败: %v", e)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return "", "", "", fmt.Errorf("GitHub 返回 HTTP %d（仓库需公开且已有 Release）", resp.StatusCode)
		}
		var rel struct {
			TagName string `json:"tag_name"`
			Body    string `json:"body"`
			Assets  []struct {
				Name string `json:"name"`
				URL  string `json:"browser_download_url"`
			} `json:"assets"`
		}
		if e := json.NewDecoder(resp.Body).Decode(&rel); e != nil {
			return "", "", "", fmt.Errorf("解析 Release 失败: %v", e)
		}
		latest = strings.TrimPrefix(rel.TagName, "v")
		note = rel.Body
		for _, a := range rel.Assets {
			if strings.HasSuffix(strings.ToLower(a.Name), ".fpk") {
				dlURL = a.URL
				break
			}
		}
		if dlURL == "" && len(rel.Assets) > 0 {
			dlURL = rel.Assets[0].URL
		}
		return latest, dlURL, note, nil
	}
	return "", "", "", fmt.Errorf("更新源格式不认识：请填 GitHub 仓库地址或 version.json 链接")
}

func updateCheckHandler(s *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		src := strings.TrimSpace(s.state.Settings.UpdateSource)
		s.mu.Unlock()
		if src == "" {
			errJSON(w, 400, "请先填写更新源")
			return
		}
		latest, dlURL, note, err := resolveLatest(src)
		if err != nil {
			errJSON(w, 502, err.Error())
			return
		}
		if latest == "" {
			errJSON(w, 502, "更新源未提供版本号")
			return
		}
		writeJSON(w, 200, map[string]interface{}{
			"ok":        true,
			"current":   appVersion,
			"latest":    latest,
			"hasUpdate": compareVersion(appVersion, latest) < 0,
			"url":       dlURL,
			"note":      note,
			"source":    src,
		})
	}
}

// ---------------- 应用内更新：下载到 NAS、尝试安装 ----------------

type updateJob struct {
	Running   bool   `json:"running"`
	Stage     string `json:"stage"`
	Version   string `json:"version"`
	Total     int64  `json:"total"`
	Done      int64  `json:"done"`
	Path      string `json:"path"`
	Source    string `json:"source"`
	Message   string `json:"message"`
	Error     string `json:"error"`
	UpdatedAt string `json:"updatedAt"`
}

var (
	updLock sync.Mutex
	updJob  = updateJob{Stage: "idle", Message: "尚未下载"}
)

func setJob(fn func(*updateJob)) {
	updLock.Lock()
	fn(&updJob)
	updJob.UpdatedAt = time.Now().Format("15:04:05")
	updLock.Unlock()
}

func jobSnapshot() updateJob {
	updLock.Lock()
	defer updLock.Unlock()
	return updJob
}

func downloadUpdate(s *Store, dlURL, version string) {
	dir := filepath.Join(filepath.Dir(s.file), "update")
	if err := os.MkdirAll(dir, 0755); err != nil {
		setJob(func(j *updateJob) {
			j.Running = false
			j.Stage = "error"
			j.Error = "创建下载目录失败: " + err.Error()
		})
		return
	}
	name := "com.yl.signcenter.fpk"
	if version != "" {
		name = "com.yl.signcenter-" + strings.ReplaceAll(version, "/", "_") + ".fpk"
	}
	dst := filepath.Join(dir, name)
	tmp := dst + ".part"

	client := &http.Client{Timeout: 15 * time.Minute}
	req, err := http.NewRequest(http.MethodGet, dlURL, nil)
	if err != nil {
		setJob(func(j *updateJob) {
			j.Running = false
			j.Stage = "error"
			j.Error = "下载地址无效: " + err.Error()
		})
		return
	}
	req.Header.Set("User-Agent", "signcenter")
	resp, err := client.Do(req)
	if err != nil {
		setJob(func(j *updateJob) {
			j.Running = false
			j.Stage = "error"
			j.Error = "连接下载地址失败: " + err.Error()
		})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		setJob(func(j *updateJob) {
			j.Running = false
			j.Stage = "error"
			j.Error = fmt.Sprintf("下载失败，HTTP %d", resp.StatusCode)
		})
		return
	}
	f, err := os.Create(tmp)
	if err != nil {
		setJob(func(j *updateJob) {
			j.Running = false
			j.Stage = "error"
			j.Error = "写入文件失败: " + err.Error()
		})
		return
	}
	total := resp.ContentLength
	setJob(func(j *updateJob) { j.Total = total; j.Done = 0 })
	buf := make([]byte, 128*1024)
	var done int64
	last := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				os.Remove(tmp)
				setJob(func(j *updateJob) {
					j.Running = false
					j.Stage = "error"
					j.Error = "写入文件失败: " + werr.Error()
				})
				return
			}
			done += int64(n)
			if time.Since(last) > 300*time.Millisecond {
				last = time.Now()
				setJob(func(j *updateJob) { j.Done = done })
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(tmp)
			setJob(func(j *updateJob) {
				j.Running = false
				j.Stage = "error"
				j.Done = done
				j.Error = "下载中断: " + rerr.Error()
			})
			return
		}
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		setJob(func(j *updateJob) {
			j.Running = false
			j.Stage = "error"
			j.Error = "保存文件失败: " + err.Error()
		})
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		setJob(func(j *updateJob) { j.Running = false; j.Stage = "error"; j.Error = "重命名失败: " + err.Error() })
		return
	}
	setJob(func(j *updateJob) {
		j.Running = false
		j.Stage = "downloaded"
		j.Done = done
		j.Total = total
		j.Path = dst
		j.Source = dlURL
		j.Message = "安装包已下载到 NAS"
		j.Error = ""
	})
	// 旧版本的安装包没有保留价值，直接清掉
	pruneUpdateDir(dir, version)
	log.Printf("更新包已下载: %s (%d bytes)", dst, done)
}

// ---------------- 磁盘清理 ----------------

// pruneUpdateDir 最多保留两个安装包：当前版本对应的、以及最新下载的那个（可能是待安装的新版），其余删除。
func pruneUpdateDir(dir, keepVersion string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		name string
		mod  time.Time
	}
	var files []item
	for _, e := range ents {
		full := filepath.Join(dir, e.Name())
		if e.IsDir() {
			_ = os.RemoveAll(full)
			continue
		}
		// 中断的下载临时文件没有保留价值
		if strings.HasSuffix(e.Name(), ".part") || strings.HasSuffix(e.Name(), ".tmp") {
			_ = os.Remove(full)
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, item{name: e.Name(), mod: info.ModTime()})
	}
	if len(files) <= 1 {
		return
	}
	keepVer, keepNew := -1, -1
	if keepVersion != "" {
		for i, f := range files {
			if strings.Contains(f.name, keepVersion) && (keepVer < 0 || f.mod.After(files[keepVer].mod)) {
				keepVer = i
			}
		}
	}
	for i := range files {
		if keepNew < 0 || files[i].mod.After(files[keepNew].mod) {
			keepNew = i
		}
	}
	for i, f := range files {
		if i == keepVer || i == keepNew {
			continue
		}
		_ = os.Remove(filepath.Join(dir, f.name))
	}
}

// cleanupAppArtifacts 清掉热更新留下的 .old 备份和临时 .new；能跑到这里说明新进程已经起来了。
func cleanupAppArtifacts() {
	dest := updateAppDest()
	if dest == "" {
		return
	}
	ents, err := os.ReadDir(dest)
	if err != nil {
		return
	}
	for _, e := range ents {
		n := e.Name()
		if strings.HasSuffix(n, ".old") || strings.HasSuffix(n, ".new") {
			_ = os.Remove(filepath.Join(dest, n))
		}
	}
}

// trimFileTail 文件超过 max 时只保留末尾 keep 字节，避免日志无限增长。
func trimFileTail(path string, max, keep int64) {
	st, err := os.Stat(path)
	if err != nil || st.Size() <= max {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	off := st.Size() - keep
	if off < 0 {
		off = 0
	}
	buf := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil {
		return
	}
	_ = os.WriteFile(path, buf, 0644)
}

// pkgVarDir 与 scheduleSelfRestart 使用同一套规则定位应用数据（VAR）目录。
func pkgVarDir(dataDir string) string {
	if v := os.Getenv("TRIM_PKGVAR"); v != "" {
		return v
	}
	if filepath.Base(dataDir) == "data" {
		return filepath.Dir(dataDir)
	}
	return dataDir
}

// fnOS 的 trim-cli 通常在 /usr/trim/bin，而应用由 cmd/main 拉起时 PATH 很干净，
// 所以除了 PATH 之外还要按固定目录找一遍。
var trimBinDirs = []string{
	"/usr/trim/bin",
	"/usr/trim/sbin",
	"/usr/trim",
	"/usr/local/bin",
	"/usr/bin",
	"/bin",
	"/usr/sbin",
	"/sbin",
}

func existsExec(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func findInstaller() (string, string) {
	for _, n := range []string{"trim-cli", "appcenter-cli"} {
		if p, err := exec.LookPath(n); err == nil {
			return n, p
		}
		for _, d := range trimBinDirs {
			p := filepath.Join(d, n)
			if existsExec(p) {
				return n, p
			}
		}
	}
	return "", ""
}

func manualInstallCommand(fp string) string {
	n, p := findInstaller()
	if p == "" {
		return "PATH=$PATH:/usr/trim/bin trim-cli app install-fpk '" + fp + "' --yes"
	}
	if n == "trim-cli" {
		return "sudo " + p + " app install-fpk '" + fp + "' --yes"
	}
	return "sudo " + p + " install-fpk '" + fp + "'"
}

// diskAppVersion 直接运行安装目录里的二进制，读它自报的版本。
// 用来判断「安装命令说成功了」之后文件到底换没换。
func diskAppVersion() string {
	dest := updateAppDest()
	if dest == "" {
		return ""
	}
	bin := "signcenter-amd64"
	if runtime.GOARCH == "arm64" {
		bin = "signcenter-arm64"
	}
	p := filepath.Join(dest, bin)
	if !existsExec(p) {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, p, "-version").CombinedOutput()
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(out))
	if i := strings.Index(s, "v"); i >= 0 {
		return strings.TrimSpace(s[i+1:])
	}
	return ""
}

func tryInstall(fp string) (bool, string) {
	var cands [][]string
	seen := map[string]bool{}
	add := func(args ...string) {
		k := strings.Join(args, "\x00")
		if seen[k] || args[0] == "" {
			return
		}
		seen[k] = true
		cands = append(cands, args)
	}

	for _, n := range []string{"trim-cli", "appcenter-cli"} {
		if p, err := exec.LookPath(n); err == nil {
			if n == "trim-cli" {
				add(p, "app", "install-fpk", fp, "--yes")
				add(p, "app", "install-fpk", fp)
			} else {
				add(p, "install-fpk", fp)
			}
		}
		for _, d := range trimBinDirs {
			p := filepath.Join(d, n)
			if !existsExec(p) {
				continue
			}
			if n == "trim-cli" {
				add(p, "app", "install-fpk", fp, "--yes")
				add(p, "app", "install-fpk", fp)
			} else {
				add(p, "install-fpk", fp)
			}
		}
	}
	// 非 root 时再试 sudo 免密
	if os.Geteuid() != 0 {
		if sudo, err := exec.LookPath("sudo"); err == nil {
			if n, p := findInstaller(); p != "" {
				if n == "trim-cli" {
					add(sudo, "-n", p, "app", "install-fpk", fp, "--yes")
				} else {
					add(sudo, "-n", p, "install-fpk", fp)
				}
			}
		}
	}
	// 最后兜底：走 shell 并临时补 PATH
	add("/bin/sh", "-c", "PATH=$PATH:/usr/trim/bin:/usr/trim/sbin trim-cli app install-fpk '"+fp+"' --yes")

	envPath := "PATH=" + strings.Join(trimBinDirs, ":") + ":" + os.Getenv("PATH")
	var outs []string
	for _, c := range cands {
		ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
		cmd := exec.CommandContext(ctx, c[0], c[1:]...)
		cmd.Env = append(os.Environ(), envPath)
		out, err := cmd.CombinedOutput()
		cancel()
		txt := strings.TrimSpace(string(out))
		if err == nil {
			if txt == "" {
				txt = "安装命令执行成功"
			}
			return true, txt
		}
		if txt == "" {
			txt = err.Error()
		}
		outs = append(outs, strings.Join(c, " ")+"\n"+txt)
	}
	if len(outs) == 0 {
		return false, "系统里找不到 trim-cli / appcenter-cli（已查 /usr/trim/bin 等目录），请在 SSH 里执行页面给出的命令"
	}
	return false, strings.Join(outs, "\n\n")
}

// ---------------- 热更新：直接替换二进制，跳过应用中心重装 ----------------

func updateAppDest() string {
	if d := os.Getenv("TRIM_APPDEST"); d != "" {
		return d
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return ""
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func manifestKV(text string) map[string]string {
	kv := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.Index(line, "="); i > 0 {
			kv[strings.TrimSpace(line[:i])] = strings.TrimSpace(line[i+1:])
		}
	}
	return kv
}

// hotUpdate 校验 fpk 并把当前架构的二进制换到安装目录，返回新版本号。
func hotUpdate(fp string) (string, error) {
	f, err := os.Open(fp)
	if err != nil {
		return "", fmt.Errorf("打开安装包失败: %v", err)
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("安装包格式不正确: %v", err)
	}
	tr := tar.NewReader(gr)
	var manifestText string
	var appTgz []byte
	for {
		h, herr := tr.Next()
		if herr == io.EOF {
			break
		}
		if herr != nil {
			return "", fmt.Errorf("读取安装包失败: %v", herr)
		}
		switch h.Name {
		case "manifest":
			b, _ := io.ReadAll(tr)
			manifestText = string(b)
		case "app.tgz":
			b, _ := io.ReadAll(tr)
			appTgz = b
		}
	}
	kv := manifestKV(manifestText)
	if kv["appname"] != "com.yl.signcenter" {
		return "", fmt.Errorf("安装包应用标识不匹配（%s），已中止", kv["appname"])
	}
	if len(appTgz) == 0 {
		return "", fmt.Errorf("安装包内缺少 app.tgz")
	}

	bin := "signcenter-amd64"
	if runtime.GOARCH == "arm64" {
		bin = "signcenter-arm64"
	}
	ir, err := gzip.NewReader(bytes.NewReader(appTgz))
	if err != nil {
		return "", fmt.Errorf("读取 app.tgz 失败: %v", err)
	}
	itr := tar.NewReader(ir)
	var binData []byte
	for {
		h, herr := itr.Next()
		if herr == io.EOF {
			break
		}
		if herr != nil {
			return "", fmt.Errorf("读取 app.tgz 失败: %v", herr)
		}
		if h.Name == bin {
			b, _ := io.ReadAll(itr)
			binData = b
			break
		}
	}
	if len(binData) == 0 {
		return "", fmt.Errorf("安装包内缺少二进制 %s", bin)
	}

	dest := updateAppDest()
	if dest == "" {
		return "", fmt.Errorf("拿不到应用安装目录")
	}
	target := filepath.Join(dest, bin)
	tmp := target + ".new"
	if err := os.WriteFile(tmp, binData, 0755); err != nil {
		return "", fmt.Errorf("写入新版本失败: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	out, verr := exec.CommandContext(ctx, tmp, "-version").CombinedOutput()
	cancel()
	if verr != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("新版本无法执行: %v %s", verr, strings.TrimSpace(string(out)))
	}
	want := "v" + kv["version"]
	if !strings.Contains(string(out), want) {
		os.Remove(tmp)
		return "", fmt.Errorf("新版本自检失败（期望 %s，实际 %s）", want, strings.TrimSpace(string(out)))
	}

	old := target + ".old"
	_ = os.Remove(old)
	if err := os.Rename(target, old); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("备份旧版本失败: %v", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Rename(old, target)
		os.Remove(tmp)
		return "", fmt.Errorf("替换新版本失败，已回滚: %v", err)
	}
	return kv["version"], nil
}

// scheduleSelfRestart 在后台等 1 秒后记录 PID 并 exec 新二进制，旧进程随后退出。
func scheduleSelfRestart(s *Store) {
	dest := updateAppDest()
	bin := "signcenter-amd64"
	if runtime.GOARCH == "arm64" {
		bin = "signcenter-arm64"
	}
	target := filepath.Join(dest, bin)
	if !existsExec(target) {
		return
	}
	pkvar := os.Getenv("TRIM_PKGVAR")
	if pkvar == "" {
		d := filepath.Dir(s.file)
		if filepath.Base(d) == "data" {
			pkvar = filepath.Dir(d)
		} else {
			pkvar = d
		}
	}
	pidFile := filepath.Join(pkvar, "app.pid")
	logFile := filepath.Join(pkvar, "info.log")
	args := []string{}
	for _, a := range os.Args[1:] {
		args = append(args, shellQuote(a))
	}
	inner := fmt.Sprintf("i=0; while kill -0 %d 2>/dev/null && [ $i -lt 60 ]; do sleep 1; i=$((i+1)); done; echo $$ > %s; exec %s %s >> %s 2>&1",
		os.Getpid(), shellQuote(pidFile), shellQuote(target), strings.Join(args, " "), shellQuote(logFile))
	cmd := exec.Command("/bin/sh", "-c", "nohup sh -c "+shellQuote(inner)+" >/dev/null 2>&1 &")
	_ = cmd.Start()
}

func isOfficialSource(src string) bool {
	return strings.HasPrefix(src, "https://github.com/H-YunLong/FnNas-QianDao/")
}

// ---------------- 自动更新 ----------------

func setAutoNote(s *Store, note string) {
	s.mu.Lock()
	s.state.Settings.AutoUpdateLast = time.Now().Format("2006-01-02 15:04")
	s.state.Settings.AutoUpdateNote = note
	s.saveLocked()
	s.mu.Unlock()
	log.Printf("自动更新: %s", note)
}

func runAutoUpdate(s *Store, src string) {
	latest, dlURL, _, err := resolveLatest(src)
	if err != nil {
		setAutoNote(s, "检查失败："+err.Error())
		return
	}
	if latest == "" {
		setAutoNote(s, "更新源没有提供版本号")
		return
	}
	if compareVersion(appVersion, latest) >= 0 {
		setAutoNote(s, "已是最新 v"+appVersion)
		return
	}
	if dlURL == "" {
		setAutoNote(s, "v"+latest+" 没有可下载的安装包")
		return
	}
	setJob(func(j *updateJob) {
		j.Running = true
		j.Stage = "downloading"
		j.Version = latest
		j.Source = dlURL
		j.Message = "自动更新：正在下载 v" + latest
		j.Error = ""
	})
	downloadUpdate(s, dlURL, latest)
	job := jobSnapshot()
	if job.Stage != "downloaded" {
		setAutoNote(s, "下载 v"+latest+" 失败："+job.Error)
		return
	}
	if !isOfficialSource(dlURL) {
		setAutoNote(s, "v"+latest+" 不是本仓库来源，已下载到本地，但不自动安装")
		return
	}
	ver, herr := hotUpdate(job.Path)
	if herr != nil {
		setAutoNote(s, "热更新到 v"+latest+" 失败："+herr.Error())
		return
	}
	setJob(func(jj *updateJob) {
		jj.Stage = "hotdone"
		jj.Version = ver
		jj.Message = "已自动热更新到 v" + ver + "，正在重启"
		jj.Error = ""
	})
	setAutoNote(s, "已自动升级到 v"+ver+"，正在重启")
	time.Sleep(300 * time.Millisecond)
	scheduleSelfRestart(s)
	time.Sleep(2 * time.Second)
	os.Exit(0)
}

func autoUpdateLoop(s *Store) {
	time.Sleep(2 * time.Minute)
	tk := time.NewTicker(10 * time.Minute)
	defer tk.Stop()
	for range tk.C {
		s.mu.Lock()
		enabled := s.state.Settings.AutoUpdate
		hours := s.state.Settings.AutoUpdateHours
		src := strings.TrimSpace(s.state.Settings.UpdateSource)
		last := s.state.Settings.AutoUpdateLast
		busy := len(s.running) > 0
		s.mu.Unlock()
		if !enabled || src == "" || busy {
			continue
		}
		if hours <= 0 {
			hours = 6
		}
		if last != "" {
			if t, e := time.ParseInLocation("2006-01-02 15:04", last, time.Local); e == nil {
				if time.Since(t) < time.Duration(hours)*time.Hour {
					continue
				}
			}
		}
		runAutoUpdate(s, src)
	}
}

// ---------------- 录制导入 ----------------

type recordItem struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
	Status  int               `json:"status"`
	Resp    string            `json:"resp"`
	Ts      int64             `json:"ts"`
}

type recordPayload struct {
	PageURL  string       `json:"pageUrl"`
	Cookie   string       `json:"cookie"`
	Requests []recordItem `json:"requests"`
}

// 回放时不能带的浏览器专属头
func headerBlocked(k string) bool {
	k = strings.ToLower(strings.TrimSpace(k))
	switch k {
	case "host", "content-length", "accept-encoding", "connection", "cookie",
		"sec-fetch-site", "sec-fetch-mode", "sec-fetch-dest", "sec-fetch-user",
		"priority", "dnt", "te", "upgrade-insecure-requests":
		return true
	}
	return strings.HasPrefix(k, "sec-ch-")
}

func siteHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	parts := strings.Split(h, ".")
	if len(parts) > 2 {
		return strings.Join(parts[len(parts)-2:], ".")
	}
	return h
}

func staticURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return true
	}
	switch strings.ToLower(filepath.Ext(u.Path)) {
	case ".js", ".css", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".svg", ".woff", ".woff2", ".ttf", ".mp4", ".mp3", ".map":
		return true
	}
	return false
}

func loginish(s string) bool {
	s = strings.ToLower(s)
	for _, k := range []string{"login", "signin", "sign-in", "passport", "auth", "session", "sso", "oauth", "captcha", "token"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

func checkinish(s string) bool {
	for _, k := range []string{"签到", "sign", "checkin", "check-in", "clockin", "clock-in", "attendance", "qiandao", "daily", "reward", "point"} {
		if strings.Contains(strings.ToLower(s), k) {
			return true
		}
	}
	return false
}

func stepFromRecord(it recordItem, name string) Step {
	keys := make([]string, 0, len(it.Headers))
	for k, v := range it.Headers {
		if v == "" || headerBlocked(k) {
			continue
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return strings.ToLower(keys[i]) < strings.ToLower(keys[j]) })
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+": "+it.Headers[k])
	}
	expect := ""
	if it.Status >= 400 {
		expect = strconv.Itoa(it.Status)
	}
	return Step{
		Name:         name,
		Method:       strings.ToUpper(it.Method),
		URL:          it.URL,
		Headers:      strings.Join(lines, "\n"),
		Body:         it.Body,
		Timeout:      20,
		ExpectStatus: expect,
	}
}

// 从录制到的请求里挑出「登录」和「签到」两次请求
func buildDraft(p recordPayload) (*Task, string) {
	host := siteHost(p.PageURL)
	cands := make([]recordItem, 0, len(p.Requests))
	for _, it := range p.Requests {
		if strings.TrimSpace(it.URL) == "" || staticURL(it.URL) {
			continue
		}
		if host != "" && siteHost(it.URL) != host {
			continue
		}
		if it.Method == "" {
			it.Method = "GET"
		}
		cands = append(cands, it)
	}
	if len(cands) == 0 {
		return nil, "没有识别到同站点的请求，请确认录制页和登录页是同一个网站"
	}

	// 签到请求：含签到关键词、非 GET、状态 2xx、越靠后越加分
	bestCheck, bestScore := 0, -100
	for i, it := range cands {
		txt := it.URL + " " + it.Body
		s := 0
		if checkinish(txt) {
			s += 6
		}
		if strings.ToUpper(it.Method) != "GET" {
			s += 2
		}
		if loginish(it.URL) {
			s -= 5
		}
		if it.Status >= 200 && it.Status < 300 {
			s++
		}
		if i == len(cands)-1 {
			s++
		}
		if s > bestScore {
			bestScore, bestCheck = s, i
		}
	}

	// 登录请求：签到之前、URL 像登录接口的最后一个
	loginIdx := -1
	for i := 0; i < bestCheck; i++ {
		if loginish(cands[i].URL) {
			loginIdx = i
		}
	}

	// 签到请求体里如果带着页面上的动态字段（formhash/csrf），把之前取到它的那次 GET 也串进来
	prepIdx := -1
	if pairs := parseBodyParams(cands[bestCheck].Body); len(pairs) > 0 {
		for i := 0; i < bestCheck; i++ {
			if strings.ToUpper(cands[i].Method) != "GET" || cands[i].Resp == "" {
				continue
			}
			for _, v := range pairs {
				if len(v) >= 8 && strings.Contains(cands[i].Resp, v) {
					prepIdx = i
					break
				}
			}
		}
	}

	steps := []Step{}
	src := []recordItem{}
	note := "已按录制的请求生成任务"
	if loginIdx >= 0 && loginIdx != bestCheck {
		steps = append(steps, stepFromRecord(cands[loginIdx], "登录"))
		src = append(src, cands[loginIdx])
		note = "已生成「登录 + 签到」两步"
	} else {
		note = "只识别到签到请求，登录凭证放在 Cookie 字段里复用"
	}
	if prepIdx >= 0 && prepIdx != loginIdx {
		steps = append(steps, stepFromRecord(cands[prepIdx], "取页面隐藏字段"))
		src = append(src, cands[prepIdx])
		note = "已生成「打开页面取隐藏字段 + 签到」两步"
	}
	st := stepFromRecord(cands[bestCheck], "签到")
	st.AlreadyWords = "已经签到|已签到|签到成功|签到过了|请勿重复"
	steps = append(steps, st)
	src = append(src, cands[bestCheck])

	// 请求体里的隐藏字段如果来自先前响应，就改成 ${变量} 并自动加提取规则
	if got := autoTemplate(steps, src); len(got) > 0 {
		note += "，已自动提取隐藏字段：" + strings.Join(got, "、")
	}

	name := host
	if name == "" {
		name = "新站点"
	}
	t := &Task{
		Name:       name + " 签到",
		Site:       host,
		Enabled:    true,
		Steps:      steps,
		CookieSeed: normalizeCookie(p.Cookie),
		Retry:      1,
		NotifyOn:   "always",
		Schedule:   Schedule{Mode: "daily", Time: "08:00", Interval: 24, Cron: "0 8 * * *", Jitter: 60},
	}
	return t, note
}

// 解析浏览器「复制为 cURL」留下的命令
func curlTokens(s string) []string {
	var out []string
	var cur strings.Builder
	have := false
	var quote rune
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case quote == 0 && (c == ' ' || c == '\n' || c == '\t' || c == '\r'):
			if have {
				out = append(out, cur.String())
				cur.Reset()
				have = false
			}
		case c == '$' && i+1 < len(rs) && rs[i+1] == '\'' && quote == 0:
			// $'...' 语法，跳过 $
		case c == '\'' && quote != '"':
			if quote == '\'' {
				quote = 0
			} else if quote == 0 {
				quote = '\''
			}
			have = true
		case c == '"' && quote != '\'':
			if quote == '"' {
				quote = 0
			} else if quote == 0 {
				quote = '"'
			}
			have = true
		case c == '\\' && quote != '\'' && i+1 < len(rs):
			i++
			switch rs[i] {
			case 'n':
				cur.WriteRune('\n')
			case 't':
				cur.WriteRune('\t')
			case 'r':
				cur.WriteRune('\r')
			default:
				cur.WriteRune(rs[i])
			}
			have = true
		case c == '^' && i+1 < len(rs) && (rs[i+1] == '\n' || rs[i+1] == '\r'):
			i++
		default:
			cur.WriteRune(c)
			have = true
		}
	}
	if have {
		out = append(out, cur.String())
	}
	return out
}

func parseCurl(cmd string) (*recordPayload, error) {
	toks := curlTokens(strings.TrimSpace(cmd))
	p := &recordPayload{}
	item := recordItem{Headers: map[string]string{}}
	method, rawURL, data := "", "", ""
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		next := func() string {
			if i+1 < len(toks) {
				i++
				return toks[i]
			}
			return ""
		}
		switch t {
		case "-H", "--header":
			kv := next()
			if kv == "" {
				continue
			}
			if j := strings.Index(kv, ":"); j > 0 {
				k, v := strings.TrimSpace(kv[:j]), strings.TrimSpace(kv[j+1:])
				if strings.EqualFold(k, "cookie") {
					p.Cookie = v
				} else {
					item.Headers[k] = v
				}
			}
		case "-b", "--cookie":
			p.Cookie = next()
		case "-X", "--request":
			method = strings.ToUpper(next())
		case "-d", "--data", "--data-raw", "--data-binary", "--data-ascii", "--data-urlencode":
			data = next()
		case "--url":
			rawURL = next()
		default:
			if rawURL == "" && (strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://")) {
				rawURL = t
			}
		}
	}
	if rawURL == "" {
		return nil, fmt.Errorf("没有识别到 URL，请确认粘贴的是完整 curl 命令")
	}
	if method == "" {
		if data != "" {
			method = "POST"
		} else {
			method = "GET"
		}
	}
	item.Method, item.URL, item.Body, item.Status = method, rawURL, data, 200
	p.PageURL = rawURL
	p.Requests = []recordItem{item}
	return p, nil
}

// ---------------- HAR 导入 ----------------

type harFile struct {
	Log struct {
		Entries []struct {
			Request struct {
				Method   string                         `json:"method"`
				URL      string                         `json:"url"`
				Headers  []struct{ Name, Value string } `json:"headers"`
				PostData struct {
					Text string `json:"text"`
				} `json:"postData"`
			} `json:"request"`
			Response struct {
				Status  int `json:"status"`
				Content struct {
					Text     string `json:"text"`
					Encoding string `json:"encoding"`
				} `json:"content"`
			} `json:"response"`
		} `json:"entries"`
	} `json:"log"`
}

// 浏览器 Network 面板「全部另存为 .har」→ 录制的请求列表
func harToRecord(raw []byte) (*recordPayload, error) {
	var h harFile
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, fmt.Errorf("HAR 解析失败: " + err.Error())
	}
	if len(h.Log.Entries) == 0 {
		return nil, fmt.Errorf("HAR 里没有请求记录")
	}
	p := &recordPayload{}
	for _, e := range h.Log.Entries {
		if len(p.Requests) >= 300 {
			break
		}
		it := recordItem{Method: strings.ToUpper(e.Request.Method), URL: e.Request.URL, Status: e.Response.Status, Headers: map[string]string{}}
		for _, hd := range e.Request.Headers {
			k := strings.TrimSpace(hd.Name)
			if strings.EqualFold(k, "cookie") {
				if p.Cookie == "" {
					p.Cookie = hd.Value
				}
				continue
			}
			if k != "" {
				it.Headers[k] = hd.Value
			}
		}
		it.Body = e.Request.PostData.Text
		resp := e.Response.Content.Text
		if strings.EqualFold(e.Response.Content.Encoding, "base64") {
			if b, err := base64.StdEncoding.DecodeString(resp); err == nil {
				resp = string(b)
			}
		}
		if len(resp) > 1<<20 {
			resp = resp[:1<<20]
		}
		it.Resp = resp
		if p.PageURL == "" && (strings.Contains(strings.ToLower(it.URL), "sign") || strings.Contains(it.URL, "签到")) {
			p.PageURL = it.URL
		}
		p.Requests = append(p.Requests, it)
	}
	if p.PageURL == "" && len(p.Requests) > 0 {
		p.PageURL = p.Requests[0].URL
	}
	return p, nil
}

// 解析请求体里的键值（表单或 JSON 都认）
func parseBodyParams(body string) map[string]string {
	out := map[string]string{}
	b := strings.TrimSpace(body)
	if b == "" {
		return out
	}
	if strings.HasPrefix(b, "{") {
		var m map[string]interface{}
		if json.Unmarshal([]byte(b), &m) == nil {
			for k, v := range m {
				if s, ok := v.(string); ok {
					out[k] = s
				}
			}
		}
		return out
	}
	if vals, err := url.ParseQuery(b); err == nil {
		for k, v := range vals {
			if len(v) > 0 {
				out[k] = v[0]
			}
		}
	}
	return out
}

// 给隐藏字段（formhash/csrf/token）找一条能从页面里抓到它的正则
func pickExtractRegex(name, value, resp string) string {
	cands := []string{
		`(?i)` + regexp.QuoteMeta(name) + `["']?\s*[:=]\s*["']?([0-9A-Za-z_\-]{6,})`,
		`(?i)name\s*=\s*["']?` + regexp.QuoteMeta(name) + `["']?[^>]{0,120}?value\s*=\s*["']?([^"'\s>]+)`,
		`(?i)value\s*=\s*["']?([^"'\s>]+)["']?[^>]{0,120}?name\s*=\s*["']?` + regexp.QuoteMeta(name),
	}
	for _, c := range cands {
		re, err := regexp.Compile(c)
		if err != nil {
			continue
		}
		m := re.FindStringSubmatch(resp)
		if len(m) > 1 && strings.TrimSpace(m[1]) == value {
			return c
		}
	}
	return ""
}

func hasExtractRule(st Step, name string) bool {
	if strings.TrimSpace(st.ExtractName) == name {
		return true
	}
	for _, line := range strings.Split(st.ExtractMore, "\n") {
		if i := strings.Index(line, "|"); i > 0 && strings.TrimSpace(line[:i]) == name {
			return true
		}
	}
	return false
}

// 把「签到请求体里、来自前面响应页面」的动态值换成 ${变量}，并在前面步骤加提取规则
func autoTemplate(steps []Step, src []recordItem) []string {
	var got []string
	for j := 1; j < len(steps) && j < len(src); j++ {
		pairs := parseBodyParams(steps[j].Body)
		keys := make([]string, 0, len(pairs))
		for k := range pairs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := pairs[k]
			if len(v) < 8 || strings.Contains(v, "${") {
				continue
			}
			for i := 0; i < j; i++ {
				if !strings.Contains(src[i].Resp, v) {
					continue
				}
				pat := pickExtractRegex(k, v, src[i].Resp)
				if pat == "" || hasExtractRule(steps[i], k) {
					continue
				}
				if strings.TrimSpace(steps[i].ExtractName) == "" && strings.TrimSpace(steps[i].ExtractRegex) == "" {
					steps[i].ExtractName, steps[i].ExtractRegex = k, pat
				} else {
					steps[i].ExtractMore = strings.TrimSpace(steps[i].ExtractMore + "\n" + k + "|" + pat)
				}
				if strings.Contains(steps[j].Body, k+"="+v) {
					steps[j].Body = strings.Replace(steps[j].Body, k+"="+v, k+"=${"+k+"}", 1)
				} else if strings.Contains(steps[j].Body, `"`+k+`":"`+v+`"`) {
					steps[j].Body = strings.Replace(steps[j].Body, `"`+k+`":"`+v+`"`, `"`+k+`":"${`+k+`}"`, 1)
				}
				steps[j].Name = strings.TrimSpace(steps[j].Name)
				got = append(got, k)
				break
			}
		}
	}
	return got
}

func apiHandler(s *Store) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]interface{}{"ok": true, "version": appVersion})
	})

	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		var running []string
		for k := range s.running {
			running = append(running, k)
		}
		writeJSON(w, 200, map[string]interface{}{
			"ok":         true,
			"version":    appVersion,
			"changelog":  builtinChangeLog,
			"tasks":      s.state.Tasks,
			"logs":       s.state.Logs,
			"vars":       s.state.Vars,
			"settings":   s.state.Settings,
			"running":    running,
			"root":       os.Geteuid() == 0,
			"serverTime": time.Now().Format("2006-01-02 15:04:05"),
		})
	})

	mux.HandleFunc("/api/task/save", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			errJSON(w, 405, "method not allowed")
			return
		}
		var t Task
		if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
			errJSON(w, 400, "参数解析失败: "+err.Error())
			return
		}
		t.Name = strings.TrimSpace(t.Name)
		if t.Name == "" {
			errJSON(w, 400, "任务名称不能为空")
			return
		}
		if len(t.Steps) == 0 {
			errJSON(w, 400, "至少需要一个签到步骤")
			return
		}
		if t.NotifyOn == "" {
			t.NotifyOn = "always"
		}
		s.mu.Lock()
		if t.ID == "" {
			t.ID = fmt.Sprintf("t%d", time.Now().UnixNano())
			t.CreatedAt = time.Now().Format("2006-01-02 15:04:05")
			s.state.Tasks = append(s.state.Tasks, &t)
		} else {
			found := false
			for i, old := range s.state.Tasks {
				if old.ID == t.ID {
					if t.CreatedAt == "" {
						t.CreatedAt = old.CreatedAt
					}
					s.state.Tasks[i] = &t
					found = true
					break
				}
			}
			if !found {
				s.state.Tasks = append(s.state.Tasks, &t)
			}
		}
		t.NextRun = fmtTime(t.nextRun(time.Now()))
		s.saveLocked()
		s.mu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"ok": true, "task": t})
	})

	mux.HandleFunc("/api/task/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.mu.Lock()
		for i, t := range s.state.Tasks {
			if t.ID == req.ID {
				s.state.Tasks = append(s.state.Tasks[:i], s.state.Tasks[i+1:]...)
				break
			}
		}
		s.saveLocked()
		s.mu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/task/toggle", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.mu.Lock()
		for _, t := range s.state.Tasks {
			if t.ID == req.ID {
				t.Enabled = req.Enabled
				if req.Enabled {
					t.NextRun = fmtTime(t.nextRun(time.Now()))
				} else {
					t.NextRun = ""
				}
				break
			}
		}
		s.saveLocked()
		s.mu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/task/run", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.mu.Lock()
		var task *Task
		for _, t := range s.state.Tasks {
			if t.ID == req.ID {
				task = t
				break
			}
		}
		if task == nil || s.running[task.ID] {
			s.mu.Unlock()
			errJSON(w, 400, "任务不存在或正在执行")
			return
		}
		s.running[task.ID] = true
		s.mu.Unlock()
		entry := s.runTaskWithRetry(task, "手动")
		s.mu.Lock()
		delete(s.running, task.ID)
		s.mu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"ok": true, "entry": entry})
	})

	mux.HandleFunc("/api/task/runall", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		var tasks []*Task
		for _, t := range s.state.Tasks {
			if t.Enabled && !s.running[t.ID] {
				s.running[t.ID] = true
				tasks = append(tasks, t)
			}
		}
		s.mu.Unlock()
		if len(tasks) == 0 {
			errJSON(w, 400, "没有可执行的已启用任务")
			return
		}
		var wg sync.WaitGroup
		var entries []LogEntry
		var emu sync.Mutex
		for _, t := range tasks {
			wg.Add(1)
			go func(task *Task) {
				defer wg.Done()
				e := s.execTask(task, "一键执行")
				emu.Lock()
				entries = append(entries, e)
				emu.Unlock()
				s.mu.Lock()
				delete(s.running, task.ID)
				s.mu.Unlock()
			}(t)
		}
		wg.Wait()
		s.notifyIfNeeded(entries)
		writeJSON(w, 200, map[string]interface{}{"ok": true, "entries": entries})
	})

	mux.HandleFunc("/api/logs/clear", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.state.Logs = []LogEntry{}
		s.saveLocked()
		s.mu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/vars/save", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Vars map[string]string `json:"vars"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			errJSON(w, 400, "参数解析失败")
			return
		}
		clean := map[string]string{}
		for k, v := range req.Vars {
			k = strings.TrimSpace(k)
			if k != "" {
				clean[k] = v
			}
		}
		s.mu.Lock()
		s.state.Vars = clean
		s.saveLocked()
		s.mu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/settings/save", func(w http.ResponseWriter, r *http.Request) {
		var req Settings
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			errJSON(w, 400, "参数解析失败")
			return
		}
		if req.LogLimit <= 0 {
			req.LogLimit = 500
		}
		if req.LogLimit > 5000 {
			req.LogLimit = 5000
		}
		if req.AutoUpdateHours <= 0 {
			req.AutoUpdateHours = 6
		}
		if req.AutoUpdateHours > 168 {
			req.AutoUpdateHours = 168
		}
		s.mu.Lock()
		s.state.Settings = req
		if len(s.state.Logs) > req.LogLimit {
			s.state.Logs = s.state.Logs[:req.LogLimit]
		}
		s.saveLocked()
		s.mu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/notify/test", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		channels := append([]Channel{}, s.state.Settings.Channels...)
		s.mu.Unlock()
		var errs []string
		count := 0
		for _, ch := range channels {
			if !ch.Enabled {
				continue
			}
			count++
			if err := sendChannel(ch, "签到中心 测试消息", "这是一条测试通知，收到即说明渠道配置正确。"); err != nil {
				errs = append(errs, ch.Name+": "+err.Error())
			}
		}
		if count == 0 {
			errJSON(w, 400, "没有已启用的通知渠道")
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": len(errs) == 0, "count": count, "errors": errs})
	})

	mux.HandleFunc("/api/update/check", updateCheckHandler(s))

	mux.HandleFunc("/api/update/download", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			URL     string `json:"url"`
			Version string `json:"version"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			errJSON(w, 400, "参数解析失败")
			return
		}
		u := strings.TrimSpace(req.URL)
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			errJSON(w, 400, "下载地址无效，请先点“检查更新”")
			return
		}
		if jobSnapshot().Running {
			errJSON(w, 409, "已有下载任务在进行，请稍候")
			return
		}
		setJob(func(j *updateJob) {
			j.Running = true
			j.Stage = "downloading"
			j.Version = req.Version
			j.Done = 0
			j.Total = 0
			j.Path = ""
			j.Error = ""
			j.Message = "正在下载到 NAS"
		})
		go downloadUpdate(s, u, req.Version)
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	mux.HandleFunc("/api/update/status", func(w http.ResponseWriter, r *http.Request) {
		j := jobSnapshot()
		resp := map[string]interface{}{"ok": true, "job": j}
		if j.Path != "" {
			resp["command"] = manualInstallCommand(j.Path)
		}
		if n, p := findInstaller(); p != "" {
			resp["installer"] = n
			resp["installerPath"] = p
		}
		resp["hotAllowed"] = isOfficialSource(j.Source)
		writeJSON(w, 200, resp)
	})

	mux.HandleFunc("/api/update/install", func(w http.ResponseWriter, r *http.Request) {
		j := jobSnapshot()
		if j.Running {
			errJSON(w, 409, "正在下载，请稍候")
			return
		}
		if j.Path == "" {
			errJSON(w, 400, "还没有下载安装包，请先点“下载到 NAS”")
			return
		}
		if _, err := os.Stat(j.Path); err != nil {
			errJSON(w, 400, "安装包不存在，请重新下载")
			return
		}
		setJob(func(jj *updateJob) {
			jj.Stage = "installing"
			jj.Message = "正在调用应用中心安装…"
			jj.Error = ""
		})
		fp := j.Path
		want := j.Version
		go func() {
			ok, out := tryInstall(fp)
			if !ok {
				setJob(func(jj *updateJob) {
					jj.Stage = "manual"
					jj.Message = "自动安装未成功，请用下面的命令手动安装"
					jj.Error = out
				})
				return
			}
			// 关键字：安装命令退出码为 0 不代表文件真的换了，直接跑一遍磁盘上的二进制确认
			setJob(func(jj *updateJob) {
				jj.Stage = "installcheck"
				jj.Message = "安装命令执行成功，正在核对磁盘上的程序版本…"
				jj.Error = out
			})
			time.Sleep(3 * time.Second)
			disk := diskAppVersion()
			if disk == "" {
				setJob(func(jj *updateJob) {
					jj.Stage = "installed"
					jj.Message = "安装命令执行成功，但读不到磁盘版本，正在重启试试"
					jj.Error = out
				})
				scheduleSelfRestart(s)
				time.Sleep(2 * time.Second)
				os.Exit(0)
				return
			}
			if disk == want || disk != appVersion {
				// 磁盘已经是新版本，但当前进程还是旧的：自己完成重启，让新文件真正跑起来
				setJob(func(jj *updateJob) {
					jj.Stage = "installed"
					jj.Message = "已安装 v" + disk + "，正在重启切换到新版本"
					jj.Error = out
				})
				scheduleSelfRestart(s)
				time.Sleep(2 * time.Second)
				os.Exit(0)
				return
			}
			// 磁盘还是旧版本：安装器没有替换文件（常见于未签名包被应用中心放过），改走热更新
			setJob(func(jj *updateJob) {
				jj.Stage = "installnoop"
				jj.Message = "安装命令返回成功，但磁盘上仍是 v" + disk + "，已自动改用热更新…"
				jj.Error = out
			})
			ver, herr := hotUpdate(fp)
			if herr != nil {
				setJob(func(jj *updateJob) {
					jj.Stage = "manual"
					jj.Message = "自动安装未生效，热更新也失败"
					jj.Error = strings.TrimSpace(out + "\n热更新: " + herr.Error())
				})
				return
			}
			setJob(func(jj *updateJob) {
				jj.Stage = "hotdone"
				jj.Message = "已热更新到 v" + ver + "，正在重启"
				jj.Version = ver
				jj.Error = ""
			})
			time.Sleep(300 * time.Millisecond)
			scheduleSelfRestart(s)
			time.Sleep(2 * time.Second)
			os.Exit(0)
		}()
		writeJSON(w, 200, map[string]interface{}{"ok": true, "started": true})
	})

	mux.HandleFunc("/api/update/hot", func(w http.ResponseWriter, r *http.Request) {
		j := jobSnapshot()
		if j.Running {
			errJSON(w, 409, "正在下载，请稍候")
			return
		}
		if j.Path == "" {
			errJSON(w, 400, "还没有下载安装包，请先点“下载到 NAS”")
			return
		}
		if _, err := os.Stat(j.Path); err != nil {
			errJSON(w, 400, "安装包不存在，请重新下载")
			return
		}
		if !isOfficialSource(j.Source) {
			errJSON(w, 400, "热更新只接受本仓库 Release 的安装包，当前来源不受信任")
			return
		}
		setJob(func(jj *updateJob) {
			jj.Stage = "hotchecking"
			jj.Message = "正在校验并替换程序文件…"
			jj.Error = ""
		})
		go func() {
			ver, err := hotUpdate(j.Path)
			if err != nil {
				setJob(func(jj *updateJob) {
					jj.Stage = "error"
					jj.Error = err.Error()
					jj.Message = "热更新失败，程序未改动"
				})
				return
			}
			setJob(func(jj *updateJob) {
				jj.Stage = "hotdone"
				jj.Message = "已热更新到 v" + ver + "，正在重启"
				jj.Error = ""
			})
			time.Sleep(300 * time.Millisecond)
			scheduleSelfRestart(s)
			time.Sleep(2 * time.Second)
			os.Exit(0)
		}()
		writeJSON(w, 200, map[string]interface{}{"ok": true, "started": true})
	})

	mux.HandleFunc("/api/record/draft", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			errJSON(w, 405, "method not allowed")
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		raw := strings.TrimSpace(string(body))
		var wrapper struct {
			Raw string `json:"raw"`
		}
		if json.Unmarshal(body, &wrapper) == nil && strings.TrimSpace(wrapper.Raw) != "" {
			raw = strings.TrimSpace(wrapper.Raw)
		}
		if raw == "" {
			errJSON(w, 400, "没有收到录制内容")
			return
		}
		var p recordPayload
		lowerRaw := strings.ToLower(raw)
		if strings.HasPrefix(raw, "{") && strings.Contains(lowerRaw, `"entries"`) && strings.Contains(lowerRaw, `"log"`) {
			pp, err := harToRecord([]byte(raw))
			if err != nil {
				errJSON(w, 400, err.Error())
				return
			}
			p = *pp
		} else if strings.HasPrefix(raw, "{") {
			if err := json.Unmarshal([]byte(raw), &p); err != nil {
				errJSON(w, 400, "录制数据解析失败: "+err.Error())
				return
			}
		} else if strings.Contains(strings.ToLower(raw), "curl") || strings.Contains(raw, "-H ") {
			pp, err := parseCurl(raw)
			if err != nil {
				errJSON(w, 400, err.Error())
				return
			}
			p = *pp
		} else {
			errJSON(w, 400, "无法识别的内容：请粘贴录制结果、浏览器导出的 .har，或「复制为 cURL」的命令")
			return
		}
		task, note := buildDraft(p)
		if task == nil {
			errJSON(w, 422, note)
			return
		}
		writeJSON(w, 200, map[string]interface{}{"ok": true, "task": task, "note": note})
	})

	mux.HandleFunc("/api/export", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		b, _ := json.MarshalIndent(s.state, "", "  ")
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=signcenter-backup.json")
		_, _ = w.Write(b)
	})

	mux.HandleFunc("/api/import", func(w http.ResponseWriter, r *http.Request) {
		var st State
		if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
			errJSON(w, 400, "备份文件格式不正确")
			return
		}
		s.mu.Lock()
		s.state.Tasks = st.Tasks
		if st.Vars != nil {
			s.state.Vars = st.Vars
		}
		if len(st.Settings.Channels) > 0 || st.Settings.LogLimit > 0 {
			if st.Settings.LogLimit <= 0 {
				st.Settings.LogLimit = 500
			}
			s.state.Settings = st.Settings
		}
		if st.Logs != nil {
			s.state.Logs = st.Logs
		}
		for _, t := range s.state.Tasks {
			t.NextRun = fmtTime(t.nextRun(time.Now()))
		}
		s.saveLocked()
		s.mu.Unlock()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	})

	return mux
}

// ---------------- main ----------------

func main() {
	var dataDir string
	var port int
	var showVer bool
	flag.StringVar(&dataDir, "data", "", "数据目录")
	flag.IntVar(&port, "port", defaultPort, "监听端口")
	flag.BoolVar(&showVer, "version", false, "显示版本")
	flag.Parse()

	if showVer {
		fmt.Println("签到中心 v" + appVersion)
		return
	}
	if dataDir == "" {
		dataDir = os.Getenv("TRIM_PKGVAR")
	}
	if dataDir == "" {
		dataDir = "data"
	}
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		log.Fatalf("创建数据目录失败: %v", err)
	}
	// 启动即清理：旧安装包、热更新备份、超大的重启日志
	pruneUpdateDir(filepath.Join(dataDir, "update"), appVersion)
	cleanupAppArtifacts()
	trimFileTail(filepath.Join(pkgVarDir(dataDir), "info.log"), 1<<20, 200<<10)
	trimFileTail(filepath.Join(dataDir, "info.log"), 1<<20, 200<<10)
	if port <= 0 {
		port = defaultPort
	}

	log.SetFlags(log.LstdFlags)
	s := newStore(dataDir)
	go s.scheduler()
	go autoUpdateLoop(s)

	root := http.NewServeMux()
	root.Handle("/api/", apiHandler(s))
	root.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			http.NotFound(w, r)
			return
		}
		b, err := webFS.ReadFile("web/index.html")
		if err != nil {
			http.Error(w, "页面加载失败", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	})

	addr := fmt.Sprintf(":%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("端口 %d 被占用: %v", port, err)
	}

	srv := &http.Server{
		Handler:           root,
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT)
		<-ch
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	log.Printf("签到中心 v%s 启动，端口 %d，数据目录 %s", appVersion, port, dataDir)
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatalf("服务异常退出: %v", err)
	}
	_ = srv.Close()
}

