package dao

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"ohome/service/dto"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/PuerkitoBio/goquery"
)

type DoubanDao struct {
	BaseDao
}

const (
	doubanBaseURL   = "https://m.douban.com/rexxar/api/v2"
	hongguoBaseURL  = "https://hongguoduanju.com"
	lrtsBaseURL     = "https://www.lanrentingshu.com"
	hongguoMaxPages = 5
)

var (
	hongguoRouterDataAssignRegex = regexp.MustCompile(`_ROUTER_DATA\s*=\s*\{`)
	hongguoHeatRegex             = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)\s*(亿|万)?`)
)

func (d *DoubanDao) GetRecentHot(ctx context.Context, subject string, query url.Values) (dto.DoubanRecentHotResp, error) {
	subject = strings.TrimSpace(subject)
	if subject != "movie" && subject != "tv" {
		return dto.DoubanRecentHotResp{}, errors.New("豆瓣类型仅支持 movie 或 tv")
	}

	fullURL := strings.TrimRight(doubanBaseURL, "/") + "/subject/recent_hot/" + subject

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return dto.DoubanRecentHotResp{}, err
	}
	if len(query) > 0 {
		req.URL.RawQuery = query.Encode()
	}

	// 尽量模拟 douban-api-main 的请求头，避免被豆瓣拦截
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 14_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/14.0 Mobile/15E148 Safari/604.1")
	req.Header.Set("Referer", "https://m.douban.com/")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Connection", "keep-alive")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return dto.DoubanRecentHotResp{}, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return dto.DoubanRecentHotResp{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return dto.DoubanRecentHotResp{}, errors.New(string(raw))
	}

	var parsed dto.DoubanRecentHotResp
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return dto.DoubanRecentHotResp{}, err
	}
	return parsed, nil
}

func (d *DoubanDao) FetchImage(ctx context.Context, rawURL string) (dto.DoubanImage, int, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return dto.DoubanImage{}, 0, errors.New("链接不能为空")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return dto.DoubanImage{}, 0, err
	}

	applyImageHeaders(req)

	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(nextReq *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			host := strings.ToLower(strings.TrimSpace(nextReq.URL.Hostname()))
			if !strings.HasSuffix(host, ".doubanio.com") || !strings.HasPrefix(host, "img") {
				return errors.New("重定向被阻止")
			}
			applyImageHeaders(nextReq)
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return dto.DoubanImage{}, 0, err
	}

	contentType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "image/jpeg"
	}

	img := dto.DoubanImage{
		ContentType:   contentType,
		ContentLength: resp.ContentLength,
		Body:          resp.Body,
		CacheControl:  strings.TrimSpace(resp.Header.Get("Cache-Control")),
		ETag:          strings.TrimSpace(resp.Header.Get("ETag")),
		LastModified:  strings.TrimSpace(resp.Header.Get("Last-Modified")),
	}
	return img, resp.StatusCode, nil
}

func applyImageHeaders(req *http.Request) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 14_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/14.0 Mobile/15E148 Safari/604.1")
	req.Header.Set("Referer", "https://m.douban.com/")
	req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Connection", "keep-alive")
}

type hongguoRouterPayload struct {
	LoaderData map[string]json.RawMessage `json:"loaderData"`
}

type hongguoLoaderEntry struct {
	Content *hongguoRankContent `json:"content"`
}

type hongguoRankContent struct {
	IsSuccess  bool                  `json:"isSuccess"`
	RankList   []hongguoRankListItem `json:"rankList"`
	Pagination *hongguoPagination    `json:"pagination"`
}

type hongguoPagination struct {
	PageNum    int `json:"pageNum"`
	TotalPages int `json:"totalPages"`
}

type hongguoRankListItem struct {
	ID                string   `json:"id"`
	SeriesID          string   `json:"seriesId"`
	Rank              int      `json:"rank"`
	Title             string   `json:"title"`
	Cover             string   `json:"cover"`
	Href              string   `json:"href"`
	PrimaryMetricText string   `json:"primaryMetricText"`
	HeatText          string   `json:"heatText"`
	StatusTags        []string `json:"statusTags"`
	ScoreText         string   `json:"scoreText"`
	Tags              []string `json:"tags"`
	Description       string   `json:"description"`
	EpisodeCount      int      `json:"episodeCount"`
	ReservationOnly   bool     `json:"reservationOnly"`
}

func (d *DoubanDao) GetPlayletRanking(ctx context.Context, rankType string) (dto.DoubanRecentHotResp, error) {
	return d.getPlayletRankingFromBase(ctx, hongguoBaseURL, rankType)
}

func (d *DoubanDao) getPlayletRankingFromBase(ctx context.Context, baseURL, rankType string) (dto.DoubanRecentHotResp, error) {
	path := resolveHongguoRankPath(rankType)
	client := &http.Client{Timeout: 15 * time.Second}

	page1Items, totalPages, err := fetchHongguoRankPage(ctx, client, baseURL, path, 1)
	if err != nil {
		return dto.DoubanRecentHotResp{}, err
	}

	if totalPages > hongguoMaxPages {
		totalPages = hongguoMaxPages
	}

	var extraPages [][]any
	if len(page1Items) > 0 && totalPages > 1 {
		extraCount := totalPages - 1
		extraPages = make([][]any, extraCount)
		extraErrs := make([]error, extraCount)
		var wg sync.WaitGroup
		for p := 2; p <= totalPages; p++ {
			wg.Add(1)
			go func(pageNum int) {
				defer wg.Done()
				var items []any
				var fetchErr error
				for attempt := 0; attempt < 2; attempt++ {
					if ctx.Err() != nil {
						fetchErr = ctx.Err()
						break
					}
					items, _, fetchErr = fetchHongguoRankPage(ctx, client, baseURL, path, pageNum)
					if fetchErr == nil {
						break
					}
				}
				extraPages[pageNum-2] = items
				extraErrs[pageNum-2] = fetchErr
			}(p)
		}
		wg.Wait()

		for i := 0; i < extraCount; i++ {
			if extraErrs[i] != nil || len(extraPages[i]) == 0 {
				// 保持名次连续，后续分页异常时在首个断点截断
				extraPages = extraPages[:i]
				break
			}
		}
	}

	items := mergeHongguoRankPages(page1Items, extraPages)

	return dto.DoubanRecentHotResp{
		Items: items,
		Total: len(items),
		Categories: []dto.DoubanCategory{
			{Category: "rank", Type: "all", Title: "总榜", Selected: path == "/rank/hot-ai-drama"},
			{Category: "rank", Type: "month", Title: "月榜", Selected: path == "/rank/must-watch-ai-drama"},
			{Category: "rank", Type: "week", Title: "周榜", Selected: path == "/rank/new-ai-drama"},
		},
	}, nil
}

func resolveHongguoRankPath(rankType string) string {
	switch strings.ToLower(strings.TrimSpace(rankType)) {
	case "month", "rankmonth", "月榜", "must_watch", "must-watch", "必看榜":
		return "/rank/must-watch-ai-drama"
	case "week", "rankweek", "周榜", "new", "新剧榜":
		return "/rank/new-ai-drama"
	case "search", "hot_search", "hot-search", "热搜榜":
		return "/rank/hot-search-ai-drama"
	case "followed", "collect", "收藏榜":
		return "/rank/followed-ai-drama"
	case "real", "hot_real", "hot-real", "真人剧", "真人榜":
		return "/rank/hot-real-drama"
	case "comic", "hot_comic", "hot-comic", "漫剧", "漫剧榜":
		return "/rank/hot-comic-drama"
	case "all_drama", "hot_all", "综合榜", "全部":
		return "/rank/hot-drama"
	case "prestige", "口碑榜", "臻果榜":
		return "/rank/prestige-drama"
	case "subscribe", "预约榜":
		return "/rank/subscribe-drama"
	default:
		return "/rank/hot-ai-drama"
	}
}

func fetchHongguoRankPage(ctx context.Context, client *http.Client, baseURL, path string, page int) ([]any, int, error) {
	trimmedBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	fullURL := trimmedBase + path
	if page > 1 {
		fullURL += "?page=" + strconv.Itoa(page)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, 0, err
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36")
	req.Header.Set("Referer", trimmedBase+"/")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("红果短剧排行榜请求失败: HTTP %d", resp.StatusCode)
	}

	return parseHongguoRankPage(resp.Body, trimmedBase)
}

func ParseHongguoRankHTML(r io.Reader) ([]any, error) {
	items, _, err := parseHongguoRankPage(r, hongguoBaseURL)
	return items, err
}

func parseHongguoRankPage(r io.Reader, baseURL string) ([]any, int, error) {
	body, err := io.ReadAll(io.LimitReader(r, 8<<20))
	if err != nil {
		return nil, 0, err
	}

	payload, err := decodeHongguoRouterData(body)
	if err != nil {
		return nil, 0, err
	}

	keys := make([]string, 0, len(payload.LoaderData))
	for k := range payload.LoaderData {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var content *hongguoRankContent
	for _, k := range keys {
		trimmed := bytes.TrimSpace(payload.LoaderData[k])
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		var entry hongguoLoaderEntry
		if err := json.Unmarshal(trimmed, &entry); err != nil || entry.Content == nil {
			continue
		}
		if len(entry.Content.RankList) > 0 {
			content = entry.Content
			break
		}
		if content == nil && (entry.Content.Pagination != nil || entry.Content.IsSuccess) {
			content = entry.Content
		}
	}
	if content == nil {
		return nil, 0, errors.New("未找到红果短剧榜单数据")
	}
	if !content.IsSuccess && len(content.RankList) == 0 {
		return nil, 0, errors.New("红果短剧排行榜返回失败状态")
	}

	items := make([]any, 0, len(content.RankList))
	for idx, it := range content.RankList {
		item, ok := buildHongguoRankItem(idx, it, baseURL)
		if !ok {
			continue
		}
		items = append(items, item)
	}

	totalPages := 1
	if content.Pagination != nil && content.Pagination.TotalPages > 1 {
		totalPages = content.Pagination.TotalPages
	}
	return items, totalPages, nil
}

func decodeHongguoRouterData(htmlBytes []byte) (hongguoRouterPayload, error) {
	matches := hongguoRouterDataAssignRegex.FindAllIndex(htmlBytes, -1)
	for _, m := range matches {
		start := m[1] - 1
		if start < 0 || start >= len(htmlBytes) {
			continue
		}
		var payload hongguoRouterPayload
		dec := json.NewDecoder(bytes.NewReader(htmlBytes[start:]))
		if err := dec.Decode(&payload); err == nil && len(payload.LoaderData) > 0 {
			return payload, nil
		}
	}

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(htmlBytes))
	if err == nil {
		scriptText := strings.TrimSpace(doc.Find("#__MODERN_ROUTER_DATA__").First().Text())
		if scriptText != "" {
			var payload hongguoRouterPayload
			if err := json.Unmarshal([]byte(scriptText), &payload); err == nil && len(payload.LoaderData) > 0 {
				return payload, nil
			}
		}
	}

	return hongguoRouterPayload{}, errors.New("解析红果短剧页面数据失败")
}

func buildHongguoRankItem(idx int, it hongguoRankListItem, baseURL string) (map[string]any, bool) {
	title := strings.TrimSpace(it.Title)
	if title == "" {
		return nil, false
	}

	vodID := strings.TrimSpace(it.SeriesID)
	if vodID == "" {
		vodID = strings.TrimSpace(it.ID)
	}

	detailHref := strings.TrimSpace(it.Href)
	if detailHref == "" && vodID != "" {
		detailHref = "/detail?series_id=" + url.QueryEscape(vodID)
	}
	detailURL := resolveHongguoURL(detailHref, baseURL)
	coverURL := resolveHongguoURL(it.Cover, baseURL)

	rankNum := it.Rank
	if rankNum <= 0 {
		rankNum = idx + 1
	}

	genres, actors := splitHongguoTags(it.Tags, title)
	brief := strings.TrimSpace(it.Description)
	remarks := formatHongguoRemarks(it)

	subtitleParts := make([]string, 0, 2)
	if len(genres) > 0 {
		subtitleParts = append(subtitleParts, strings.Join(genres, " / "))
	}
	if actors != "" {
		subtitleParts = append(subtitleParts, actors)
	}
	cardSubtitle := strings.Join(subtitleParts, " · ")
	if cardSubtitle == "" {
		cardSubtitle = brief
	}

	rawHot := strings.TrimSpace(it.HeatText)
	if rawHot == "" {
		rawHot = strings.TrimSpace(it.PrimaryMetricText)
	}
	hits, hotText := parseHongguoHeat(rawHot)
	if hotText == "" && hits > 0 {
		hotText = formatHongguoHot(int(hits), "")
	}

	item := map[string]any{
		"id":            vodID,
		"rank":          rankNum,
		"title":         title,
		"card_subtitle": cardSubtitle,
		"subtitle":      cardSubtitle,
		"episodes_info": remarks,
		"remarks":       remarks,
		"actors":        actors,
		"brief":         brief,
		"hits":          hits,
		"hot":           hotText,
		"cover_url":     coverURL,
		"cover":         coverURL,
		"url":           detailURL,
		"pic": map[string]any{
			"normal": coverURL,
			"large":  coverURL,
		},
	}

	if score := parseHongguoScore(it.ScoreText); score > 0 {
		item["rating"] = map[string]any{
			"value": score,
		}
	}
	return item, true
}

func mergeHongguoRankPages(firstPage []any, extraPages [][]any) []any {
	totalCap := len(firstPage)
	for _, p := range extraPages {
		totalCap += len(p)
	}
	merged := make([]any, 0, totalCap)
	seen := make(map[string]struct{}, totalCap)

	appendPage := func(pageItems []any) {
		for _, raw := range pageItems {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			key, _ := m["id"].(string)
			key = strings.TrimSpace(key)
			if key == "" {
				key, _ = m["title"].(string)
				key = strings.TrimSpace(key)
			}
			if key != "" {
				if _, exists := seen[key]; exists {
					continue
				}
				seen[key] = struct{}{}
			}
			m["rank"] = len(merged) + 1
			merged = append(merged, m)
		}
	}

	appendPage(firstPage)
	for _, pageItems := range extraPages {
		appendPage(pageItems)
	}
	return merged
}

func splitHongguoTags(tags []string, title string) ([]string, string) {
	var genres []string
	seenGenres := make(map[string]struct{})
	var actorParts []string

	for _, rawTag := range tags {
		tag := strings.TrimSpace(rawTag)
		if tag == "" || tag == "未知" || tag == "短剧" {
			continue
		}
		if strings.Contains(tag, " · ") {
			if cleaned := cleanHongguoActors(tag, title); cleaned != "" {
				actorParts = append(actorParts, cleaned)
			}
			continue
		}
		if _, exists := seenGenres[tag]; !exists {
			seenGenres[tag] = struct{}{}
			genres = append(genres, tag)
		}
	}

	return genres, strings.Join(actorParts, " / ")
}

func formatHongguoRemarks(it hongguoRankListItem) string {
	if it.EpisodeCount > 0 {
		return fmt.Sprintf("全%d集", it.EpisodeCount)
	}
	if it.ReservationOnly {
		return "预约中"
	}
	var parts []string
	for _, tag := range it.StatusTags {
		tag = strings.TrimSpace(tag)
		if tag != "" {
			parts = append(parts, tag)
		}
	}
	return strings.Join(parts, " · ")
}

func parseHongguoHeat(raw string) (int64, string) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasSuffix(s, "分") {
		return 0, ""
	}
	for _, suffix := range []string{"最高热度", "热度", "热搜", "期待", "收藏", "人气"} {
		s = strings.TrimSuffix(s, suffix)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, ""
	}
	matches := hongguoHeatRegex.FindStringSubmatch(s)
	if len(matches) < 2 {
		return 0, s
	}
	val, err := strconv.ParseFloat(matches[1], 64)
	if err != nil || val <= 0 {
		return 0, s
	}
	unit := ""
	if len(matches) >= 3 {
		unit = matches[2]
	}
	var hits int64
	switch unit {
	case "亿":
		hits = int64(math.Round(val * 100000000))
	case "万":
		hits = int64(math.Round(val * 10000))
	default:
		hits = int64(math.Round(val))
	}
	return hits, matches[1] + unit
}

func parseHongguoScore(raw string) float64 {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, "分")
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 || v > 10 {
		return 0
	}
	return v
}

func resolveHongguoURL(raw, baseURL string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw
	}
	if strings.HasPrefix(raw, "//") {
		return "https:" + raw
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	return strings.TrimRight(baseURL, "/") + raw
}

func cleanHongguoActors(raw, title string) string {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.ReplaceAll(cleaned, " · ", "/")
	cleaned = strings.Trim(cleaned, "/\\|·,， ")
	if cleaned == "" || cleaned == "未知" || cleaned == "内详" {
		return ""
	}
	if normalizeTextForCompare(cleaned) == normalizeTextForCompare(title) {
		return ""
	}
	parts := strings.FieldsFunc(cleaned, func(r rune) bool {
		return r == '/' || r == '＆' || r == '&' || r == '、' || r == ',' || r == '，'
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || p == "未知" || p == "内详" {
			continue
		}
		if normalizeTextForCompare(p) == normalizeTextForCompare(title) {
			continue
		}
		out = append(out, p)
	}
	return strings.Join(out, " / ")
}

func normalizeTextForCompare(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func formatHongguoHot(hits int, raw string) string {
	return formatHotCount(int64(hits), raw)
}

func formatHotCount(hits int64, raw string) string {
	if hits >= 100000000 {
		val := float64(hits) / 100000000.0
		return fmt.Sprintf("%.1f亿", val)
	}
	if hits >= 10000 {
		val := float64(hits) / 10000.0
		return fmt.Sprintf("%.1f万", val)
	}
	if hits > 0 {
		return strconv.FormatInt(hits, 10)
	}
	return strings.TrimSpace(raw)
}

type lrtsRankResponse struct {
	APIStatus int    `json:"apiStatus"`
	Status    int    `json:"status"`
	Msg       string `json:"msg"`
	Data      struct {
		List []lrtsRankItem `json:"list"`
	} `json:"data"`
}

type lrtsRankItem struct {
	ID             int64   `json:"id"`
	Name           string  `json:"name"`
	Cover          string  `json:"cover"`
	Author         string  `json:"author"`
	Announcer      string  `json:"announcer"`
	AnnouncerName  string  `json:"announcerName"`
	Desc           string  `json:"desc"`
	RecReason      string  `json:"recReason"`
	ShortRecReason string  `json:"shortRecReason"`
	TypeName       string  `json:"typeName"`
	CoreLabel      string  `json:"coreLabel"`
	Hot            int64   `json:"hot"`
	Score          float64 `json:"score"`
	State          int     `json:"state"`
	EntityType     int     `json:"entityType"`
}

func (d *DoubanDao) GetAudiobookRanking(ctx context.Context, category, rankType string) (dto.DoubanRecentHotResp, error) {
	rankID := "75"
	rangeType := "1"

	switch strings.ToLower(strings.TrimSpace(category)) {
	case "new", "新书榜":
		rankID = "738"
	case "search", "热搜榜":
		rankID = "77"
	case "praise", "好评榜":
		rankID = "76"
	case "collect", "收藏榜":
		rankID = "14479"
	case "finish", "完结榜":
		rankID = "739"
	case "free", "免费榜":
		rankID = "14481"
	}

	switch strings.ToLower(strings.TrimSpace(rankType)) {
	case "month", "月榜":
		rangeType = "2"
	case "all", "总榜":
		rangeType = "3"
	case "week", "周榜", "":
		rangeType = "1"
	}

	query := url.Values{}
	query.Set("rankId", rankID)
	query.Set("rangeType", rangeType)
	query.Set("pageSize", "100")

	fullURL := strings.TrimRight(lrtsBaseURL, "/") + "/api/ranking/resList?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return dto.DoubanRecentHotResp{}, err
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36")
	req.Header.Set("Referer", lrtsBaseURL+"/discover/ranking")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return dto.DoubanRecentHotResp{}, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return dto.DoubanRecentHotResp{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return dto.DoubanRecentHotResp{}, fmt.Errorf("懒人听书排行榜请求失败: HTTP %d", resp.StatusCode)
	}

	items, err := ParseLrtsRankJSON(raw)
	if err != nil {
		return dto.DoubanRecentHotResp{}, err
	}

	return dto.DoubanRecentHotResp{
		Items: items,
		Total: len(items),
		Categories: []dto.DoubanCategory{
			{Category: "hot", Type: "week", Title: "周榜", Selected: rankID == "75" && rangeType == "1"},
			{Category: "hot", Type: "month", Title: "月榜", Selected: rankID == "75" && rangeType == "2"},
			{Category: "hot", Type: "all", Title: "总榜", Selected: rankID == "75" && rangeType == "3"},
		},
	}, nil
}

func ParseLrtsRankJSON(raw []byte) ([]any, error) {
	var parsed lrtsRankResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if parsed.Status != 0 && parsed.APIStatus != 0 {
		if strings.TrimSpace(parsed.Msg) != "" {
			return nil, errors.New(parsed.Msg)
		}
		return nil, errors.New("懒人听书排行榜返回异常状态")
	}

	items := make([]any, 0, len(parsed.Data.List))
	for idx, it := range parsed.Data.List {
		title := strings.TrimSpace(it.Name)
		if title == "" {
			continue
		}

		coverURL := strings.TrimSpace(it.Cover)
		if strings.HasPrefix(coverURL, "//") {
			coverURL = "https:" + coverURL
		}

		announcer := strings.TrimSpace(it.Announcer)
		if announcer == "" {
			announcer = strings.TrimSpace(it.AnnouncerName)
		}
		author := strings.TrimSpace(it.Author)
		typeName := strings.TrimSpace(it.TypeName)

		var subtitleParts []string
		if typeName != "" {
			subtitleParts = append(subtitleParts, typeName)
		}
		if author != "" {
			subtitleParts = append(subtitleParts, "作者: "+author)
		}
		if announcer != "" {
			subtitleParts = append(subtitleParts, "主播: "+announcer)
		}

		brief := strings.TrimSpace(it.RecReason)
		if brief == "" {
			brief = strings.TrimSpace(it.ShortRecReason)
		}
		if brief == "" {
			brief = strings.TrimSpace(it.Desc)
		}

		cardSubtitle := strings.Join(subtitleParts, " · ")
		if cardSubtitle == "" {
			cardSubtitle = brief
		}

		remarks := strings.TrimSpace(it.ShortRecReason)
		if remarks == "" {
			remarks = strings.TrimSpace(it.CoreLabel)
		}
		if remarks == "" {
			switch it.State {
			case 2:
				remarks = "完结"
			case 1:
				remarks = "连载"
			}
		}

		detailPath := "/book/"
		if it.EntityType == 2 {
			detailPath = "/album/"
		}
		detailURL := ""
		if it.ID > 0 {
			detailURL = strings.TrimRight(lrtsBaseURL, "/") + detailPath + strconv.FormatInt(it.ID, 10)
		}

		record := map[string]any{
			"id":            strconv.FormatInt(it.ID, 10),
			"rank":          idx + 1,
			"title":         title,
			"card_subtitle": cardSubtitle,
			"subtitle":      cardSubtitle,
			"episodes_info": remarks,
			"remarks":       remarks,
			"author":        author,
			"announcer":     announcer,
			"brief":         brief,
			"hits":          it.Hot,
			"hot":           formatHotCount(it.Hot, ""),
			"cover_url":     coverURL,
			"cover":         coverURL,
			"url":           detailURL,
			"pic": map[string]any{
				"normal": coverURL,
				"large":  coverURL,
			},
		}
		if it.Score > 0 {
			record["rating"] = map[string]any{
				"value": it.Score,
			}
		}
		items = append(items, record)
	}

	return items, nil
}
