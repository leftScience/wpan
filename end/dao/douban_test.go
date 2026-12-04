package dao

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseHongguoRankHTML(t *testing.T) {
	html := `<!DOCTYPE html><html><head></head><body>
<script async="" data-script-src="modern-inline">_ROUTER_DATA = {"loaderData":{"rank_layout":null,"rank_hot-drama\u002Fpage":{"content":{"isSuccess":true,"pagination":{"pageNum":1,"totalPages":5},"rankList":[{"id":"7711774188112972825","seriesId":"7711774188112972825","rank":1,"title":"万妖图录传第十五季","cover":"https://p3-novel.byteimg.com/novel-pic/abc~tplv-shrink:640:0.image","href":"/detail?series_id=7711774188112972825","primaryMetricText":"7631万热度","heatText":"7631万热度","statusTags":[],"scoreText":"9.6分","tags":["漫剧","玄幻","姜月初 · 紫翎"],"description":"简介文本","episodeCount":187,"reservationOnly":false},{"id":"7700000000000000002","seriesId":"7700000000000000002","rank":2,"title":"待播新剧","cover":"//p6-novel.byteimg.com/novel-pic/def.image","href":"","primaryMetricText":"2123.5万期待","heatText":"","statusTags":["待播"],"scoreText":"","tags":["真人剧","爱情","李柯以 · 王培延"],"description":"即将上线","episodeCount":0,"reservationOnly":true}]}}}};function runWindowFn(){}</script>
<script>function initRouterData(){_ROUTER_DATA={}}</script>
</body></html>`

	items, err := ParseHongguoRankHTML(strings.NewReader(html))
	if err != nil {
		t.Fatalf("ParseHongguoRankHTML error = %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(items))
	}

	first, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("first item type = %T, want map[string]any", items[0])
	}
	if first["title"] != "万妖图录传第十五季" {
		t.Fatalf("first.title = %v", first["title"])
	}
	if first["card_subtitle"] != "漫剧 / 玄幻 · 姜月初 / 紫翎" {
		t.Fatalf("first.card_subtitle = %v", first["card_subtitle"])
	}
	if first["hot"] != "7631万" {
		t.Fatalf("first.hot = %v, want 7631万", first["hot"])
	}
	if first["hits"] != int64(76310000) {
		t.Fatalf("first.hits = %v, want 76310000", first["hits"])
	}
	if first["remarks"] != "全187集" {
		t.Fatalf("first.remarks = %v, want 全187集", first["remarks"])
	}
	if first["url"] != "https://hongguoduanju.com/detail?series_id=7711774188112972825" {
		t.Fatalf("first.url = %v", first["url"])
	}
	rating, ok := first["rating"].(map[string]any)
	if !ok || rating["value"] != 9.6 {
		t.Fatalf("first.rating = %#v, want value=9.6", first["rating"])
	}

	second := items[1].(map[string]any)
	if second["cover_url"] != "https://p6-novel.byteimg.com/novel-pic/def.image" {
		t.Fatalf("second.cover_url = %v", second["cover_url"])
	}
	if second["remarks"] != "预约中" {
		t.Fatalf("second.remarks = %v, want 预约中", second["remarks"])
	}
	if second["hot"] != "2123.5万" {
		t.Fatalf("second.hot = %v, want 2123.5万", second["hot"])
	}
	if _, hasRating := second["rating"]; hasRating {
		t.Fatalf("expected second item not to have rating, got %#v", second["rating"])
	}
}

