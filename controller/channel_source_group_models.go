package controller

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

type parsedUpstreamCatalogModel struct {
	ModelName              string
	DisplayName            string
	Description            string
	VendorID               int
	VendorName             string
	OwnerBy                string
	Tags                   string
	QuotaType              int
	BillingMode            string
	BillingExpr            string
	BillingExprSummary     string
	ModelRatio             float64
	CompletionRatio        float64
	CacheRatio             *float64
	CreateCacheRatio       *float64
	ImageRatio             *float64
	AudioRatio             *float64
	AudioCompletionRatio   *float64
	ModelPrice             float64
	UserGroupPrices        map[string]float64
	EnableGroups           []string
	SupportedEndpointTypes []string
	Aliases                []string
	ModelNote              string
	MediaResolutionRatios  map[string]float64
	MediaFeatureRatios     map[string]float64
	MediaCapabilities      []string
}

type parsedV1ModelItem struct {
	ID                     string   `json:"id"`
	OwnedBy                string   `json:"owned_by"`
	DisplayName            string   `json:"display_name"`
	SupportedEndpointTypes []string `json:"supported_endpoint_types"`
}

var (
	reFixedTierExpr    = regexp.MustCompile(`^\s*tier\(\s*"[^"]*"\s*,\s*([0-9]+(?:\.[0-9]+)?)(?:\s*\+\s*u\("[^"]+"\)\s*\*\s*0)?\s*\)\s*$`)
	reTokenTierExprP   = regexp.MustCompile(`\bp\s*\*\s*([0-9]+(?:\.[0-9]+)?)`)
	reTokenTierExprC   = regexp.MustCompile(`\bc\s*\*\s*([0-9]+(?:\.[0-9]+)?)`)
	reTokenTierExprCR  = regexp.MustCompile(`\bcr\s*\*\s*([0-9]+(?:\.[0-9]+)?)`)
	reTokenTierExprCC  = regexp.MustCompile(`\bcc\s*\*\s*([0-9]+(?:\.[0-9]+)?)`)
	reResSecondsBranch = regexp.MustCompile(`tier\(\s*"([^"]+)"\s*,\s*(?:([0-9]+(?:\.[0-9]+)?)\s*\+\s*u\("seconds"\)\s*\*\s*0|u\("seconds"\)\s*\*\s*([0-9]+(?:\.[0-9]+)?)|([0-9]+(?:\.[0-9]+)?))\s*\)`)
)

func roundPrice6(v float64) float64 {
	return math.Round(v*1000000) / 1000000
}

func floatPtr(v float64) *float64 {
	val := roundPrice6(v)
	return &val
}

// summarizeBillingExpr 解析 NewAPI tiered_expr 表达式并提取可读价格说明与等效倍率/单价
func summarizeBillingExpr(expr string, groupRatio float64, discountScale float64) (summary string, fixedCallPrice *float64, inPerM *float64, outPerM *float64, crPerM *float64, ccPerM *float64) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return "", nil, nil, nil, nil, nil
	}
	if groupRatio <= 0 {
		groupRatio = 1.0
	}
	if discountScale <= 0 {
		discountScale = 1.0
	}
	effScale := groupRatio * discountScale

	// 1. 纯固定按次表达式: tier("base", 10.8) 或 tier("base", 8 + u("seconds") * 0)
	if m := reFixedTierExpr.FindStringSubmatch(trimmed); len(m) == 2 {
		if val, err := strconv.ParseFloat(m[1], 64); err == nil && val > 0 {
			fixedCallPrice = &val
			effVal := roundPrice6(val * effScale)
			if math.Abs(effScale-1.0) > 1e-5 {
				summary = fmt.Sprintf("固定单价 $%g/次 (折算 $%g/次)", val, effVal)
			} else {
				summary = fmt.Sprintf("固定单价 $%g/次", val)
			}
			return summary, fixedCallPrice, nil, nil, nil, nil
		}
	}

	// 2. Token 阶梯公式: tier("base", p * 1.4 + c * 5.6 + cr * 0.028 + cc * 0.0119)
	if mP := reTokenTierExprP.FindStringSubmatch(trimmed); len(mP) == 2 {
		if pVal, err := strconv.ParseFloat(mP[1], 64); err == nil && pVal > 0 {
			inPerM = &pVal
			parts := []string{fmt.Sprintf("输入 $%g/M", roundPrice6(pVal*effScale))}
			if mC := reTokenTierExprC.FindStringSubmatch(trimmed); len(mC) == 2 {
				if cVal, err := strconv.ParseFloat(mC[1], 64); err == nil && cVal > 0 {
					outPerM = &cVal
					parts = append(parts, fmt.Sprintf("输出 $%g/M", roundPrice6(cVal*effScale)))
				}
			}
			if mCR := reTokenTierExprCR.FindStringSubmatch(trimmed); len(mCR) == 2 {
				if crVal, err := strconv.ParseFloat(mCR[1], 64); err == nil && crVal >= 0 {
					crPerM = &crVal
					parts = append(parts, fmt.Sprintf("缓存读 $%g/M", roundPrice6(crVal*effScale)))
				}
			}
			if mCC := reTokenTierExprCC.FindStringSubmatch(trimmed); len(mCC) == 2 {
				if ccVal, err := strconv.ParseFloat(mCC[1], 64); err == nil && ccVal >= 0 {
					ccPerM = &ccVal
					parts = append(parts, fmt.Sprintf("缓存写 $%g/M", roundPrice6(ccVal*effScale)))
				}
			}
			if strings.Contains(trimmed, "weekday") || strings.Contains(trimmed, "hour") {
				parts = append(parts, "含闲时折扣规则")
			}
			return strings.Join(parts, " · "), nil, inPerM, outPerM, crPerM, ccPerM
		}
	}

	// 3. 按秒 / 分辨率多分支表达式
	matches := reResSecondsBranch.FindAllStringSubmatch(trimmed, -1)
	if len(matches) > 0 {
		branchParts := make([]string, 0, len(matches))
		for _, sub := range matches {
			tierName := sub[1]
			if sub[2] != "" {
				if v, err := strconv.ParseFloat(sub[2], 64); err == nil {
					branchParts = append(branchParts, fmt.Sprintf("%s: $%g/次", tierName, roundPrice6(v*effScale)))
				}
			} else if sub[3] != "" {
				if v, err := strconv.ParseFloat(sub[3], 64); err == nil {
					if tierName == "base" {
						branchParts = append(branchParts, fmt.Sprintf("$%g/秒", roundPrice6(v*effScale)))
					} else {
						branchParts = append(branchParts, fmt.Sprintf("%s: $%g/秒", tierName, roundPrice6(v*effScale)))
					}
				}
			} else if sub[4] != "" {
				if v, err := strconv.ParseFloat(sub[4], 64); err == nil {
					if tierName == "base" {
						branchParts = append(branchParts, fmt.Sprintf("$%g/次", roundPrice6(v*effScale)))
					} else {
						branchParts = append(branchParts, fmt.Sprintf("%s: $%g/次", tierName, roundPrice6(v*effScale)))
					}
				}
			}
		}
		if len(branchParts) > 0 {
			return strings.Join(branchParts, " | "), nil, nil, nil, nil, nil
		}
	}

	return trimmed, nil, nil, nil, nil, nil
}

