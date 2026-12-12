package middleware

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

const defaultRequestInspectConfigPath = "/data/request_inspect.json"

type RequestInspectConfig struct {
	Enabled         bool     `json:"enabled"`
	DumpDir         string   `json:"dump_dir"`
	DumpAll         bool     `json:"dump_all"`
	DumpUsers       []string `json:"dump_users"`
	DumpModels      []string `json:"dump_models"`
	DumpPaths       []string `json:"dump_paths"`
	DumpMinBodyKB   int      `json:"dump_min_body_kb"`
	MaxDumpBodyKB   int      `json:"max_dump_body_kb"`
	MaxFilesKeep    int      `json:"max_files_keep"`
	BlockEnabled    bool     `json:"block_enabled"`
	BlockMaxBodyKB  int      `json:"block_max_body_kb"`
	BlockUsers      []string `json:"block_users"`
	BlockModels     []string `json:"block_models"`
	BlockKeywords   []string `json:"block_keywords"`
	BlockStatusCode int      `json:"block_status_code"`
	BlockMessage    string   `json:"block_message"`
}

type requestDumpRecord struct {
	Timestamp   string            `json:"timestamp"`
	RequestID   string            `json:"request_id"`
	Action      string            `json:"action"`
	BlockReason string            `json:"block_reason,omitempty"`
	UserID      int               `json:"user_id"`
	Username    string            `json:"username"`
	TokenName   string            `json:"token_name"`
	Group       string            `json:"group"`
	ClientIP    string            `json:"client_ip"`
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	Model       string            `json:"model"`
	BodyBytes   int64             `json:"body_bytes"`
	Truncated   bool              `json:"truncated"`
	Headers     map[string]string `json:"headers"`
	Body        string            `json:"body"`
}

type dumpWriteTask struct {
	dir          string
	maxFilesKeep int
	record       requestDumpRecord
}

var (
	inspectCfgMu      sync.RWMutex
	inspectCfgCached  *RequestInspectConfig
	inspectCfgChecked time.Time
	inspectCfgModTime time.Time

	dumpQueueOnce sync.Once
	dumpQueue     chan dumpWriteTask
	dumpWriteCnt  uint64
)

func initDumpWorker() {
	dumpQueueOnce.Do(func() {
		dumpQueue = make(chan dumpWriteTask, 256)
		go func() {
			for task := range dumpQueue {
				writeDumpFile(task)
			}
		}()
	})
}

func getRequestInspectConfig() *RequestInspectConfig {
	now := time.Now()
	inspectCfgMu.RLock()
	if now.Sub(inspectCfgChecked) < 5*time.Second {
		cfg := inspectCfgCached
		inspectCfgMu.RUnlock()
		return cfg
	}
	inspectCfgMu.RUnlock()

	inspectCfgMu.Lock()
	defer inspectCfgMu.Unlock()
	if now.Sub(inspectCfgChecked) < 5*time.Second {
		return inspectCfgCached
	}
	inspectCfgChecked = now

	cfgPath := os.Getenv("REQUEST_INSPECT_CONFIG")
	if cfgPath == "" {
		cfgPath = defaultRequestInspectConfigPath
	}
	fi, err := os.Stat(cfgPath)
	if err != nil {
		inspectCfgCached = nil
		inspectCfgModTime = time.Time{}
		return nil
	}
	if inspectCfgCached != nil && fi.ModTime().Equal(inspectCfgModTime) {
		return inspectCfgCached
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return inspectCfgCached
	}
	var parsed RequestInspectConfig
	if err := json.Unmarshal(raw, &parsed); err != nil {
		common.SysError("failed to parse request_inspect.json: " + err.Error())
		return inspectCfgCached
	}
	if parsed.DumpDir == "" {
		parsed.DumpDir = "/data/request-dumps"
	}
	if parsed.MaxDumpBodyKB <= 0 {
		parsed.MaxDumpBodyKB = 512
	}
	if parsed.MaxFilesKeep <= 0 {
		parsed.MaxFilesKeep = 1000
	}
	if parsed.BlockStatusCode < 400 || parsed.BlockStatusCode > 599 {
		parsed.BlockStatusCode = http.StatusBadRequest
	}
	if parsed.BlockMessage == "" {
		parsed.BlockMessage = "Request blocked by gateway inspection policy"
	}
	inspectCfgCached = &parsed
	inspectCfgModTime = fi.ModTime()
	return inspectCfgCached
}

