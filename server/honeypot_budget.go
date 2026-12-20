// B12（0.1.8 新特性重写，无源码）：消耗型蜜罐资源阈值策略（默认关闭，可配）。
// 设计依据：《反蜜罐的一些思考（1）》§2.4：单漏洞方向连续 3 轮无新增有效证据 → 暂停；
// 单资产累计 9 轮无新增有效成果 → 停止该资产分支。阈值是校准起点而非普适真理。
// 注意：本文件只提供配置读取与纯策略判定；引擎自动暂停/停止接线未在本批完成（见台账偏差）。
package server

import (
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

const (
	settingHoneypotBudgetEnabled = "honeypot_budget_enabled"
	settingHoneypotVulnRounds    = "honeypot_vuln_no_progress_rounds"
	settingHoneypotAssetRounds   = "honeypot_asset_no_progress_rounds"
)

// HoneypotBudgetConfig 是消耗型阈值配置。
type HoneypotBudgetConfig struct {
	Enabled    bool
	VulnRounds int
	AssetRounds int
}

// honeypotBudgetConfig 读取配置（默认关闭；阈值默认 3/9）。
func honeypotBudgetConfig(pg *db.DB) HoneypotBudgetConfig {
	cfg := HoneypotBudgetConfig{Enabled: false, VulnRounds: 3, AssetRounds: 9}
	if pg == nil {
		return cfg
	}
	cfg.Enabled = pg.GetBool(settingHoneypotBudgetEnabled, false)
	if v := settingIntValue(pg, settingHoneypotVulnRounds, 3); v > 0 {
		cfg.VulnRounds = v
	}
	if v := settingIntValue(pg, settingHoneypotAssetRounds, 9); v > 0 {
		cfg.AssetRounds = v
	}
	return cfg
}

// HoneypotBudgetAction 返回对当前进度的处置：""（继续）/ "pause"（暂停漏洞方向）/ "stop"（停止资产分支）。
func HoneypotBudgetAction(cfg HoneypotBudgetConfig, vulnNoProgressRounds, assetNoProgressRounds int) string {
	if !cfg.Enabled {
		return ""
	}
	if cfg.AssetRounds > 0 && assetNoProgressRounds >= cfg.AssetRounds {
		return "stop"
	}
	if cfg.VulnRounds > 0 && vulnNoProgressRounds >= cfg.VulnRounds {
		return "pause"
	}
	return ""
}

func settingIntValue(pg *db.DB, key string, def int) int {
	raw, ok, err := pg.GetSetting(key)
	if err != nil || !ok {
		return def
	}
	if v, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && v > 0 {
		return v
	}
	return def
}