// parseNewAPIPricingCatalog 从上游 /api/pricing 或 /api/ratio_config 响应中提取完整模型目录与定价元数据
func parseNewAPIPricingCatalog(raw []byte) []parsedUpstreamCatalogModel {
	if len(raw) == 0 {
		return nil
	}

	var envelope struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
		Vendors []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"vendors"`
	}
	if json.Unmarshal(raw, &envelope) != nil || len(envelope.Data) == 0 {
		return nil
	}

	vendorMap := make(map[int]string, len(envelope.Vendors))
	for _, v := range envelope.Vendors {
		if v.ID != 0 && strings.TrimSpace(v.Name) != "" {
			vendorMap[v.ID] = strings.TrimSpace(v.Name)
		}
	}

	// Case 1: /api/pricing -> data 为数组
	var rawItems []struct {
		ModelName              string             `json:"model_name"`
		Description            string             `json:"description"`
		Tags                   string             `json:"tags"`
		VendorID               int                `json:"vendor_id"`
		QuotaType              int                `json:"quota_type"`
		ModelRatio             float64            `json:"model_ratio"`
		ModelPrice             float64            `json:"model_price"`
		OwnerBy                string             `json:"owner_by"`
		CompletionRatio        float64            `json:"completion_ratio"`
		CacheRatio             *float64           `json:"cache_ratio"`
		CreateCacheRatio       *float64           `json:"create_cache_ratio"`
		ImageRatio             *float64           `json:"image_ratio"`
		AudioRatio             *float64           `json:"audio_ratio"`
		AudioCompletionRatio   *float64           `json:"audio_completion_ratio"`
		EnableGroups           []string           `json:"enable_groups"`
		SupportedEndpointTypes []string           `json:"supported_endpoint_types"`
		ModelAliases           []string           `json:"model_aliases"`
		ModelNote              string             `json:"model_note"`
		BillingMode            string             `json:"billing_mode"`
		BillingExpr            string             `json:"billing_expr"`
		UserGroupPrices        map[string]float64 `json:"user_group_prices"`
		MediaPricing           *struct {
			Kind             string             `json:"kind"`
			Capabilities     []string           `json:"capabilities"`
			ResolutionRatios map[string]float64 `json:"resolution_ratios"`
			FeatureRatios    map[string]float64 `json:"feature_ratios"`
			Notes            []string           `json:"notes"`
		} `json:"media_pricing"`
	}

	if err := json.Unmarshal(envelope.Data, &rawItems); err == nil && len(rawItems) > 0 {
		out := make([]parsedUpstreamCatalogModel, 0, len(rawItems))
		for _, it := range rawItems {
			mName := strings.TrimSpace(it.ModelName)
			if mName == "" {
				continue
			}
			vName := vendorMap[it.VendorID]
			if vName == "" && strings.TrimSpace(it.OwnerBy) != "" {
				vName = strings.TrimSpace(it.OwnerBy)
			}
			note := strings.TrimSpace(it.ModelNote)
			var resRatios map[string]float64
			var featRatios map[string]float64
			var caps []string
			if it.MediaPricing != nil {
				resRatios = it.MediaPricing.ResolutionRatios
				featRatios = it.MediaPricing.FeatureRatios
				caps = it.MediaPricing.Capabilities
				if len(it.MediaPricing.Notes) > 0 {
					joinedNotes := strings.Join(it.MediaPricing.Notes, " ")
					if note == "" {
						note = joinedNotes
					} else if !strings.Contains(note, joinedNotes) {
						note = note + "；" + joinedNotes
					}
				}
			}

			out = append(out, parsedUpstreamCatalogModel{
				ModelName:              mName,
				Description:            strings.TrimSpace(it.Description),
				VendorID:               it.VendorID,
				VendorName:             vName,
				OwnerBy:                strings.TrimSpace(it.OwnerBy),
				Tags:                   strings.TrimSpace(it.Tags),
				QuotaType:              it.QuotaType,
				BillingMode:            strings.TrimSpace(it.BillingMode),
				BillingExpr:            strings.TrimSpace(it.BillingExpr),
				ModelRatio:             it.ModelRatio,
				CompletionRatio:        it.CompletionRatio,
				CacheRatio:             it.CacheRatio,
				CreateCacheRatio:       it.CreateCacheRatio,
				ImageRatio:             it.ImageRatio,
				AudioRatio:             it.AudioRatio,
				AudioCompletionRatio:   it.AudioCompletionRatio,
				ModelPrice:             it.ModelPrice,
				UserGroupPrices:        it.UserGroupPrices,
				EnableGroups:           it.EnableGroups,
				SupportedEndpointTypes: it.SupportedEndpointTypes,
				Aliases:                it.ModelAliases,
				ModelNote:              note,
				MediaResolutionRatios:  resRatios,
				MediaFeatureRatios:     featRatios,
				MediaCapabilities:      caps,
			})
		}
		return out
	}

	// Case 2: /api/ratio_config -> data 为对象，包含 model_ratio / completion_ratio / cache_ratio / create_cache_ratio / model_price
	var ratioConfig struct {
		ModelRatio           map[string]float64 `json:"model_ratio"`
		CompletionRatio      map[string]float64 `json:"completion_ratio"`
		CacheRatio           map[string]float64 `json:"cache_ratio"`
		CreateCacheRatio     map[string]float64 `json:"create_cache_ratio"`
		ModelPrice           map[string]float64 `json:"model_price"`
		ImageRatio           map[string]float64 `json:"image_ratio"`
		AudioRatio           map[string]float64 `json:"audio_ratio"`
		AudioCompletionRatio map[string]float64 `json:"audio_completion_ratio"`
	}
	if err := json.Unmarshal(envelope.Data, &ratioConfig); err == nil {
		modelNamesSet := make(map[string]struct{})
		for k := range ratioConfig.ModelRatio {
			modelNamesSet[k] = struct{}{}
		}
		for k := range ratioConfig.ModelPrice {
			modelNamesSet[k] = struct{}{}
		}
		if len(modelNamesSet) > 0 {
			out := make([]parsedUpstreamCatalogModel, 0, len(modelNamesSet))
			for mName := range modelNamesSet {
				trimmed := strings.TrimSpace(mName)
				if trimmed == "" {
					continue
				}
				item := parsedUpstreamCatalogModel{
					ModelName:    trimmed,
					EnableGroups: []string{"default"},
				}
				if p, hasP := ratioConfig.ModelPrice[mName]; hasP && p > 0 {
					item.QuotaType = 1
					item.ModelPrice = p
				} else if r, hasR := ratioConfig.ModelRatio[mName]; hasR {
					item.QuotaType = 0
					item.ModelRatio = r
					if cr, ok := ratioConfig.CompletionRatio[mName]; ok && cr > 0 {
						item.CompletionRatio = cr
					} else {
						item.CompletionRatio = 1
					}
				}
				if v, ok := ratioConfig.CacheRatio[mName]; ok {
					val := v
					item.CacheRatio = &val
				}
				if v, ok := ratioConfig.CreateCacheRatio[mName]; ok {
					val := v
					item.CreateCacheRatio = &val
				}
				if v, ok := ratioConfig.ImageRatio[mName]; ok {
					val := v
					item.ImageRatio = &val
				}
				if v, ok := ratioConfig.AudioRatio[mName]; ok {
					val := v
					item.AudioRatio = &val
				}
				if v, ok := ratioConfig.AudioCompletionRatio[mName]; ok {
					val := v
					item.AudioCompletionRatio = &val
				}
				out = append(out, item)
			}
			return out
		}
	}

	return nil
}

type sub2ModelPricingNode struct {
	BillingMode       string   `json:"billing_mode"`
	InputPrice        *float64 `json:"input_price"`
	OutputPrice       *float64 `json:"output_price"`
	CacheWritePrice   *float64 `json:"cache_write_price"`
	CacheWrite1hPrice *float64 `json:"cache_write_1h_price"`
	CacheReadPrice    *float64 `json:"cache_read_price"`
	ImageInputPrice   *float64 `json:"image_input_price"`
	ImageOutputPrice  *float64 `json:"image_output_price"`
	PerRequestPrice   *float64 `json:"per_request_price"`
}

func convertSub2PricingToCatalogItem(modelName string, platform string, groupNames []string, pricing *sub2ModelPricingNode) parsedUpstreamCatalogModel {
	item := parsedUpstreamCatalogModel{
		ModelName:    strings.TrimSpace(modelName),
		VendorName:   strings.TrimSpace(platform),
		OwnerBy:      strings.TrimSpace(platform),
		EnableGroups: groupNames,
	}
	if pricing == nil {
		qType, mRatio, cRatio, mPrice, _ := resolveFallbackModelRatioAndPrice(modelName)
		item.QuotaType = qType
		item.ModelRatio = mRatio
		item.CompletionRatio = cRatio
		item.ModelPrice = mPrice
		return item
	}

	bMode := strings.ToLower(strings.TrimSpace(pricing.BillingMode))
	item.BillingMode = bMode
	if bMode == "per_request" || bMode == "image" || bMode == "video" {
		item.QuotaType = 1
		if pricing.PerRequestPrice != nil && *pricing.PerRequestPrice > 0 {
			item.ModelPrice = roundPrice6(*pricing.PerRequestPrice)
		} else if pricing.ImageOutputPrice != nil && *pricing.ImageOutputPrice > 0 {
			item.ModelPrice = roundPrice6(*pricing.ImageOutputPrice)
		}
		return item
	}

	if pricing.InputPrice != nil && *pricing.InputPrice > 0 {
		inPerM := *pricing.InputPrice * 1e6
		item.QuotaType = 0
		item.ModelRatio = roundPrice6(inPerM / 2.0)
		if pricing.OutputPrice != nil && *pricing.OutputPrice > 0 {
			outPerM := *pricing.OutputPrice * 1e6
			item.CompletionRatio = roundPrice6(outPerM / inPerM)
		} else {
			item.CompletionRatio = 1.0
		}
		if pricing.CacheReadPrice != nil && *pricing.CacheReadPrice >= 0 {
			cr := roundPrice6((*pricing.CacheReadPrice * 1e6) / inPerM)
			item.CacheRatio = &cr
		}
		if pricing.CacheWritePrice != nil && *pricing.CacheWritePrice >= 0 {
			cw := roundPrice6((*pricing.CacheWritePrice * 1e6) / inPerM)
			item.CreateCacheRatio = &cw
		} else if pricing.CacheWrite1hPrice != nil && *pricing.CacheWrite1hPrice >= 0 {
			cw := roundPrice6((*pricing.CacheWrite1hPrice * 1e6) / inPerM)
			item.CreateCacheRatio = &cw
		}
		return item
	}

	if pricing.PerRequestPrice != nil && *pricing.PerRequestPrice > 0 {
		item.QuotaType = 1
		item.ModelPrice = roundPrice6(*pricing.PerRequestPrice)
		return item
	}

	qType, mRatio, cRatio, mPrice, _ := resolveFallbackModelRatioAndPrice(modelName)
	item.QuotaType = qType
	item.ModelRatio = mRatio
	item.CompletionRatio = cRatio
	item.ModelPrice = mPrice
	return item
}

// parseSub2APICatalogModels 从 Sub2API 的 /api/v1/model-plaza 与 /api/v1/channels/available 提取完整分组模型目录与价格
func parseSub2APICatalogModels(plazaRaw []byte, availChRaw []byte) []parsedUpstreamCatalogModel {
	byName := make(map[string]parsedUpstreamCatalogModel)
	order := make([]string, 0, 64)

	mergeItem := func(item parsedUpstreamCatalogModel) {
		mName := strings.TrimSpace(item.ModelName)
		if mName == "" {
			return
		}
		key := strings.ToLower(mName)
		existing, exists := byName[key]
		if !exists {
			byName[key] = item
			order = append(order, key)
			return
		}
		egSet := make(map[string]bool, len(existing.EnableGroups)+len(item.EnableGroups))
		for _, g := range existing.EnableGroups {
			egSet[g] = true
		}
		for _, g := range item.EnableGroups {
			if !egSet[g] {
				existing.EnableGroups = append(existing.EnableGroups, g)
				egSet[g] = true
			}
		}
		if existing.ModelRatio <= 0 && item.ModelRatio > 0 {
			existing.QuotaType = item.QuotaType
			existing.ModelRatio = item.ModelRatio
			existing.CompletionRatio = item.CompletionRatio
			existing.CacheRatio = item.CacheRatio
			existing.CreateCacheRatio = item.CreateCacheRatio
		}
		if existing.ModelPrice <= 0 && item.ModelPrice > 0 {
			existing.QuotaType = item.QuotaType
			existing.ModelPrice = item.ModelPrice
		}
		byName[key] = existing
	}

	if len(plazaRaw) > 0 {
		var plazaRes struct {
			Code int `json:"code"`
			Data struct {
				Groups []struct {
					Name     string `json:"name"`
					Platform string `json:"platform"`
					Models   []struct {
						Name     string                `json:"name"`
						Platform string                `json:"platform"`
						Pricing  *sub2ModelPricingNode `json:"pricing"`
					} `json:"models"`
				} `json:"groups"`
			} `json:"data"`
		}
		if json.Unmarshal(plazaRaw, &plazaRes) == nil && plazaRes.Code == 0 {
			for _, grp := range plazaRes.Data.Groups {
				gName := strings.TrimSpace(grp.Name)
				if gName == "" {
					continue
				}
				for _, m := range grp.Models {
					pf := strings.TrimSpace(m.Platform)
					if pf == "" {
						pf = strings.TrimSpace(grp.Platform)
					}
					mergeItem(convertSub2PricingToCatalogItem(m.Name, pf, []string{gName}, m.Pricing))
				}
			}
		}
	}

	if len(availChRaw) > 0 {
		var chRes struct {
			Code int `json:"code"`
			Data []struct {
				Platforms []struct {
					Platform string `json:"platform"`
					Groups   []struct {
						Name string `json:"name"`
					} `json:"groups"`
					SupportedModels []struct {
						Name     string                `json:"name"`
						Platform string                `json:"platform"`
						Pricing  *sub2ModelPricingNode `json:"pricing"`
					} `json:"supported_models"`
				} `json:"platforms"`
			} `json:"data"`
		}
		if json.Unmarshal(availChRaw, &chRes) == nil && chRes.Code == 0 {
			for _, ch := range chRes.Data {
				for _, pItem := range ch.Platforms {
					gNames := make([]string, 0, len(pItem.Groups))
					for _, g := range pItem.Groups {
						if gn := strings.TrimSpace(g.Name); gn != "" {
							gNames = append(gNames, gn)
						}
					}
					if len(gNames) == 0 {
						continue
					}
					for _, m := range pItem.SupportedModels {
						pf := strings.TrimSpace(m.Platform)
						if pf == "" {
							pf = strings.TrimSpace(pItem.Platform)
						}
						mergeItem(convertSub2PricingToCatalogItem(m.Name, pf, gNames, m.Pricing))
					}
				}
			}
		}
	}

	out := make([]parsedUpstreamCatalogModel, 0, len(order))
	for _, k := range order {
		out = append(out, byName[k])
	}
	return out
}

// extractNewAPIUserSettingRules 从 /api/user/login、/api/user/auth/refresh 或 /api/user/self 响应体中提取用户级自定义模型单价规则
func extractNewAPIUserSettingRules(raw []byte) (map[string]float64, []dto.UserModelPriceRule) {
	_, _, ump, umpr, _ := extractNewAPIUserSettingFull(raw)
	return ump, umpr
}

// extractNewAPIUserSettingFull 从 /api/user/login、/api/user/auth/refresh 或 /api/user/self 响应体中提取完整账号级别设置：
// - userGroup: 账号所属主分组
// - userGroupRatios: 账号专属分组倍率覆盖 (setting.user_group_ratios)
// - userModelPrices: 账号专属模型单价覆盖 (setting.user_model_prices)
// - userModelPriceRules: 账号专属按分组+模型单价规则 (setting.user_model_price_rules)
// - disabledGroups: 账号禁用的分组列表 (setting.disabled_groups)
func extractNewAPIUserSettingFull(raw []byte) (
	userGroup string,
	userGroupRatios map[string]float64,
	userModelPrices map[string]float64,
	userModelPriceRules []dto.UserModelPriceRule,
	disabledGroups []string,
) {
	if len(raw) == 0 {
		return "", nil, nil, nil, nil
	}
	var wrapper struct {
		Success bool `json:"success"`
		Data    struct {
			Group   string `json:"group"`
			Setting any    `json:"setting"`
			User    *struct {
				Group   string `json:"group"`
				Setting any    `json:"setting"`
			} `json:"user"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &wrapper) != nil {
		return "", nil, nil, nil, nil
	}
	userGroup = strings.TrimSpace(wrapper.Data.Group)
	if userGroup == "" && wrapper.Data.User != nil {
		userGroup = strings.TrimSpace(wrapper.Data.User.Group)
	}
	rawSetting := wrapper.Data.Setting
	if rawSetting == nil && wrapper.Data.User != nil {
		rawSetting = wrapper.Data.User.Setting
	}
	if rawSetting == nil {
		return userGroup, nil, nil, nil, nil
	}

	var settingBytes []byte
	switch s := rawSetting.(type) {
	case string:
		if strings.TrimSpace(s) == "" {
			return userGroup, nil, nil, nil, nil
		}
		settingBytes = []byte(s)
	case map[string]any:
		settingBytes, _ = json.Marshal(s)
	default:
		return userGroup, nil, nil, nil, nil
	}

	var parsed dto.UserSetting
	if json.Unmarshal(settingBytes, &parsed) != nil {
		return userGroup, nil, nil, nil, nil
	}
	return userGroup, parsed.UserGroupRatios, parsed.UserModelPrices, parsed.UserModelPriceRules, parsed.DisabledGroups
}