func matchAnyFold(val string, list []string) bool {
	if val == "" || len(list) == 0 {
		return false
	}
	low := strings.ToLower(strings.TrimSpace(val))
	for _, item := range list {
		itemLow := strings.ToLower(strings.TrimSpace(item))
		if itemLow == "" {
			continue
		}
		if itemLow == "*" || low == itemLow || strings.HasPrefix(low, itemLow) {
			return true
		}
	}
	return false
}

func extractModelQuick(c *gin.Context, sample []byte) string {
	if m := c.GetString("original_model"); m != "" {
		return m
	}
	// Gemini path: /v1beta/models/{model}:{action}
	p := c.Request.URL.Path
	if idx := strings.Index(p, "/models/"); idx >= 0 {
		rest := p[idx+len("/models/"):]
		if colon := strings.IndexByte(rest, ':'); colon > 0 {
			return rest[:colon]
		}
		if rest != "" {
			return rest
		}
	}
	if len(sample) > 0 {
		var tmp struct {
			Model string `json:"model"`
		}
		if json.Unmarshal(sample, &tmp) == nil && tmp.Model != "" {
			return tmp.Model
		}
	}
	return ""
}

func sanitizeHeaders(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, vals := range h {
		low := strings.ToLower(k)
		if low == "authorization" || low == "x-api-key" || low == "x-goog-api-key" || low == "cookie" {
			out[k] = "***REDACTED***"
			continue
		}
		out[k] = strings.Join(vals, ", ")
	}
	return out
}

func sanitizeFilenamePart(s string) string {
	if s == "" {
		return "unknown"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
		if b.Len() >= 32 {
			break
		}
	}
	return b.String()
}

func writeDumpFile(task dumpWriteTask) {
	dayDir := filepath.Join(task.dir, time.Now().Format("2006-01-02"))
	if err := os.MkdirAll(dayDir, 0o755); err != nil {
		return
	}
	reqTail := task.record.RequestID
	if len(reqTail) > 10 {
		reqTail = reqTail[len(reqTail)-10:]
	}
	name := fmt.Sprintf("%s_%s_%s_%s_%s.json",
		time.Now().Format("150405"),
		task.record.Action,
		sanitizeFilenamePart(task.record.Username),
		sanitizeFilenamePart(task.record.Model),
		sanitizeFilenamePart(reqTail),
	)
	data, err := json.MarshalIndent(task.record, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dayDir, name), data, 0o600)

	if atomic.AddUint64(&dumpWriteCnt, 1)%100 == 0 {
		cleanupOldDumps(task.dir, task.maxFilesKeep)
	}
}

func cleanupOldDumps(rootDir string, maxKeep int) {
	type fileEntry struct {
		path    string
		modTime time.Time
	}
	var files []fileEntry
	_ = filepath.WalkDir(rootDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			files = append(files, fileEntry{path: path, modTime: info.ModTime()})
		}
		return nil
	})
	if len(files) <= maxKeep {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.Before(files[j].modTime)
	})
	for i := 0; i < len(files)-maxKeep; i++ {
		_ = os.Remove(files[i].path)
	}
}

