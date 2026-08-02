package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const version = "2.2.0"

const defaultConfigPath = "/etc/h2speed/servers.json"
const defaultCachePath = "/etc/h2speed/cache.json"

const serverAPI = "https://www.speedtest.net/api/js/servers?engine=js&https_functional=true&limit=100"

type Target struct {
	Name          string   `json:"name"`
	ServerID      int      `json:"server_id,omitempty"`
	ServerIDs     []int    `json:"server_ids,omitempty"`
	AutoNearest   bool     `json:"auto_nearest,omitempty"`
	CountryCode   string   `json:"country_code,omitempty"`
	Sponsors      []string `json:"sponsors,omitempty"`
	Latitude      *float64 `json:"latitude,omitempty"`
	Longitude     *float64 `json:"longitude,omitempty"`
	MaxCandidates int      `json:"max_candidates,omitempty"`
}

type ServerInfo struct {
	ID       int
	Name     string
	Country  string
	CC       string
	Sponsor  string
	Host     string
	Distance float64
}

func (s *ServerInfo) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID       json.RawMessage `json:"id"`
		Name     string          `json:"name"`
		Country  string          `json:"country"`
		CC       string          `json:"cc"`
		Sponsor  string          `json:"sponsor"`
		Host     string          `json:"host"`
		Distance json.RawMessage `json:"distance"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Name, s.Country, s.CC, s.Sponsor, s.Host = raw.Name, raw.Country, raw.CC, raw.Sponsor, raw.Host
	s.ID = parseJSONInt(raw.ID)
	s.Distance = parseJSONFloat(raw.Distance)
	return nil
}

type Candidate struct {
	ID       int
	Name     string
	Sponsor  string
	Country  string
	CC       string
	Distance float64
	Source   string
}

type SpeedtestJSON struct {
	Ping struct {
		Jitter  float64 `json:"jitter"`
		Latency float64 `json:"latency"`
	} `json:"ping"`
	Download struct {
		Bandwidth int64 `json:"bandwidth"`
	} `json:"download"`
	Upload struct {
		Bandwidth int64 `json:"bandwidth"`
	} `json:"upload"`
	PacketLoss *float64 `json:"packetLoss"`
	Server     struct {
		ID      int    `json:"id"`
		Name    string `json:"name"`
		Country string `json:"country"`
		Sponsor string `json:"sponsor"`
	} `json:"server"`
	Result struct {
		URL string `json:"url"`
	} `json:"result"`
}

type CacheEntry struct {
	ID        int       `json:"id"`
	Name      string    `json:"name,omitempty"`
	Sponsor   string    `json:"sponsor,omitempty"`
	Country   string    `json:"country,omitempty"`
	CC        string    `json:"cc,omitempty"`
	Distance  float64   `json:"distance,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ServerCache struct {
	Version int                   `json:"version"`
	Servers map[string]CacheEntry `json:"servers"`
}

type Result struct {
	Index        int
	Target       Target
	Candidate    Candidate
	ActualID     int
	ActualServer string
	PingMS       float64
	JitterMS     float64
	DownMbps     float64
	UpMbps       float64
	PacketLoss   *float64
	URL          string
	Duration     time.Duration
	Skipped      bool
	Err          error
}

type spinner struct {
	writer io.Writer
	done   chan struct{}
	wg     sync.WaitGroup
	active bool
	mu     sync.RWMutex
	text   string
}

type discovery struct {
	binary  string
	timeout time.Duration
	client  *http.Client
	mu      sync.Mutex
	cache   map[string][]ServerInfo
	errors  map[string]error
	nearby  []ServerInfo
	nearErr error
}