func TestParseHongguoRankHTMLFromScriptTagFallback(t *testing.T) {
	html := `<!DOCTYPE html><html><body>
<script id="__MODERN_ROUTER_DATA__" type="application/json">{"loaderData":{"rank_must-watch-drama/page":{"content":{"isSuccess":true,"pagination":{"pageNum":1,"totalPages":1},"rankList":[{"seriesId":"123","rank":1,"title":"家里家外","cover":"https://p6-novel.byteimg.com/a.jpg","href":"/detail?series_id=123","heatText":"4237万热度","primaryMetricText":"1.4亿最高热度","scoreText":"9.9分","tags":["真人剧","年代","王道铁 · 孙艺燃"],"episodeCount":79}]}}}}</script>
</body></html>`

	items, err := ParseHongguoRankHTML(strings.NewReader(html))
	if err != nil {
		t.Fatalf("ParseHongguoRankHTML fallback error = %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("len(items) = %d, want 1", len(items))
	}
	item := items[0].(map[string]any)
	if item["hot"] != "4237万" {
		t.Fatalf("hot = %v, want 4237万", item["hot"])
	}
}

func TestGetPlayletRankingMultiPageAndDedup(t *testing.T) {
	var requestedPaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPaths = append(requestedPaths, r.URL.RequestURI())
		page := r.URL.Query().Get("page")
		if page == "" {
			page = "1"
		}
		var payload string
		switch page {
		case "1":
			payload = `{"loaderData":{"rank_hot-ai-drama/page":{"content":{"isSuccess":true,"pagination":{"pageNum":1,"totalPages":3},"rankList":[{"seriesId":"s1","rank":1,"title":"剧一","heatText":"7000万热度","episodeCount":50},{"seriesId":"s2","rank":2,"title":"剧二","heatText":"6500万热度","episodeCount":60}]}}}}`
		case "2":
			// 包含与第1页重复的 s2，应自动去重并重新顺延 rank
			payload = `{"loaderData":{"rank_hot-ai-drama/page":{"content":{"isSuccess":true,"pagination":{"pageNum":2,"totalPages":3},"rankList":[{"seriesId":"s2","rank":2,"title":"剧二","heatText":"6500万热度","episodeCount":60},{"seriesId":"s3","rank":3,"title":"剧三","heatText":"6000万热度","episodeCount":70}]}}}}`
		case "3":
			payload = `{"loaderData":{"rank_hot-ai-drama/page":{"content":{"isSuccess":true,"pagination":{"pageNum":3,"totalPages":3},"rankList":[{"seriesId":"s4","rank":4,"title":"剧四","heatText":"5500万热度","episodeCount":80}]}}}}`
		default:
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `<html><script>_ROUTER_DATA = %s;</script></html>`, payload)
	}))
	defer srv.Close()

	d := DoubanDao{}
	resp, err := d.getPlayletRankingFromBase(context.Background(), srv.URL, "all")
	if err != nil {
		t.Fatalf("getPlayletRankingFromBase error = %v", err)
	}
	if resp.Total != 4 || len(resp.Items) != 4 {
		t.Fatalf("Total=%d len(Items)=%d, want 4", resp.Total, len(resp.Items))
	}
	for i, raw := range resp.Items {
		item := raw.(map[string]any)
		wantRank := i + 1
		if item["rank"] != wantRank {
			t.Fatalf("item[%d].rank = %v, want %d", i, item["rank"], wantRank)
		}
	}
	if len(resp.Categories) != 3 || !resp.Categories[0].Selected {
		t.Fatalf("unexpected categories: %#v", resp.Categories)
	}
	if len(requestedPaths) == 0 || requestedPaths[0] != "/rank/hot-ai-drama" {
		t.Fatalf("unexpected requestedPaths: %#v", requestedPaths)
	}
}

func TestGetPlayletRankingStopsAtBrokenSubsequentPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		switch page {
		case "", "1":
			fmt.Fprint(w, `<html><script>_ROUTER_DATA = {"loaderData":{"rank_must-watch-ai-drama/page":{"content":{"isSuccess":true,"pagination":{"pageNum":1,"totalPages":3},"rankList":[{"seriesId":"s1","rank":1,"title":"必看一","heatText":"5000万热度"}]}}}};</script></html>`)
		case "2":
			w.WriteHeader(http.StatusInternalServerError)
		case "3":
			fmt.Fprint(w, `<html><script>_ROUTER_DATA = {"loaderData":{"rank_must-watch-ai-drama/page":{"content":{"isSuccess":true,"pagination":{"pageNum":3,"totalPages":3},"rankList":[{"seriesId":"s3","rank":3,"title":"必看三","heatText":"4000万热度"}]}}}};</script></html>`)
		}
	}))
	defer srv.Close()

	d := DoubanDao{}
	resp, err := d.getPlayletRankingFromBase(context.Background(), srv.URL, "month")
	if err != nil {
		t.Fatalf("unexpected error when page 1 succeeded: %v", err)
	}
	if resp.Total != 1 || len(resp.Items) != 1 {
		t.Fatalf("expected contiguous truncation at page 2 failure, got %d items", len(resp.Items))
	}
	if !resp.Categories[1].Selected {
		t.Fatalf("expected month category selected, got %#v", resp.Categories)
	}
	if got := resolveHongguoRankPath("week"); got != "/rank/new-ai-drama" {
		t.Fatalf("resolveHongguoRankPath(week) = %q, want /rank/new-ai-drama", got)
	}
}

func TestParseHongguoHeatAndScore(t *testing.T) {
	heatCases := []struct {
		raw      string
		wantHits int64
		wantText string
	}{
		{"7631万热度", 76310000, "7631万"},
		{"2亿最高热度", 200000000, "2亿"},
		{"2123.5万期待", 21235000, "2123.5万"},
		{"15.1万热搜", 151000, "15.1万"},
		{"8500热度", 8500, "8500"},
		{"9.9分", 0, ""},
		{"", 0, ""},
	}
	for _, tc := range heatCases {
		hits, text := parseHongguoHeat(tc.raw)
		if hits != tc.wantHits || text != tc.wantText {
			t.Fatalf("parseHongguoHeat(%q) = (%d, %q), want (%d, %q)", tc.raw, hits, text, tc.wantHits, tc.wantText)
		}
	}

	if got := parseHongguoScore("9.6分"); got != 9.6 {
		t.Fatalf("parseHongguoScore(9.6分) = %v", got)
	}
	if got := parseHongguoScore("8分"); got != 8 {
		t.Fatalf("parseHongguoScore(8分) = %v", got)
	}
	if got := parseHongguoScore(""); got != 0 {
		t.Fatalf("parseHongguoScore('') = %v", got)
	}
}