// RequestInspectAndDump 热加载请求落盘审计与前置拦截中间件（配置路径 /data/request_inspect.json，5s热生效）
func RequestInspectAndDump() gin.HandlerFunc {
	initDumpWorker()
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodPost {
			c.Next()
			return
		}
		cfg := getRequestInspectConfig()
		if cfg == nil || !cfg.Enabled {
			c.Next()
			return
		}

		userID := c.GetInt("id")
		userIDStr := strconv.Itoa(userID)
		username := c.GetString("username")
		tokenName := c.GetString("token_name")
		group := c.GetString("group")
		reqPath := c.Request.URL.Path

		// 先按低开销维度预判是否可能命中任何规则，避免对完全不匹配的请求提前读体
		needBodyCheck := cfg.DumpAll ||
			cfg.DumpMinBodyKB > 0 ||
			matchAnyFold(username, cfg.DumpUsers) ||
			matchAnyFold(userIDStr, cfg.DumpUsers) ||
			matchAnyFold(reqPath, cfg.DumpPaths) ||
			len(cfg.DumpModels) > 0 ||
			cfg.BlockEnabled

		if !needBodyCheck {
			c.Next()
			return
		}

		storage, err := common.GetBodyStorage(c)
		if err != nil || storage == nil {
			c.Next()
			return
		}

		bodySize := storage.Size()
		maxRead := int64(cfg.MaxDumpBodyKB) * 1024
		var sample []byte
		truncated := false
		if reader, rErr := storage.NewReader(); rErr == nil {
			limited := io.LimitReader(reader, maxRead)
			sample, _ = io.ReadAll(limited)
			_ = reader.Close()
			if bodySize > int64(len(sample)) {
				truncated = true
			}
		}

		modelName := extractModelQuick(c, sample)

		// 1. 检查是否触发拦截
		blockReason := ""
		if cfg.BlockEnabled {
			if matchAnyFold(username, cfg.BlockUsers) || matchAnyFold(userIDStr, cfg.BlockUsers) {
				blockReason = "blocked_user:" + username
			} else if matchAnyFold(modelName, cfg.BlockModels) {
				blockReason = "blocked_model:" + modelName
			} else if cfg.BlockMaxBodyKB > 0 && bodySize > int64(cfg.BlockMaxBodyKB)*1024 {
				blockReason = fmt.Sprintf("body_too_large:%dKB>%dKB", bodySize/1024, cfg.BlockMaxBodyKB)
			} else if len(cfg.BlockKeywords) > 0 && len(sample) > 0 {
				lowBody := strings.ToLower(string(sample))
				for _, kw := range cfg.BlockKeywords {
					kwLow := strings.ToLower(strings.TrimSpace(kw))
					if kwLow != "" && strings.Contains(lowBody, kwLow) {
						blockReason = "blocked_keyword:" + kw
						break
					}
				}
			}
		}

		shouldDump := blockReason != "" ||
			cfg.DumpAll ||
			matchAnyFold(username, cfg.DumpUsers) ||
			matchAnyFold(userIDStr, cfg.DumpUsers) ||
			matchAnyFold(modelName, cfg.DumpModels) ||
			matchAnyFold(reqPath, cfg.DumpPaths) ||
			(cfg.DumpMinBodyKB > 0 && bodySize >= int64(cfg.DumpMinBodyKB)*1024)

		if shouldDump {
			action := "dumped"
			if blockReason != "" {
				action = "blocked"
			}
			rec := requestDumpRecord{
				Timestamp:   time.Now().Format(time.RFC3339),
				RequestID:   c.GetString(common.RequestIdKey),
				Action:      action,
				BlockReason: blockReason,
				UserID:      userID,
				Username:    username,
				TokenName:   tokenName,
				Group:       group,
				ClientIP:    c.ClientIP(),
				Method:      c.Request.Method,
				Path:        reqPath,
				Model:       modelName,
				BodyBytes:   bodySize,
				Truncated:   truncated,
				Headers:     sanitizeHeaders(c.Request.Header),
				Body:        string(sample),
			}
			select {
			case dumpQueue <- dumpWriteTask{dir: cfg.DumpDir, maxFilesKeep: cfg.MaxFilesKeep, record: rec}:
			default:
			}
		}

		if blockReason != "" {
			common.SysLog(fmt.Sprintf("[RequestInspect] blocked req=%s user=%s(%d) model=%s bytes=%d reason=%s",
				c.GetString(common.RequestIdKey), username, userID, modelName, bodySize, blockReason))
			c.JSON(cfg.BlockStatusCode, gin.H{
				"error": gin.H{
					"message": cfg.BlockMessage + " (" + blockReason + ")",
					"type":    "request_inspection_blocked",
					"code":    "request_blocked",
				},
			})
			c.Abort()
			return
		}

		c.Next()
	}
}
