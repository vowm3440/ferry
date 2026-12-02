package host

import (
	"testing"
	"time"
)

func TestTrafficKeepsRateBaselineAcrossFrequentSnapshots(t *testing.T) {
	h := New()
	h.sampledAt = time.Now()
	h.updateTraffic(connectionSnapshot{UploadTotal: 50, DownloadTotal: 100})
	h.sampledAt = time.Now().Add(-2 * time.Second)
	h.updateTraffic(connectionSnapshot{UploadTotal: 100, DownloadTotal: 200, Memory: 4096})
	if h.traffic.Up < 49 || h.traffic.Up > 50 || h.traffic.Down < 99 || h.traffic.Down > 100 {
		t.Fatalf("首次快照丢失了速率计数: %+v", h.traffic)
	}
	if h.traffic.UpHistory[59] != h.traffic.Up || h.traffic.UpHistory[58] != 0 {
		t.Fatal("历史应将遗漏秒补零")
	}
	if h.state.MemoryBytes != 4096 {
		t.Fatal("未更新内存统计")
	}
}

func TestTrafficRejectsOutOfOrderSnapshots(t *testing.T) {
	h := New()
	h.sampledAt = time.Now()
	h.updateTraffic(connectionSnapshot{UploadTotal: 100, DownloadTotal: 200})
	h.updateTraffic(connectionSnapshot{UploadTotal: 50, DownloadTotal: 100})
	if h.traffic.TotalUp != 100 || h.traffic.TotalDown != 200 {
		t.Fatal("乱序响应导致累计流量倒退")
	}
}

func TestLongTrafficGapRetainsOnlyLastMinute(t *testing.T) {
	h := New()
	h.sampledAt = time.Now().Add(-2 * time.Minute)
	for i := range h.traffic.UpHistory {
		h.traffic.UpHistory[i] = 99
	}
	h.updateTraffic(connectionSnapshot{UploadTotal: 240})
	for _, value := range h.traffic.UpHistory[:59] {
		if value != 0 {
			t.Fatal("保留了60秒之前的历史")
		}
	}
	if h.traffic.UpHistory[59] < 1 {
		t.Fatal("缺少最后采样值")
	}
}

func TestNEWP05ComputeTopAppsAggregatesAndCapsTop5(t *testing.T) {
	conns := []rawConnection{
		{Upload: 100, Download: 400},
		{Upload: 50, Download: 150},
		{Upload: 10, Download: 90},
		{Upload: 10, Download: 80},
		{Upload: 10, Download: 70},
		{Upload: 10, Download: 60},
		{Upload: 10, Download: 50},
	}
	conns[0].Metadata.ProcessPath = `C:\Program Files\Google\Chrome\chrome.exe`
	conns[1].Metadata.ProcessPath = `C:\Program Files\Google\Chrome\chrome.exe`
	conns[2].Metadata.ProcessPath = `C:\Apps\cursor.exe`
	conns[3].Metadata.ProcessPath = `C:\Apps\code.exe`
	conns[4].Metadata.ProcessPath = `C:\Apps\slack.exe`
	conns[5].Metadata.ProcessPath = `C:\Apps\git.exe`
	conns[6].Metadata.ProcessPath = `C:\Apps\curl.exe`

	top := computeTopApps(conns)
	if len(top) != 5 {
		t.Fatalf("expected top 5 apps, got %d: %+v", len(top), top)
	}
	if top[0].Name != "chrome.exe" || top[0].TotalBytes != 700 || top[0].Conns != 2 {
		t.Fatalf("unexpected top[0]: %+v", top[0])
	}
	if top[4].Name != "git.exe" {
		t.Fatalf("expected 5th app to be git.exe, got %+v", top[4])
	}
}