var defaultTargets = []Target{
	{
		Name:          "Viettel Việt Nam",
		AutoNearest:   true,
		CountryCode:   "VN",
		Sponsors:      []string{"Viettel"},
		ServerIDs:     []int{54811, 59917, 59919, 59916, 59934, 59935, 59932, 9903},
		MaxCandidates: 8,
	},
	{
		Name:          "FPT Việt Nam",
		AutoNearest:   true,
		CountryCode:   "VN",
		Sponsors:      []string{"FPT"},
		ServerIDs:     []int{2552, 44677, 2515},
		MaxCandidates: 8,
	},
	{
		Name:          "Singapore",
		AutoNearest:   true,
		CountryCode:   "SG",
		Latitude:      floatPtr(1.3521),
		Longitude:     floatPtr(103.8198),
		ServerIDs:     []int{5935},
		MaxCandidates: 6,
	},
	{
		Name:          "Đài Loan - Taipei",
		AutoNearest:   true,
		CountryCode:   "TW",
		Latitude:      floatPtr(25.0330),
		Longitude:     floatPtr(121.5654),
		ServerIDs:     []int{18445},
		MaxCandidates: 6,
	},
	{
		Name:          "Hong Kong",
		AutoNearest:   true,
		CountryCode:   "HK",
		Latitude:      floatPtr(22.3193),
		Longitude:     floatPtr(114.1694),
		ServerIDs:     []int{22126},
		MaxCandidates: 6,
	},
	{
		Name:          "Nhật Bản - Tokyo",
		AutoNearest:   true,
		CountryCode:   "JP",
		Latitude:      floatPtr(35.6762),
		Longitude:     floatPtr(139.6503),
		ServerIDs:     []int{50467},
		MaxCandidates: 6,
	},
	{
		Name:          "Mỹ - Los Angeles",
		AutoNearest:   true,
		CountryCode:   "US",
		Latitude:      floatPtr(34.0522),
		Longitude:     floatPtr(-118.2437),
		ServerIDs:     []int{5905},
		MaxCandidates: 6,
	},
}

func main() {
	configDefault := strings.TrimSpace(os.Getenv("H2_CONFIG"))
	if configDefault == "" {
		if info, err := os.Stat(defaultConfigPath); err == nil && !info.IsDir() {
			configDefault = defaultConfigPath
		}
	}
	config := flag.String("config", configDefault, "đường dẫn file JSON danh sách điểm đo")
	testTimeout := flag.Duration("timeout", 2*time.Minute, "timeout cho mỗi bài Speedtest")
	probeTimeout := flag.Duration("probe-timeout", 18*time.Second, "timeout kiểm tra một máy chủ")
	discoveryTimeout := flag.Duration("discovery-timeout", 12*time.Second, "timeout tìm máy chủ gần nhất")
	pause := flag.Duration("pause", time.Second, "thời gian nghỉ giữa hai bài Speedtest")
	csvOutput := flag.Bool("csv", false, "xuất CSV; tiến trình vẫn hiển thị ở stderr")
	list := flag.Bool("list", false, "in cấu hình điểm đo rồi thoát")
	showVersion := flag.Bool("version", false, "in phiên bản rồi thoát")
	debug := flag.Bool("debug", false, "hiện ID máy chủ và thông tin kỹ thuật")
	noColor := flag.Bool("no-color", false, "tắt màu ANSI")
	noCache := flag.Bool("no-cache", false, "không dùng cache máy chủ")
	cachePath := flag.String("cache", defaultCachePath, "đường dẫn cache máy chủ")
	flag.Parse()

	if *showVersion {
		fmt.Printf("H2Speed %s\n", version)
		return
	}

	targets, err := loadTargets(*config)
	if err != nil {
		fatal(err)
	}
	if *testTimeout <= 0 || *probeTimeout <= 0 || *discoveryTimeout <= 0 || *pause < 0 {
		fatal(errors.New("timeout phải lớn hơn 0 và pause không được âm"))
	}

	if *list {
		printTargets(targets)
		return
	}

	speedtestPath, err := exec.LookPath("speedtest")
	if err != nil {
		fatal(errors.New("không tìm thấy Ookla Speedtest CLI; chạy install.sh trước"))
	}
	if err := verifyOoklaCLI(speedtestPath); err != nil {
		fatal(err)
	}

	started := time.Now()
	progress := io.Writer(os.Stderr)
	useColor := !*noColor && isTerminalWriter(progress)
	fmt.Fprintf(progress, "%sH2Speed %s%s - tự chọn máy gần, kiểm tra trước và test tuần tự\n\n", ansi(useColor, "1;96"), version, ansi(useColor, "0"))

	disc := newDiscovery(speedtestPath, *discoveryTimeout)
	cache := loadServerCache(*cachePath)
	results := runSequential(speedtestPath, targets, disc, cache, *cachePath, !*noCache, *debug, useColor, *probeTimeout, *testTimeout, *pause, progress)
	if *csvOutput {
		printCSV(results)
	} else {
		fmt.Println()
		printTable(results, *debug, useColor)
	}
	fmt.Fprintf(progress, "\n%sTổng thời gian:%s %s\n", ansi(useColor, "2"), ansi(useColor, "0"), formatDurationVI(time.Since(started)))
}