// fetchUpstreamGroupV1ModelsMap 并发使用各分组的 sk-... API Key 请求上游 /v1/models 获取该分组真实可用模型列表
func fetchUpstreamGroupV1ModelsMap(apiOrigins []string, groups map[string]model.UpstreamRemoteGroupInfo) map[string][]parsedV1ModelItem {
	result := make(map[string][]parsedV1ModelItem)
	if len(apiOrigins) == 0 || len(groups) == 0 {
		return result
	}

	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	type groupKeyPair struct {
		groupName string
		apiKey    string
	}
	pairs := make([]groupKeyPair, 0, len(groups))
	for gName, gInfo := range groups {
		if strings.HasPrefix(strings.TrimSpace(gInfo.APIKey), "sk-") {
			pairs = append(pairs, groupKeyPair{
				groupName: gName,
				apiKey:    strings.TrimSpace(gInfo.APIKey),
			})
		}
	}
	if len(pairs) == 0 {
		return result
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	var mu sync.Mutex

	for _, pair := range pairs {
		wg.Add(1)
		go func(p groupKeyPair) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			for _, origin := range apiOrigins {
				origin = strings.TrimRight(strings.TrimSpace(origin), "/")
				if origin == "" {
					continue
				}
				req, err := http.NewRequest(http.MethodGet, origin+"/v1/models", nil)
				if err != nil {
					continue
				}
				req.Header.Set("Authorization", "Bearer "+p.apiKey)
				req.Header.Set("User-Agent", upstreamBrowserUA)
				resp, err := client.Do(req)
				if err != nil {
					continue
				}
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
				resp.Body.Close()
				if resp.StatusCode < 200 || resp.StatusCode >= 300 {
					continue
				}
				var parsed struct {
					Data []parsedV1ModelItem `json:"data"`
				}
				if json.Unmarshal(b, &parsed) == nil && len(parsed.Data) > 0 {
					valid := make([]parsedV1ModelItem, 0, len(parsed.Data))
					for _, item := range parsed.Data {
						item.ID = strings.TrimSpace(item.ID)
						if item.ID != "" {
							valid = append(valid, item)
						}
					}
					if len(valid) > 0 {
						mu.Lock()
						result[p.groupName] = valid
						mu.Unlock()
						return
					}
				}
			}
		}(pair)
	}
	wg.Wait()
	return result
}

