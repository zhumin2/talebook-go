package main

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// handleMokeProgress implements the progress endpoint used by Moke's
// readest-reader integration. The payload schema is
// moke.readest.progress.v1; it is stored verbatim so location, section_href,
// page and fraction survive a round trip, and mirrored into the compact
// Progress record used by /api/book/{id}/readstate and /v1/leaderboard.
func handleMokeProgress(w http.ResponseWriter, r *http.Request) {
	b, ok := numericID(r, "/progress")
	if !ok {
		apiErr(w, http.StatusNotFound, "book.not_found", "书籍不存在")
		return
	}
	sid := stableID(b)
	userID := sessionUser(r)

	switch r.Method {
	case http.MethodGet:
		raw, found := stateStore.GetReaderProgress(userID, sid)
		if !found {
			okResp(w, map[string]interface{}{"progress": nil, "update_time": nil})
			return
		}
		var p map[string]interface{}
		if err := json.Unmarshal(raw, &p); err != nil {
			okResp(w, map[string]interface{}{"progress": nil, "update_time": nil})
			return
		}
		okResp(w, map[string]interface{}{"progress": p, "update_time": p["updated_at"]})

	case http.MethodPost:
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			apiErr(w, http.StatusBadRequest, "params.invalid", "请求体读取失败")
			return
		}
		var env struct {
			Progress json.RawMessage `json:"progress"`
		}
		if err := json.Unmarshal(body, &env); err != nil || len(env.Progress) == 0 || string(env.Progress) == "null" {
			apiErr(w, http.StatusBadRequest, "params.invalid", "缺少 progress 字段")
			return
		}
		var p map[string]interface{}
		if err := json.Unmarshal(env.Progress, &p); err != nil {
			apiErr(w, http.StatusBadRequest, "params.invalid", "progress 不是合法对象")
			return
		}
		if p["schema"] != "moke.readest.progress.v1" {
			apiErr(w, http.StatusBadRequest, "params.invalid", "不支持的 progress schema")
			return
		}
		if _, ok := p["updated_at"].(string); !ok {
			p["updated_at"] = time.Now().UTC().Format(time.RFC3339)
		}
		raw, err := json.Marshal(p)
		if err != nil {
			apiErr(w, http.StatusInternalServerError, "server.error", "进度序列化失败")
			return
		}
		if err := stateStore.SetReaderProgress(userID, sid, raw); err != nil {
			apiErr(w, http.StatusInternalServerError, "server.error", err.Error())
			return
		}

		compact := Progress{
			BookID:    sid,
			Chapter:   int(toFloat(p["page"])),
			Offset:    0,
			Percent:   progressPercent(p),
			Status:    "reading",
			UpdatedAt: time.Now().UTC(),
		}
		if ts, ok := p["updated_at"].(string); ok {
			if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
				compact.UpdatedAt = parsed.UTC()
			}
		}
		if err := stateStore.SetProgress(userID, compact); err != nil {
			apiErr(w, http.StatusInternalServerError, "server.error", err.Error())
			return
		}
		stateStore.emit("reading.progress", userID, sid, p)
		okResp(w, map[string]interface{}{"progress": p, "update_time": p["updated_at"]})

	default:
		apiErr(w, http.StatusMethodNotAllowed, "method.not_allowed", "仅支持 GET/POST")
	}
}

func toFloat(v interface{}) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

func progressPercent(p map[string]interface{}) float64 {
	if f, ok := p["fraction"].(float64); ok && f > 0 {
		if f <= 1 {
			f *= 100
		}
		if f > 100 {
			f = 100
		}
		return f
	}
	if v, ok := p["progress"].(float64); ok && v > 0 {
		if v <= 1 {
			v *= 100
		}
		if v > 100 {
			v = 100
		}
		return v
	}
	page, total := toFloat(p["page"]), toFloat(p["total_pages"])
	if total > 0 {
		return page / total * 100
	}
	return 0
}