func floatPtr(v float64) *float64 { return &v }

func loadTargets(path string) ([]Target, error) {
	if path == "" {
		return cloneTargets(defaultTargets), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var targets []Target
	if err := json.Unmarshal(b, &targets); err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, errors.New("danh sách điểm đo trống")
	}
	for i := range targets {
		t := &targets[i]
		t.Name = strings.TrimSpace(t.Name)
		t.CountryCode = strings.ToUpper(strings.TrimSpace(t.CountryCode))
		if t.Name == "" {
			return nil, fmt.Errorf("điểm đo thứ %d thiếu tên", i+1)
		}
		if t.ServerID > 0 {
			t.ServerIDs = append([]int{t.ServerID}, t.ServerIDs...)
			t.ServerID = 0
		}
		t.ServerIDs = uniquePositiveInts(t.ServerIDs)
		if !t.AutoNearest && len(t.ServerIDs) == 0 {
			return nil, fmt.Errorf("điểm đo %q không có server_id/server_ids", t.Name)
		}
		if t.AutoNearest && t.CountryCode == "" && len(t.Sponsors) == 0 && t.Latitude == nil {
			return nil, fmt.Errorf("điểm đo tự động %q thiếu bộ lọc", t.Name)
		}
		if (t.Latitude == nil) != (t.Longitude == nil) {
			return nil, fmt.Errorf("điểm đo %q phải có cả latitude và longitude", t.Name)
		}
		if t.MaxCandidates <= 0 {
			t.MaxCandidates = 8
		}
	}
	return targets, nil
}

func cloneTargets(in []Target) []Target {
	out := make([]Target, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].ServerIDs = append([]int(nil), in[i].ServerIDs...)
		out[i].Sponsors = append([]string(nil), in[i].Sponsors...)
	}
	return out
}

func printTargets(targets []Target) {
	for _, t := range targets {
		mode := "cố định"
		if t.AutoNearest {
			mode = "tự động"
		}
		fmt.Printf("%-24s | %-8s | quốc gia=%-2s | ID dự phòng=%v\n", t.Name, mode, t.CountryCode, t.ServerIDs)
	}
}

func verifyOoklaCLI(binary string) error {
	cmd := exec.Command(binary, "--version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("không chạy được speedtest: %s", oneLine(string(out)))
	}
	if !strings.Contains(strings.ToLower(string(out)), "speedtest by ookla") {
		return errors.New("lệnh speedtest hiện tại không phải Ookla Speedtest CLI; chạy lại install.sh")
	}
	return nil
}

func newDiscovery(binary string, timeout time.Duration) *discovery {
	return &discovery{
		binary:  binary,
		timeout: timeout,
		client:  &http.Client{Timeout: timeout},
		cache:   make(map[string][]ServerInfo),
		errors:  make(map[string]error),
	}
}