// inferVendorFromModelName 根据模型名称推断常见厂商归属
func inferVendorFromModelName(modelName string) string {
	lower := strings.ToLower(strings.TrimSpace(modelName))
	switch {
	case strings.Contains(lower, "claude"):
		return "Anthropic"
	case strings.Contains(lower, "gemini") || strings.Contains(lower, "banana") || strings.Contains(lower, "veo") || strings.Contains(lower, "lyria") || strings.Contains(lower, "imagen"):
		return "Google Gemini"
	case strings.HasPrefix(lower, "gpt-") || strings.HasPrefix(lower, "o1") || strings.HasPrefix(lower, "o3") || strings.HasPrefix(lower, "o4") || strings.Contains(lower, "codex") || strings.Contains(lower, "dall-e") || strings.Contains(lower, "sora"):
		return "OpenAI"
	case strings.Contains(lower, "deepseek"):
		return "DeepSeek"
	case strings.Contains(lower, "grok"):
		return "xAI"
	case strings.Contains(lower, "qwen"):
		return "Alibaba Qwen"
	case strings.Contains(lower, "glm"):
		return "Zhipu GLM"
	case strings.Contains(lower, "kimi") || strings.Contains(lower, "moonshot"):
		return "Moonshot"
	case strings.Contains(lower, "doubao") || strings.HasPrefix(lower, "sd2") || strings.HasPrefix(lower, "sd_") || strings.HasPrefix(lower, "sd-"):
		return "ByteDance / Seedance"
	case strings.Contains(lower, "hailuo") || strings.Contains(lower, "minimax") || strings.Contains(lower, "海螺"):
		return "MiniMax"
	case strings.Contains(lower, "kling") || strings.Contains(lower, "可灵"):
		return "Kuaishou Kling"
	case strings.Contains(lower, "wan"):
		return "Alibaba Wan"
	case strings.Contains(lower, "mj") || strings.Contains(lower, "midjourney"):
		return "Midjourney"
	default:
		return ""
	}
}

// inferDefaultCacheRatios 根据模型系列补齐默认缓存读/写倍率（当上游未显式返回时提供完整参考）
func inferDefaultCacheRatios(modelName string, existingRead *float64, existingWrite *float64) (readRatio *float64, writeRatio *float64) {
	readRatio = existingRead
	writeRatio = existingWrite

	if readRatio == nil {
		if r, ok := ratio_setting.GetCacheRatio(modelName); ok && r >= 0 {
			readRatio = floatPtr(r)
		}
	}
	if writeRatio == nil {
		if w, ok := ratio_setting.GetCreateCacheRatio(modelName); ok && w >= 0 {
			writeRatio = floatPtr(w)
		}
	}

	lower := strings.ToLower(strings.TrimSpace(modelName))
	if readRatio == nil {
		switch {
		case strings.Contains(lower, "claude"):
			readRatio = floatPtr(0.1)
		case strings.Contains(lower, "gemini"):
			readRatio = floatPtr(0.1)
		case strings.Contains(lower, "deepseek"):
			readRatio = floatPtr(0.1)
		case strings.HasPrefix(lower, "gpt-5") || strings.HasPrefix(lower, "gpt-6") || strings.Contains(lower, "codex"):
			readRatio = floatPtr(0.1)
		case strings.HasPrefix(lower, "gpt-4") || strings.HasPrefix(lower, "o1") || strings.HasPrefix(lower, "o3") || strings.HasPrefix(lower, "o4"):
			readRatio = floatPtr(0.5)
		default:
			readRatio = floatPtr(0.1)
		}
	}
	if writeRatio == nil {
		if strings.Contains(lower, "claude") {
			writeRatio = floatPtr(1.25)
		} else {
			writeRatio = floatPtr(1.0)
		}
	}
	return readRatio, writeRatio
}