func runSequential(binary string, targets []Target, disc *discovery, cache ServerCache, cachePath string, useCache, debug, useColor bool, probeTimeout, testTimeout, pause time.Duration, progress io.Writer) []Result {
	results := make([]Result, len(targets))
	available := make([]int, 0, len(targets))

	fmt.Fprintln(progress, "Kiểm tra và chọn máy chủ:")
	for i, target := range targets {
		sp := startSpinner(progress, fmt.Sprintf("[%d/%d] Đang tìm %s", i+1, len(targets), target.Name))
		started := time.Now()

		candidates, discoveryErr := buildCandidates(target, disc)
		if useCache {
			if entry, ok := cache.Servers[target.Name]; ok && entry.ID > 0 {
				cached := Candidate{ID: entry.ID, Name: entry.Name, Sponsor: entry.Sponsor, Country: entry.Country, CC: entry.CC, Distance: entry.Distance, Source: "cache"}
				candidates = append([]Candidate{cached}, candidates...)
				candidates = uniqueCandidates(candidates)
			}
		}
		if len(candidates) == 0 {
			results[i] = Result{Index: i, Target: target, Skipped: true, Err: combineErrors(errors.New("không tìm thấy ID ứng viên"), discoveryErr)}
			sp.Stop(fmt.Sprintf("[BỎ QUA] %s - không có máy chủ phù hợp", target.Name))
			continue
		}

		var selected Candidate
		var probeErrors []string
		for n, candidate := range candidates {
			label := candidateLabel(candidate)
			sp.Update(fmt.Sprintf("[%d/%d] Đang kiểm tra %s [%d/%d] - %s", i+1, len(targets), target.Name, n+1, len(candidates), label))
			err := probeServer(binary, candidate.ID, probeTimeout)
			if err == nil {
				selected = candidate
				break
			}
			probeErrors = append(probeErrors, fmt.Sprintf("ID %d: %s", candidate.ID, shortError(err)))
		}

		elapsed := time.Since(started).Round(time.Millisecond)
		if selected.ID == 0 {
			err := errors.New(strings.Join(probeErrors, "; "))
			results[i] = Result{Index: i, Target: target, Skipped: true, Err: combineErrors(err, discoveryErr)}
			sp.Stop(fmt.Sprintf("[BỎ QUA] %s - không máy nào phản hồi (%s)", target.Name, elapsed))
			continue
		}

		results[i] = Result{Index: i, Target: target, Candidate: selected}
		available = append(available, i)
		extra := ""
		if selected.Distance >= 1 {
			extra = fmt.Sprintf(", cách khoảng %.0f km", selected.Distance)
		}
		cache.Servers[target.Name] = CacheEntry{ID: selected.ID, Name: selected.Name, Sponsor: selected.Sponsor, Country: selected.Country, CC: selected.CC, Distance: selected.Distance, UpdatedAt: time.Now()}
		if useCache {
			_ = saveServerCache(cachePath, cache)
		}
		selectedText := candidateLabel(selected)
		if debug {
			selectedText = candidateWithID(selected)
		}
		sp.Stop(fmt.Sprintf("%s[OK]%s %s -> %s%s %s(%s)%s", ansi(useColor, "1;92"), ansi(useColor, "0"), target.Name, selectedText, extra, ansi(useColor, "2"), elapsed, ansi(useColor, "0")))
	}

	fmt.Fprintf(progress, "\nCó %d/%d điểm đo sẵn sàng. Bắt đầu Speedtest tuần tự:\n", len(available), len(targets))
	for position, index := range available {
		target := targets[index]
		candidate := results[index].Candidate
		sp := startSpinner(progress, fmt.Sprintf("[%d/%d] Đang test %s - %s", position+1, len(available), target.Name, candidateLabel(candidate)))
		result := runOne(binary, index, target, candidate, testTimeout)
		results[index] = result

		if result.Err != nil {
			sp.Stop(fmt.Sprintf("%s[LỖI]%s %s - %s", ansi(useColor, "1;91"), ansi(useColor, "0"), target.Name, shortError(result.Err)))
		} else {
			sp.Stop(fmt.Sprintf("%s[OK]%s %s - %sPing %.2f ms%s | %sDown %.2f Mbps%s | %sUp %.2f Mbps%s", ansi(useColor, "1;92"), ansi(useColor, "0"), target.Name, ansi(useColor, "1"), result.PingMS, ansi(useColor, "0"), ansi(useColor, "1;96"), result.DownMbps, ansi(useColor, "0"), ansi(useColor, "1;96"), result.UpMbps, ansi(useColor, "0")))
		}

		if position < len(available)-1 && pause > 0 {
			time.Sleep(pause)
		}
	}

	return results
}

func buildCandidates(target Target, disc *discovery) ([]Candidate, error) {
	var candidates []Candidate
	var discoveryErr error

	if target.AutoNearest {
		servers, err := disc.serversFor(target.Latitude, target.Longitude)
		if err != nil {
			discoveryErr = err
		}
		for _, server := range servers {
			if !matchesTarget(server, target) {
				continue
			}
			candidates = append(candidates, Candidate{
				ID: server.ID, Name: server.Name, Sponsor: server.Sponsor,
				Country: server.Country, CC: server.CC, Distance: server.Distance, Source: "api",
			})
		}
		sort.SliceStable(candidates, func(i, j int) bool {
			if candidates[i].Distance == candidates[j].Distance {
				return candidates[i].ID < candidates[j].ID
			}
			return candidates[i].Distance < candidates[j].Distance
		})
		if target.MaxCandidates > 0 && len(candidates) > target.MaxCandidates {
			candidates = candidates[:target.MaxCandidates]
		}
	}

	for _, id := range target.ServerIDs {
		candidates = append(candidates, Candidate{ID: id, Source: "fallback"})
	}
	return uniqueCandidates(candidates), discoveryErr
}

func matchesTarget(server ServerInfo, target Target) bool {
	if server.ID <= 0 {
		return false
	}
	if target.CountryCode != "" {
		serverCC := strings.ToUpper(strings.TrimSpace(server.CC))
		if serverCC == "" {
			serverCC = countryCodeFromName(server.Country)
		}
		if !strings.EqualFold(serverCC, target.CountryCode) {
			return false
		}
	}
	if len(target.Sponsors) > 0 {
		name := strings.ToLower(server.Sponsor)
		matched := false
		for _, sponsor := range target.Sponsors {
			if strings.Contains(name, strings.ToLower(strings.TrimSpace(sponsor))) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func uniqueCandidates(in []Candidate) []Candidate {
	seen := make(map[int]bool)
	out := make([]Candidate, 0, len(in))
	for _, candidate := range in {
		if candidate.ID <= 0 || seen[candidate.ID] {
			continue
		}
		seen[candidate.ID] = true
		out = append(out, candidate)
	}
	return out
}

func (d *discovery) serversFor(lat, lon *float64) ([]ServerInfo, error) {
	key := "local"
	url := serverAPI
	if lat != nil && lon != nil {
		key = fmt.Sprintf("%.4f,%.4f", *lat, *lon)
		url += "&lat=" + strconv.FormatFloat(*lat, 'f', 4, 64) + "&lon=" + strconv.FormatFloat(*lon, 'f', 4, 64)
	}

	d.mu.Lock()
	if servers, ok := d.cache[key]; ok {
		err := d.errors[key]
		d.mu.Unlock()
		return append([]ServerInfo(nil), servers...), err
	}
	d.mu.Unlock()

	apiServers, apiErr := d.fetchAPI(url)
	servers := apiServers
	var finalErr error

	if key == "local" {
		closest, listErr := d.fetchClosestCLI()
		servers = mergeServers(closest, apiServers)
		if len(servers) == 0 {
			finalErr = combineErrors(apiErr, listErr)
		}
	} else if len(servers) == 0 {
		finalErr = apiErr
	}

	d.mu.Lock()
	d.cache[key] = append([]ServerInfo(nil), servers...)
	d.errors[key] = finalErr
	d.mu.Unlock()
	return servers, finalErr
}

func (d *discovery) fetchAPI(url string) ([]ServerInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/150 Safari/537.36")
	req.Header.Set("Accept", "application/json,text/plain,*/*")
	req.Header.Set("Referer", "https://www.speedtest.net/")

	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("API máy chủ: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API máy chủ trả HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var servers []ServerInfo
	if err := json.Unmarshal(body, &servers); err != nil {
		return nil, fmt.Errorf("JSON API không hợp lệ: %w", err)
	}
	return servers, nil
}

var closestLine = regexp.MustCompile(`^\s*(\d+)\s{2,}(.+?)\s{2,}(.+?)\s{2,}(.+?)\s*$`)

func (d *discovery) fetchClosestCLI() ([]ServerInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, d.binary, "--accept-license", "--accept-gdpr", "-L")
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("speedtest -L quá thời gian %s", d.timeout)
	}
	if err != nil {
		return nil, fmt.Errorf("speedtest -L: %s", oneLine(string(out)))
	}
	var servers []ServerInfo
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		m := closestLine.FindStringSubmatch(scanner.Text())
		if len(m) != 5 {
			continue
		}
		id, convErr := strconv.Atoi(m[1])
		if convErr != nil {
			continue
		}
		country := strings.TrimSpace(m[4])
		servers = append(servers, ServerInfo{
			ID: id, Sponsor: strings.TrimSpace(m[2]), Name: strings.TrimSpace(m[3]),
			Country: country, CC: countryCodeFromName(country), Distance: float64(len(servers)+1) / 1000,
		})
	}
	if len(servers) == 0 {
		return nil, errors.New("speedtest -L không trả máy chủ")
	}
	return servers, nil
}

// probeServer chỉ xác nhận thành công khi Ookla hoàn tất phép đo Idle Latency.
// Nhờ vậy trường hợp hiện tên server nhưng sau đó Network unreachable vẫn bị loại.
func probeServer(binary string, serverID int, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, binary,
		"--accept-license", "--accept-gdpr",
		"--progress=no", "--selection-details",
		"--server-id="+strconv.Itoa(serverID),
	)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	found := make(chan struct{})
	waitDone := make(chan error, 1)
	var foundOnce sync.Once
	var scanWG sync.WaitGroup
	var logMu sync.Mutex
	logs := make([]string, 0, 20)

	scan := func(r io.Reader) {
		defer scanWG.Done()
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			logMu.Lock()
			if len(logs) < 20 {
				logs = append(logs, line)
			}
			logMu.Unlock()

			if strings.HasPrefix(strings.ToLower(line), "idle latency:") {
				foundOnce.Do(func() { close(found) })
			}
		}
	}

	scanWG.Add(2)
	go scan(stdout)
	go scan(stderr)
	go func() { waitDone <- cmd.Wait() }()

	select {
	case <-found:
		cancel()
		<-waitDone
		scanWG.Wait()
		return nil
	case err := <-waitDone:
		scanWG.Wait()
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("quá thời gian %s", timeout)
		}
		if err == nil {
			return errors.New("CLI không xác nhận được Idle Latency")
		}
		return probeError(err, logs)
	case <-ctx.Done():
		<-waitDone
		scanWG.Wait()
		return fmt.Errorf("quá thời gian %s", timeout)
	}
}