// resolveFallbackModelRatioAndPrice 当上游(如 Sub2API 仅提供 /v1/models)未返回 /api/pricing 时，从系统配置或官方标准模型倍率表回填基准倍率
func resolveFallbackModelRatioAndPrice(modelName string) (quotaType int, modelRatio float64, completionRatio float64, modelPrice float64, source string) {
	clean := strings.TrimSpace(modelName)
	if clean == "" {
		return 0, 1, 1, 0, "default"
	}

	// 1. 优先查询本系统 ratio_setting
	if p, ok := ratio_setting.GetModelPrice(clean, false); ok && p > 0 {
		return 1, 0, 0, p, "system_catalog"
	}
	if r, ok, _ := ratio_setting.GetModelRatio(clean); ok && r > 0 {
		cr := ratio_setting.GetCompletionRatio(clean)
		if cr <= 0 {
			cr = 1
		}
		return 0, r, cr, 0, "system_catalog"
	}

	// 尝试去掉 -c 后缀再查一次
	if strings.HasSuffix(clean, "-c") {
		baseName := strings.TrimSuffix(clean, "-c")
		if r, ok, _ := ratio_setting.GetModelRatio(baseName); ok && r > 0 {
			cr := ratio_setting.GetCompletionRatio(baseName)
			if cr <= 0 {
				cr = 1
			}
			return 0, r, cr, 0, "system_catalog"
		}
	}

	// 2. 常见主流模型官方标准基准倍率兜底 (1x = $2/M input)
	lower := strings.ToLower(clean)
	switch {
	case strings.Contains(lower, "claude-opus-4-6") || strings.Contains(lower, "claude-opus-4-5") || strings.Contains(lower, "claude-4-5-opus") || strings.Contains(lower, "claude-4-6-opus"):
		return 0, 2.5, 5.0, 0, "official_standard" // $5/M in, $25/M out
	case strings.Contains(lower, "claude-opus-4"):
		return 0, 7.5, 5.0, 0, "official_standard" // $15/M in, $75/M out
	case strings.Contains(lower, "claude-sonnet") || strings.Contains(lower, "claude-3-7-sonnet") || strings.Contains(lower, "claude-3-5-sonnet"):
		return 0, 1.5, 5.0, 0, "official_standard" // $3/M in, $15/M out
	case strings.Contains(lower, "claude-haiku-4-5") || strings.Contains(lower, "claude-4-5-haiku"):
		return 0, 0.5, 5.0, 0, "official_standard" // $1/M in, $5/M out
	case strings.Contains(lower, "claude-3-5-haiku") || strings.Contains(lower, "claude-haiku"):
		return 0, 0.4, 5.0, 0, "official_standard" // $0.8/M in, $4/M out
	case strings.Contains(lower, "gemini-4-argon") || strings.Contains(lower, "gemini-3.1-pro") || strings.Contains(lower, "gemini-3-pro") || strings.Contains(lower, "gemini-2.5-pro"):
		return 0, 1.0, 5.0, 0, "official_standard" // $2/M in, $10~$12/M out
	case strings.Contains(lower, "gemini-3.8-flash") || strings.Contains(lower, "gemini-3.7-flash") || strings.Contains(lower, "gemini-3.6-flash") || strings.Contains(lower, "gemini-3.5-flash"):
		return 0, 0.375, 5.0, 0, "official_standard" // $0.75/M in, $3.75/M out
	case strings.Contains(lower, "gemini-3.1-flash-lite") || strings.Contains(lower, "gemini-2.5-flash-lite"):
		return 0, 0.125, 6.0, 0, "official_standard" // $0.25/M in, $1.5/M out
	case strings.Contains(lower, "gemini-3-flash") || strings.Contains(lower, "gemini-2.5-flash"):
		return 0, 0.25, 6.0, 0, "official_standard" // $0.5/M in, $3/M out
	case strings.Contains(lower, "gpt-5.6") || strings.Contains(lower, "gpt-6"):
		return 0, 2.5, 6.0, 0, "official_standard" // $5/M in, $30/M out
	case strings.Contains(lower, "gpt-5") || strings.Contains(lower, "codex"):
		return 0, 1.25, 8.0, 0, "official_standard" // $2.5/M in, $20/M out
	case strings.Contains(lower, "gpt-4o-mini"):
		return 0, 0.075, 4.0, 0, "official_standard"
	case strings.Contains(lower, "gpt-4o"):
		return 0, 1.25, 4.0, 0, "official_standard"
	case strings.Contains(lower, "deepseek-r1") || strings.Contains(lower, "deepseek-reasoner"):
		return 0, 0.275, 4.0, 0, "official_standard"
	case strings.Contains(lower, "deepseek"):
		return 0, 0.14, 4.0, 0, "official_standard"
	default:
		return 0, 1.0, 2.0, 0, "default"
	}
}