func probeError(err error, logs []string) error {
	for i := len(logs) - 1; i >= 0; i-- {
		line := oneLine(logs[i])
		if line != "" {
			return errors.New(line)
		}
	}
	return err
}

func runOne(binary string, index int, target Target, candidate Candidate, timeout time.Duration) Result {
	r := Result{Index: index, Target: target, Candidate: candidate}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	started := time.Now()
	cmd := exec.CommandContext(ctx, binary,
		"--accept-license", "--accept-gdpr",
		"--format=json", "--progress=no",
		"--server-id="+strconv.Itoa(candidate.ID),
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	r.Duration = time.Since(started)

	if ctx.Err() == context.DeadlineExceeded {
		r.Err = fmt.Errorf("quá thời gian %s", timeout)
		return r
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		r.Err = errors.New(oneLine(msg))
		return r
	}

	var raw SpeedtestJSON
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		r.Err = fmt.Errorf("không đọc được JSON: %w", err)
		return r
	}

	r.ActualID = raw.Server.ID
	r.ActualServer = strings.TrimSpace(strings.TrimSpace(raw.Server.Sponsor) + " - " + strings.TrimSpace(raw.Server.Name))
	r.ActualServer = strings.Trim(r.ActualServer, " -")
	r.PingMS = raw.Ping.Latency
	r.JitterMS = raw.Ping.Jitter
	r.DownMbps = float64(raw.Download.Bandwidth) * 8 / 1_000_000
	r.UpMbps = float64(raw.Upload.Bandwidth) * 8 / 1_000_000
	r.PacketLoss = raw.PacketLoss
	r.URL = raw.Result.URL
	return r
}

func startSpinner(writer io.Writer, message string) *spinner {
	s := &spinner{writer: writer, done: make(chan struct{}), active: isTerminalWriter(writer), text: message}
	if !s.active {
		fmt.Fprintf(writer, "%s...\n", message)
		return s
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		frames := []string{".", "..", "..."}
		ticker := time.NewTicker(350 * time.Millisecond)
		defer ticker.Stop()
		frame := 0
		for {
			s.mu.RLock()
			message := s.text
			s.mu.RUnlock()
			fmt.Fprintf(writer, "\r\033[2K%s%s", message, frames[frame])
			select {
			case <-ticker.C:
				frame = (frame + 1) % len(frames)
			case <-s.done:
				fmt.Fprint(writer, "\r\033[2K")
				return
			}
		}
	}()
	return s
}

func (s *spinner) Update(message string) {
	if !s.active {
		return
	}
	s.mu.Lock()
	s.text = message
	s.mu.Unlock()
}

func (s *spinner) Stop(finalLine string) {
	if s.active {
		close(s.done)
		s.wg.Wait()
	}
	fmt.Fprintln(s.writer, finalLine)
}

func isTerminalWriter(writer io.Writer) bool {
	file, ok := writer.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && (info.Mode()&os.ModeCharDevice) != 0
}

type tableColumn struct {
	header string
	right  bool
}

func printTable(results []Result, debug, useColor bool) {
	columns := []tableColumn{{header: "ĐIỂM ĐO"}, {header: "PING", right: true}, {header: "DOWNLOAD", right: true}, {header: "UPLOAD", right: true}, {header: "LOSS", right: true}, {header: "SERVER"}, {header: "TRẠNG THÁI"}}
	if debug {
		columns = append(columns, tableColumn{header: "ID", right: true}, tableColumn{header: "JITTER", right: true})
	}
	rows := make([][]string, 0, len(results)*2)
	for _, r := range results {
		server := r.ActualServer
		if server == "" {
			server = candidateLabel(r.Candidate)
		}
		server = serverSponsorOnly(server)
		status := "OK"
		ping, down, up, loss := "--", "--", "--", "--"
		if r.Err != nil {
			if r.Skipped {
				status = "BỎ QUA"
			} else {
				status = "LỖI"
			}
		} else {
			ping = fmt.Sprintf("%.2f ms", r.PingMS)
			down = fmt.Sprintf("%.2f Mbps", r.DownMbps)
			up = fmt.Sprintf("%.2f Mbps", r.UpMbps)
			loss = "N/A"
			if r.PacketLoss != nil {
				loss = fmt.Sprintf("%.2f%%", *r.PacketLoss)
			}
		}
		row := []string{r.Target.Name, ping, down, up, loss, server, status}
		if debug {
			id := r.ActualID
			if id == 0 {
				id = r.Candidate.ID
			}
			row = append(row, strconv.Itoa(id), fmt.Sprintf("%.2f ms", r.JitterMS))
		}
		rows = append(rows, row)
	}
	widths := make([]int, len(columns))
	for i, c := range columns {
		widths[i] = displayWidth(c.header)
	}
	for _, row := range rows {
		for i, v := range row {
			if w := displayWidth(v); w > widths[i] {
				widths[i] = w
			}
		}
	}
	printTableRow(columns, widths, func(i int) string { return columns[i].header })
	parts := make([]string, len(widths))
	for i, w := range widths {
		parts[i] = strings.Repeat("─", w)
	}
	fmt.Println(strings.Join(parts, "─┼─"))
	for _, row := range rows {
		printTableRow(columns, widths, func(i int) string { return row[i] })
		fmt.Printf("%s└─ %s%s\n", strings.Repeat(" ", widths[0]+3), ansi(useColor, "2"), row[5]+ansi(useColor, "0"))
	}
	for _, r := range results {
		if r.Err != nil {
			fmt.Printf("%s- %s: %s%s\n", ansi(useColor, "2"), r.Target.Name, oneLine(r.Err.Error()), ansi(useColor, "0"))
		}
	}
}

func serverSponsorOnly(value string) string {
	value = strings.TrimSpace(value)
	if i := strings.Index(value, " - "); i > 0 {
		return strings.TrimSpace(value[:i])
	}
	return value
}

func printTableRow(columns []tableColumn, widths []int, value func(int) string) {
	cells := make([]string, len(columns))
	for i, column := range columns {
		if column.right {
			cells[i] = padLeft(value(i), widths[i])
		} else {
			cells[i] = padRight(value(i), widths[i])
		}
	}
	fmt.Println(strings.Join(cells, " | "))
}

func printCSV(results []Result) {
	w := csv.NewWriter(os.Stdout)
	_ = w.Write([]string{"name", "server", "server_id", "ping_ms", "jitter_ms", "download_mbps", "upload_mbps", "packet_loss", "status", "error", "result_url"})
	for _, r := range results {
		server := r.ActualServer
		if server == "" {
			server = candidateLabel(r.Candidate)
		}
		id := r.ActualID
		if id == 0 {
			id = r.Candidate.ID
		}
		if r.Err != nil {
			status := "ERROR"
			if r.Skipped {
				status = "SKIPPED"
			}
			_ = w.Write([]string{r.Target.Name, server, strconv.Itoa(id), "", "", "", "", "", status, oneLine(r.Err.Error()), ""})
			continue
		}
		loss := ""
		if r.PacketLoss != nil {
			loss = fmt.Sprintf("%.2f", *r.PacketLoss)
		}
		_ = w.Write([]string{
			r.Target.Name, server, strconv.Itoa(id),
			fmt.Sprintf("%.2f", r.PingMS), fmt.Sprintf("%.2f", r.JitterMS),
			fmt.Sprintf("%.2f", r.DownMbps), fmt.Sprintf("%.2f", r.UpMbps),
			loss, "OK", "", r.URL,
		})
	}
	w.Flush()
}