// populateUpstreamGroupsModelsAndPricing 为每个上游分组组装完整模型列表与详细价格/倍率
func populateUpstreamGroupsModelsAndPricing(
	discoveredGroups map[string]model.UpstreamRemoteGroupInfo,
	catalogModels []parsedUpstreamCatalogModel,
	v1ModelsByGroup map[string][]parsedV1ModelItem,
	userModelPrices map[string]float64,
	userModelPriceRules []dto.UserModelPriceRule,
	profile SourceCostProfile,
	_ map[string][]string,
	effectiveScale float64,
) {
	if len(discoveredGroups) == 0 {
		return
	}
	if effectiveScale <= 0 {
		effectiveScale = 1.0
	}

	// 建立模型目录快速索引（含别名与大小写无关匹配）
	catalogByExact := make(map[string]parsedUpstreamCatalogModel, len(catalogModels))
	catalogByLower := make(map[string]parsedUpstreamCatalogModel, len(catalogModels)*2)
	for _, cm := range catalogModels {
		catalogByExact[cm.ModelName] = cm
		catalogByLower[strings.ToLower(cm.ModelName)] = cm
		for _, alias := range cm.Aliases {
			alias = strings.TrimSpace(alias)
			if alias != "" {
				if _, exists := catalogByLower[strings.ToLower(alias)]; !exists {
					catalogByLower[strings.ToLower(alias)] = cm
				}
			}
		}
	}

	findCatalogModel := func(mName string) (parsedUpstreamCatalogModel, bool) {
		if cm, ok := catalogByExact[mName]; ok {
			return cm, true
		}
		lower := strings.ToLower(strings.TrimSpace(mName))
		if cm, ok := catalogByLower[lower]; ok {
			return cm, true
		}
		if strings.HasSuffix(lower, "-c") {
			if cm, ok := catalogByLower[strings.TrimSuffix(lower, "-c")]; ok {
				return cm, true
			}
		}
		return parsedUpstreamCatalogModel{}, false
	}

	// 整理用户级分组自定义价格: group -> model -> price
	userRulePriceByGroupModel := make(map[string]map[string]float64)
	for _, rule := range userModelPriceRules {
		gKey := strings.TrimSpace(rule.Group)
		if gKey == "" {
			gKey = "*"
		}
		if userRulePriceByGroupModel[gKey] == nil {
			userRulePriceByGroupModel[gKey] = make(map[string]float64)
		}
		for _, m := range rule.Models {
			m = strings.TrimSpace(m)
			if m != "" && rule.Price >= 0 {
				userRulePriceByGroupModel[gKey][m] = rule.Price
			}
		}
	}

	// 整理站点本地配置的 ModelCostRules: group -> model -> SourceModelCostRule
	localRuleByGroupModel := make(map[string]map[string]model.SourceModelCostRule)
	for _, rule := range profile.ModelCostRules {
		gKey := strings.TrimSpace(rule.Group)
		if gKey == "" {
			gKey = "*"
		}
		if localRuleByGroupModel[gKey] == nil {
			localRuleByGroupModel[gKey] = make(map[string]model.SourceModelCostRule)
		}
		for _, m := range rule.Models {
			m = strings.TrimSpace(m)
			if m != "" {
				localRuleByGroupModel[gKey][m] = rule
			}
		}
	}

	for gName, gInfo := range discoveredGroups {
		rawGroupRatio := gInfo.RawRatio
		if rawGroupRatio <= 0 {
			rawGroupRatio = 1.0
		}
		effGroupRatio := gInfo.EffectiveRatio
		if effGroupRatio <= 0 {
			effGroupRatio = roundPrice6(rawGroupRatio * effectiveScale)
		}

		// 收集该分组下的所有候选模型
		modelOrder := make([]string, 0, 32)
		seenModels := make(map[string]bool)
		v1MetaByModel := make(map[string]parsedV1ModelItem)

		addCandidate := func(name string) {
			name = strings.TrimSpace(name)
			if name == "" {
				return
			}
			key := strings.ToLower(name)
			if seenModels[key] {
				return
			}
			seenModels[key] = true
			modelOrder = append(modelOrder, name)
		}

		// 1. 来自该分组专属 sk- Key 实测返回的 /v1/models
		for _, v1m := range v1ModelsByGroup[gName] {
			addCandidate(v1m.ID)
			v1MetaByModel[strings.ToLower(v1m.ID)] = v1m
		}

		// 2. 来自 /api/pricing 中 enable_groups 包含该分组（或 "all"）的模型
		for _, cm := range catalogModels {
			for _, eg := range cm.EnableGroups {
				if strings.EqualFold(strings.TrimSpace(eg), gName) || strings.EqualFold(strings.TrimSpace(eg), "all") {
					addCandidate(cm.ModelName)
					break
				}
			}
		}

		// 3. 来自用户级自定义价格规则 (user_model_price_rules)
		if gRules, ok := userRulePriceByGroupModel[gName]; ok {
			for mName := range gRules {
				addCandidate(mName)
			}
		}

		// 4. 若分组名包含明确模型定价语义（例如 "小香蕉3分-大香蕉4分"）且当前未从 /v1/models 拿到模型，自动匹配对应模型与单价
		semanticCallPrices := make(map[string]float64)
		lowerGName := strings.ToLower(gName)
		if strings.Contains(lowerGName, "小香蕉") || strings.Contains(lowerGName, "大香蕉") {
			reSmallBanana := regexp.MustCompile(`小香蕉\s*([0-9]+(?:\.[0-9]+)?)\s*分`)
			reBigBanana := regexp.MustCompile(`大香蕉\s*([0-9]+(?:\.[0-9]+)?)\s*分`)
			var smallPrice, bigPrice float64
			if m := reSmallBanana.FindStringSubmatch(gName); len(m) == 2 {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil && v > 0 {
					smallPrice = v * 0.01
				}
			}
			if m := reBigBanana.FindStringSubmatch(gName); len(m) == 2 {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil && v > 0 {
					bigPrice = v * 0.01
				}
			}
			for _, mName := range []string{"gemini-nano-banana-2.1", "gemini-3.1-flash-image", "gemini-3.1-flash-image-preview"} {
				if _, ok := findCatalogModel(mName); ok || smallPrice > 0 {
					addCandidate(mName)
					if smallPrice > 0 {
						semanticCallPrices[strings.ToLower(mName)] = smallPrice
					}
				}
			}
			for _, mName := range []string{"gemini-3.0-pro-image", "gemini-3-pro-image-preview"} {
				if _, ok := findCatalogModel(mName); ok || bigPrice > 0 {
					addCandidate(mName)
					if bigPrice > 0 {
						semanticCallPrices[strings.ToLower(mName)] = bigPrice
					}
				}
			}
		}

		// 6. 若因上游余额不足 (403 INSUFFICIENT_BALANCE) 且未开启公开模型广场导致该分组暂未枚举出模型，
		// 从分组名称/描述中提取显式模型 ID 或按分组平台语义推导标准主流模型列表与对应基准倍率
		if len(modelOrder) == 0 {
			combinedHint := gName + " " + gInfo.Description
			lowerHint := strings.ToLower(combinedHint)

			var perImagePrice float64
			rePerCall := regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*(?:刀|美元|\$)?\s*/\s*(?:张|次)`)
			if m := rePerCall.FindStringSubmatch(combinedHint); len(m) == 2 {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil && v > 0 {
					perImagePrice = v
				}
			}

			reExplicitModels := regexp.MustCompile(`(?i)\b((?:claude|gpt|gemini|grok|deepseek|o1|o3|o4|qwen|glm|kimi|sora|veo|midjourney|flux)[a-z0-9._-]{1,48})\b`)
			for _, m := range reExplicitModels.FindAllStringSubmatch(combinedHint, -1) {
				if len(m) >= 2 {
					cand := strings.Trim(m[1], ".-_")
					if len(cand) >= 4 && strings.Contains(cand, "-") {
						addCandidate(cand)
						if perImagePrice > 0 {
							semanticCallPrices[strings.ToLower(cand)] = perImagePrice
						}
					}
				}
			}

			if len(modelOrder) == 0 {
				switch {
				case strings.Contains(lowerHint, "claude") || strings.Contains(lowerHint, "anthropic") || strings.Contains(lowerHint, "cc"):
					for _, m := range []string{"claude-opus-4-6", "claude-sonnet-4-6", "claude-haiku-4-5-20251001"} {
						addCandidate(m)
					}
				case strings.Contains(lowerHint, "grok"):
					for _, m := range []string{"grok-4", "grok-3"} {
						addCandidate(m)
					}
				case strings.Contains(lowerHint, "gemini") || strings.Contains(lowerHint, "antigravity") || strings.Contains(lowerHint, "反重力") || strings.Contains(lowerHint, "ais") || strings.Contains(lowerHint, "gcp") || strings.Contains(lowerHint, "vertex"):
					for _, m := range []string{"gemini-3.1-pro-preview", "gemini-3-flash-preview", "gemini-2.5-flash"} {
						addCandidate(m)
					}
				case strings.Contains(lowerHint, "香蕉") || strings.Contains(lowerHint, "banana") || strings.Contains(lowerHint, "image") || strings.Contains(lowerHint, "生图"):
					for _, m := range []string{"gemini-3.1-flash-image", "gemini-3.0-pro-image", "gpt-image-1"} {
						addCandidate(m)
						if perImagePrice > 0 {
							semanticCallPrices[strings.ToLower(m)] = perImagePrice
						}
					}
				case strings.Contains(lowerHint, "deepseek"):
					for _, m := range []string{"deepseek-r1", "deepseek-v3"} {
						addCandidate(m)
					}
				case strings.Contains(lowerHint, "codex") || strings.Contains(lowerHint, "gpt") || strings.Contains(lowerHint, "openai") || strings.Contains(lowerHint, "plus") || strings.Contains(lowerHint, "team"):
					for _, m := range []string{"gpt-5.4", "gpt-5.3-codex", "gpt-5", "gpt-4o"} {
						addCandidate(m)
					}
				default:
					for _, m := range []string{"claude-opus-4-6", "claude-sonnet-4-6", "gpt-5.4", "gemini-3.1-pro-preview", "gemini-3-flash-preview"} {
						addCandidate(m)
					}
				}
			}
		}

		// 构建每个模型的完整定价明细
		groupModels := make([]model.UpstreamRemoteModelPricing, 0, len(modelOrder))
		for _, mName := range modelOrder {
			lowerM := strings.ToLower(mName)
			cm, hasCat := findCatalogModel(mName)
			v1Meta, hasV1 := v1MetaByModel[lowerM]

			item := model.UpstreamRemoteModelPricing{
				ModelName: mName,
			}
			if hasV1 && strings.TrimSpace(v1Meta.DisplayName) != "" && v1Meta.DisplayName != mName {
				item.DisplayName = strings.TrimSpace(v1Meta.DisplayName)
			}

			if hasCat {
				item.Description = cm.Description
				item.VendorName = cm.VendorName
				item.Tags = cm.Tags
				item.QuotaType = cm.QuotaType
				item.BillingMode = cm.BillingMode
				item.BillingExpr = cm.BillingExpr
				item.ModelRatio = cm.ModelRatio
				item.CompletionRatio = cm.CompletionRatio
				item.CacheRatio = cm.CacheRatio
				item.CreateCacheRatio = cm.CreateCacheRatio
				item.ImageRatio = cm.ImageRatio
				item.AudioRatio = cm.AudioRatio
				item.AudioCompletionRatio = cm.AudioCompletionRatio
				item.ModelPrice = cm.ModelPrice
				item.SupportedEndpointTypes = cm.SupportedEndpointTypes
				item.Aliases = cm.Aliases
				item.ModelNote = cm.ModelNote
				item.MediaResolutionRatios = cm.MediaResolutionRatios
				item.MediaFeatureRatios = cm.MediaFeatureRatios
				item.MediaCapabilities = cm.MediaCapabilities
				item.PriceSource = "upstream_pricing"

				if len(cm.UserGroupPrices) > 0 {
					if ugp, ok := cm.UserGroupPrices[gName]; ok && ugp >= 0 {
						item.QuotaType = 1
						item.ModelPrice = ugp
						item.PriceSource = "upstream_user_rule"
					}
				}
			} else {
				qType, mRatio, cRatio, mPrice, src := resolveFallbackModelRatioAndPrice(mName)
				item.QuotaType = qType
				item.ModelRatio = mRatio
				item.CompletionRatio = cRatio
				item.ModelPrice = mPrice
				item.PriceSource = src
			}

			if item.VendorName == "" {
				if hasV1 && strings.TrimSpace(v1Meta.OwnedBy) != "" {
					item.VendorName = strings.TrimSpace(v1Meta.OwnedBy)
				} else {
					item.VendorName = inferVendorFromModelName(mName)
				}
			}
			if len(item.SupportedEndpointTypes) == 0 && hasV1 && len(v1Meta.SupportedEndpointTypes) > 0 {
				item.SupportedEndpointTypes = v1Meta.SupportedEndpointTypes
			}

			// 处理 tiered_expr 表达式
			if item.BillingExpr != "" {
				summary, fixedCall, inPerM, outPerM, crPerM, ccPerM := summarizeBillingExpr(item.BillingExpr, rawGroupRatio, effectiveScale)
				item.BillingExprSummary = summary
				if fixedCall != nil && *fixedCall > 0 {
					item.QuotaType = 1
					item.ModelPrice = *fixedCall
				} else if inPerM != nil && *inPerM > 0 {
					item.QuotaType = 0
					if item.ModelRatio <= 0 {
						item.ModelRatio = roundPrice6(*inPerM / 2.0)
					}
					if outPerM != nil && *outPerM > 0 && item.CompletionRatio <= 0 {
						item.CompletionRatio = roundPrice6(*outPerM / *inPerM)
					}
					if crPerM != nil && *crPerM >= 0 && item.CacheRatio == nil {
						item.CacheRatio = floatPtr(*crPerM / *inPerM)
					}
					if ccPerM != nil && *ccPerM >= 0 && item.CreateCacheRatio == nil {
						item.CreateCacheRatio = floatPtr(*ccPerM / *inPerM)
					}
				}
			}

			// 检查用户级自定义价格覆盖 (user_model_price_rules / user_model_prices / user_group_prices)
			var customUserCallPrice *float64
			if hasCat && len(cm.UserGroupPrices) > 0 {
				if ugp, ok := cm.UserGroupPrices[gName]; ok && ugp >= 0 {
					customUserCallPrice = &ugp
				} else if ugp, ok := cm.UserGroupPrices["*"]; ok && ugp >= 0 {
					customUserCallPrice = &ugp
				} else if ugp, ok := cm.UserGroupPrices[""]; ok && ugp >= 0 {
					customUserCallPrice = &ugp
				}
			}
			if customUserCallPrice == nil {
				if gRules, ok := userRulePriceByGroupModel[gName]; ok {
					if p, hasP := gRules[mName]; hasP {
						customUserCallPrice = &p
					}
				}
			}
			if customUserCallPrice == nil {
				if gRules, ok := userRulePriceByGroupModel["*"]; ok {
					if p, hasP := gRules[mName]; hasP {
						customUserCallPrice = &p
					}
				}
			}
			if customUserCallPrice == nil && len(userModelPrices) > 0 {
				if p, hasP := userModelPrices[mName]; hasP {
					customUserCallPrice = &p
				}
			}
			if customUserCallPrice != nil {
				item.QuotaType = 1
				item.ModelPrice = *customUserCallPrice
				item.PriceSource = "upstream_user_rule"
			}

			// 检查分组名语义价格覆盖 (如 "小香蕉3分-大香蕉4分")
			if semP, ok := semanticCallPrices[lowerM]; ok && semP > 0 {
				item.QuotaType = 1
				if item.ModelPrice > 0 && math.Abs(item.ModelPrice-semP) > 1e-5 {
					if item.ModelNote == "" {
						item.ModelNote = fmt.Sprintf("分组专属单价 $%g/次（站点标准价 $%g/次）", semP, item.ModelPrice)
					}
				}
				item.ModelPrice = semP
				item.PriceSource = "group_rule"
			}

			// 检查本地站点配置的 ModelCostRules 覆盖
			var localRule *model.SourceModelCostRule
			if gMap, ok := localRuleByGroupModel[gName]; ok {
				if r, hasR := gMap[mName]; hasR {
					localRule = &r
				}
			}
			if localRule == nil {
				if gMap, ok := localRuleByGroupModel["*"]; ok {
					if r, hasR := gMap[mName]; hasR {
						localRule = &r
					}
				}
			}
			if localRule != nil && !hasCat {
				switch localRule.Mode {
				case "per_call":
					if localRule.Price > 0 {
						item.QuotaType = 1
						item.ModelPrice = localRule.Price
						item.PriceSource = "local_source_rule"
					}
				case "per_token":
					if localRule.InputPrice > 0 {
						item.QuotaType = 0
						item.ModelRatio = roundPrice6(localRule.InputPrice / (2.0 * effGroupRatio))
						if localRule.OutputPrice > 0 {
							item.CompletionRatio = roundPrice6(localRule.OutputPrice / localRule.InputPrice)
						}
						if localRule.CacheReadRatio > 0 {
							item.CacheRatio = floatPtr(localRule.CacheReadRatio)
						}
						if localRule.CacheCreateRatio > 0 {
							item.CreateCacheRatio = floatPtr(localRule.CacheCreateRatio)
						}
						item.PriceSource = "local_source_rule"
					}
				}
			}

			// 计算按次或按量详细价格（含输入、输出、缓存读、缓存写、倍率、按次单价）
			if item.QuotaType == 1 {
				// 若来自 user_rule 或 group_rule，ModelPrice 已经是该分组的最终账面单价；否则乘以分组原始倍率
				rawCall := item.ModelPrice
				if item.PriceSource != "upstream_user_rule" && item.PriceSource != "group_rule" && item.PriceSource != "local_source_rule" {
					rawCall = item.ModelPrice * rawGroupRatio
				}
				effCall := rawCall * effectiveScale
				if item.PriceSource == "local_source_rule" {
					effCall = item.ModelPrice
				}
				item.RawCallPrice = floatPtr(rawCall)
				item.EffectiveCallPrice = floatPtr(effCall)
			}

			if item.QuotaType == 0 || item.ModelRatio > 0 {
				if item.CompletionRatio <= 0 {
					item.CompletionRatio = 1.0
				}
				item.CacheRatio, item.CreateCacheRatio = inferDefaultCacheRatios(mName, item.CacheRatio, item.CreateCacheRatio)

				rawIn := item.ModelRatio * 2.0 * rawGroupRatio
				rawOut := rawIn * item.CompletionRatio
				effIn := item.ModelRatio * 2.0 * effGroupRatio
				effOut := effIn * item.CompletionRatio

				item.RawInputPrice = floatPtr(rawIn)
				item.RawOutputPrice = floatPtr(rawOut)
				item.EffectiveInputPrice = floatPtr(effIn)
				item.EffectiveOutputPrice = floatPtr(effOut)

				if item.CacheRatio != nil {
					item.RawCacheReadPrice = floatPtr(rawIn * (*item.CacheRatio))
					item.EffectiveCacheRead = floatPtr(effIn * (*item.CacheRatio))
				}
				if item.CreateCacheRatio != nil {
					item.RawCacheWritePrice = floatPtr(rawIn * (*item.CreateCacheRatio))
					item.EffectiveCacheWrite = floatPtr(effIn * (*item.CreateCacheRatio))
				}
			}

			groupModels = append(groupModels, item)
		}

		// 排序：按量模型在前或按名称排序
		sort.Slice(groupModels, func(i, j int) bool {
			if groupModels[i].QuotaType != groupModels[j].QuotaType {
				return groupModels[i].QuotaType < groupModels[j].QuotaType
			}
			return groupModels[i].ModelName < groupModels[j].ModelName
		})

		gInfo.ModelCount = len(groupModels)
		gInfo.Models = groupModels
		discoveredGroups[gName] = gInfo
	}
}

var upstreamModelsBatchSyncMu sync.Mutex

// SyncAllUpstreamModelsByKeys 遍历所有带 API Key 的渠道与上游分组，向各上游站点 /v1/models 拉取可用模型列表并自动更新入库
func SyncAllUpstreamModelsByKeys(apply bool) (channelUpdated int, sourceUpdated int, totalKeys int) {
	if !upstreamModelsBatchSyncMu.TryLock() {
		common.SysLog("[UpstreamModelsSync] Another sync task is already running, skipped")
		return 0, 0, 0
	}
	defer upstreamModelsBatchSyncMu.Unlock()

	// 1. 查询所有带有 Key 的渠道
	var channels []*model.Channel
	if err := model.DB.Where("key != '' AND (key LIKE 'sk-%' OR length(key) >= 16)").Find(&channels).Error; err != nil {
		common.SysError(fmt.Sprintf("[UpstreamModelsSync] Failed to query channels: %v", err))
		return 0, 0, 0
	}

	type keyTarget struct {
		BaseURL string
		Key     string
	}
	uniqueTargets := make(map[string]keyTarget)
	for _, ch := range channels {
		cleanBase := strings.TrimRight(strings.TrimSpace(ch.GetBaseURL()), "/")
		rawKey := strings.TrimSpace(strings.Split(strings.TrimSpace(ch.Key), "\n")[0])
		rawKey = strings.TrimSpace(strings.Split(rawKey, ",")[0])
		if cleanBase != "" && rawKey != "" {
			tKey := cleanBase + "@@" + rawKey
			uniqueTargets[tKey] = keyTarget{BaseURL: cleanBase, Key: rawKey}
		}
	}

	// 2. 查询 upstream_sources 表中所有有 key 的分组
	savedProfiles := model.LoadAllUpstreamSourceProfiles()
	for _, prof := range savedProfiles {
		cleanBase := strings.TrimRight(strings.TrimSpace(prof.BaseURL), "/")
		if cleanBase == "" {
			continue
		}
		for _, g := range prof.UpstreamGroups {
			k := strings.TrimSpace(g.APIKey)
			if strings.HasPrefix(k, "sk-") {
				tKey := cleanBase + "@@" + k
				uniqueTargets[tKey] = keyTarget{BaseURL: cleanBase, Key: k}
			}
		}
	}

	totalKeys = len(uniqueTargets)
	if totalKeys == 0 {
		return 0, 0, 0
	}

	// 3. 并发拉取 /v1/models (并发度 12，单请求超时 6 秒)
	client := &http.Client{
		Timeout: 6 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	targetModels := make(map[string][]string)
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 12)

	for tKey, target := range uniqueTargets {
		wg.Add(1)
		go func(tk string, tgt keyTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			endpoints := []string{tgt.BaseURL + "/v1/models"}
			if !strings.HasSuffix(tgt.BaseURL, "/v1") {
				endpoints = append(endpoints, tgt.BaseURL+"/models")
			}

			for _, ep := range endpoints {
				req, err := http.NewRequest(http.MethodGet, ep, nil)
				if err != nil {
					continue
				}
				req.Header.Set("Authorization", "Bearer "+tgt.Key)
				req.Header.Set("User-Agent", upstreamBrowserUA)
				req.Header.Set("Accept", "application/json")

				resp, err := client.Do(req)
				if err != nil {
					continue
				}
				body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
				resp.Body.Close()
				if resp.StatusCode < 200 || resp.StatusCode >= 300 {
					continue
				}

				var res struct {
					Data []struct {
						ID string `json:"id"`
					} `json:"data"`
				}
				if json.Unmarshal(body, &res) == nil && len(res.Data) > 0 {
					var list []string
					seen := make(map[string]bool)
					for _, d := range res.Data {
						id := strings.TrimSpace(d.ID)
						if id != "" && !seen[id] {
							seen[id] = true
							list = append(list, id)
						}
					}
					if len(list) > 0 {
						sort.Strings(list)
						mu.Lock()
						targetModels[tk] = list
						mu.Unlock()
						break
					}
				}
			}
		}(tKey, target)
	}
	wg.Wait()

	if !apply {
		return len(targetModels), 0, totalKeys
	}

	// 4. 【已禁用自动覆盖渠道模型】渠道所包含的模型必须由管理员自主配置维护，禁止自动覆写渠道原有模型
	/*
	for _, ch := range channels {
		cleanBase := strings.TrimRight(strings.TrimSpace(ch.GetBaseURL()), "/")
		rawKey := strings.TrimSpace(strings.Split(strings.TrimSpace(ch.Key), "\n")[0])
		rawKey = strings.TrimSpace(strings.Split(rawKey, ",")[0])
		tKey := cleanBase + "@@" + rawKey
		if fetched, ok := targetModels[tKey]; ok && len(fetched) > 0 {
			newModelsStr := strings.Join(fetched, ",")
			if newModelsStr != ch.Models {
				if err := model.DB.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("models", newModelsStr).Error; err == nil {
					channelUpdated++
				}
			}
		}
	}
	*/

	// 5. 更新 upstream_sources 分组 models
	for bURL, prof := range savedProfiles {
		cleanBase := strings.TrimRight(strings.TrimSpace(bURL), "/")
		changed := false
		for gi, g := range prof.UpstreamGroups {
			k := strings.TrimSpace(g.APIKey)
			if strings.HasPrefix(k, "sk-") {
				tKey := cleanBase + "@@" + k
				if fetched, ok := targetModels[tKey]; ok && len(fetched) > 0 {
					modelMap := make(map[string]model.UpstreamRemoteModelPricing)
					for _, m := range g.Models {
						if m.ModelName != "" {
							modelMap[m.ModelName] = m
						}
					}
					var newGroupModels []model.UpstreamRemoteModelPricing
					for _, mName := range fetched {
						if ex, exists := modelMap[mName]; exists {
							newGroupModels = append(newGroupModels, ex)
						} else {
							newGroupModels = append(newGroupModels, model.UpstreamRemoteModelPricing{
								ModelName:   mName,
								QuotaType:   0,
								ModelRatio:  1.0,
								PriceSource: "upstream_v1_models",
							})
						}
					}
					prof.UpstreamGroups[gi].Models = newGroupModels
					prof.UpstreamGroups[gi].ModelCount = len(newGroupModels)
					prof.UpstreamGroups[gi].SyncedAt = time.Now().Unix()
					changed = true
				}
			}
		}
		if changed {
			savedProfiles[bURL] = prof
			sourceUpdated++
		}
	}

	if sourceUpdated > 0 {
		_ = model.SaveAllUpstreamSourceProfiles(savedProfiles)
		model.InvalidateUpstreamSourceProfilesCache()
	}

	common.SysLog(fmt.Sprintf("[UpstreamModelsSync] Completed: %d/%d targets replied, %d channels updated, %d sources updated", len(targetModels), totalKeys, channelUpdated, sourceUpdated))
	return channelUpdated, sourceUpdated, totalKeys
}

// SyncAllUpstreamModelsHandler 手动触发全量带 Key 渠道与分组模型拉取 (POST /api/channel/sources/sync_all_models)
func SyncAllUpstreamModelsHandler(c *gin.Context) {
	apply, _ := strconv.ParseBool(c.DefaultQuery("apply", "true"))
	chUpdated, srcUpdated, total := SyncAllUpstreamModelsByKeys(apply)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("已完成全部 %d 个有 Key 目标模型拉取：已更新 %d 个渠道，%d 个上游站点分组", total, chUpdated, srcUpdated),
		"data": gin.H{
			"total_targets":    total,
			"channels_updated": chUpdated,
			"sources_updated":  srcUpdated,
		},
	})
}