func candidateWithID(candidate Candidate) string {
	label := candidateLabel(candidate)
	if strings.HasPrefix(label, "ID ") {
		return label
	}
	return fmt.Sprintf("%s, ID %d", label, candidate.ID)
}

func candidateLabel(candidate Candidate) string {
	parts := make([]string, 0, 2)
	if strings.TrimSpace(candidate.Sponsor) != "" {
		parts = append(parts, strings.TrimSpace(candidate.Sponsor))
	}
	if strings.TrimSpace(candidate.Name) != "" && !strings.EqualFold(strings.TrimSpace(candidate.Name), strings.TrimSpace(candidate.Sponsor)) {
		parts = append(parts, strings.TrimSpace(candidate.Name))
	}
	if len(parts) > 0 {
		return strings.Join(parts, " - ")
	}
	return fmt.Sprintf("ID %d", candidate.ID)
}

func ansi(enabled bool, code string) string {
	if !enabled {
		return ""
	}
	return "\033[" + code + "m"
}

func formatDurationVI(d time.Duration) string {
	d = d.Round(time.Second)
	total := int(d.Seconds())
	if total < 0 {
		total = 0
	}
	m := total / 60
	sec := total % 60
	if m > 0 {
		return fmt.Sprintf("%d phút %d giây", m, sec)
	}
	return fmt.Sprintf("%d giây", sec)
}

func loadServerCache(path string) ServerCache {
	c := ServerCache{Version: 1, Servers: map[string]CacheEntry{}}
	b, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Servers == nil {
		c.Servers = map[string]CacheEntry{}
	}
	return c
}

func saveServerCache(path string, c ServerCache) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, append(b, '\n'), 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func parseJSONInt(raw json.RawMessage) int {
	text := strings.Trim(strings.TrimSpace(string(raw)), "\"")
	value, _ := strconv.Atoi(text)
	return value
}

func parseJSONFloat(raw json.RawMessage) float64 {
	text := strings.Trim(strings.TrimSpace(string(raw)), "\"")
	value, _ := strconv.ParseFloat(text, 64)
	return value
}

func mergeServers(groups ...[]ServerInfo) []ServerInfo {
	seen := make(map[int]bool)
	var out []ServerInfo
	for _, group := range groups {
		for _, server := range group {
			if server.ID <= 0 || seen[server.ID] {
				continue
			}
			seen[server.ID] = true
			out = append(out, server)
		}
	}
	return out
}

func countryCodeFromName(country string) string {
	switch strings.ToLower(strings.TrimSpace(country)) {
	case "vietnam", "viet nam":
		return "VN"
	case "singapore":
		return "SG"
	case "taiwan":
		return "TW"
	case "hong kong":
		return "HK"
	case "japan":
		return "JP"
	case "united states", "united states of america", "usa":
		return "US"
	default:
		return ""
	}
}

func uniquePositiveInts(in []int) []int {
	seen := make(map[int]bool)
	out := make([]int, 0, len(in))
	for _, value := range in {
		if value <= 0 || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func combineErrors(a, b error) error {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	return fmt.Errorf("%v; %v", a, b)
}

func displayWidth(s string) int { return utf8.RuneCountInString(s) }
func padRight(s string, width int) string {
	return s + strings.Repeat(" ", nonNegative(width-displayWidth(s)))
}
func padLeft(s string, width int) string {
	return strings.Repeat(" ", nonNegative(width-displayWidth(s))) + s
}
func nonNegative(v int) int {
	if v < 0 {
		return 0
	}
	return v
}
func shortError(err error) string { return truncateRunes(oneLine(err.Error()), 100) }
func truncateRunes(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-3]) + "..."
}
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
func fatal(err error)         { fmt.Fprintln(os.Stderr, "Lỗi:", err); os.Exit(1) }
