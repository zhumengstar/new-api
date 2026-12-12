package service

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestUserRestrictionRoutingLogic(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Test case 1: Context without user ID
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	param := &RetryParam{
		Ctx:       c,
		ModelName: "gpt-4o",
	}

	assert.Equal(t, 0, param.Ctx.GetInt("id"))

	// Test case 2: Context with user ID
	c.Set("id", 436)
	assert.Equal(t, 436, param.Ctx.GetInt("id"))

	// Test case 3: Channel other settings serialization of AllowedUserIds
	settings := kitdto.ChannelOtherSettings{
		AllowedUserIds: []int{436, 567},
	}
	assert.Equal(t, []int{436, 567}, settings.AllowedUserIds)
}

func TestRetryParamChannelTried(t *testing.T) {
	param := &RetryParam{}
	param.MarkChannelTried(10)
	assert.True(t, param.TriedChannelIds[10])
	assert.False(t, param.TriedChannelIds[20])
}

func TestCacheGetRandomSatisfiedChannelRestrictedDisabledChannelRouting(t *testing.T) {
	originalDB := model.DB
	originalMemoryCacheEnabled := common.MemoryCacheEnabled

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}))
	model.DB = db
	common.MemoryCacheEnabled = true

	defer func() {
		model.DB = originalDB
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
		if originalMemoryCacheEnabled && originalDB != nil &&
			originalDB.Migrator().HasTable(&model.Channel{}) && originalDB.Migrator().HasTable(&model.Ability{}) {
			model.InitChannelCache()
		}
		sqlDB, err := db.DB()
		if err == nil {
			require.NoError(t, sqlDB.Close())
		}
	}()

	priority10 := int64(10)
	priority5 := int64(5)
	weight1 := uint(100)

	// 插入专属渠道 380（已禁用）
	ch380 := &model.Channel{
		Id:       380,
		Type:     constant.ChannelTypeOpenAI,
		Key:      "sk-380",
		Status:   common.ChannelStatusManuallyDisabled, // 禁用
		Name:     "专属渠道380(禁用)",
		Group:    "Gemini组",
		Models:   "gemini-2.5-flash",
		Priority: &priority10,
		Weight:   &weight1,
	}
	ch380.SetOtherSettings(kitdto.ChannelOtherSettings{
		AllowedUserIds: []int{371, 563},
	})
	require.NoError(t, db.Create(ch380).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "Gemini组",
		Model:     "gemini-2.5-flash",
		ChannelId: 380,
		Enabled:   false,
		Priority:  &priority10,
		Weight:    weight1,
	}).Error)

	// 插入公共渠道 365（启用）
	ch365 := &model.Channel{
		Id:       365,
		Type:     constant.ChannelTypeOpenAI,
		Key:      "sk-365",
		Status:   common.ChannelStatusEnabled, // 启用
		Name:     "公共渠道365",
		Group:    "Gemini组",
		Models:   "gemini-2.5-flash,claude-3-5-sonnet",
		Priority: &priority5,
		Weight:   &weight1,
	}
	require.NoError(t, db.Create(ch365).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "Gemini组",
		Model:     "gemini-2.5-flash",
		ChannelId: 365,
		Enabled:   true,
		Priority:  &priority5,
		Weight:    weight1,
	}).Error)

	model.InitChannelCache()

	gin.SetMode(gin.TestMode)

	// 1. 专属用户 371 发起请求：即使专属渠道 380 被禁用，也必须走渠道 380
	w1 := httptest.NewRecorder()
	ctx1, _ := gin.CreateTestContext(w1)
	ctx1.Set("id", 371)
	retry1 := 0
	param1 := &RetryParam{
		Ctx:         ctx1,
		TokenGroup:  "Gemini组",
		ModelName:   "gemini-2.5-flash",
		RequestPath: "/v1/chat/completions",
		Retry:       &retry1,
	}
	selectedCh1, _, err1 := CacheGetRandomSatisfiedChannel(param1)
	require.NoError(t, err1)
	require.NotNil(t, selectedCh1)
	assert.Equal(t, 380, selectedCh1.Id, "专属用户即使专属渠道被禁用也必须路由到渠道 380")

	// 2. 专属用户 371 重试排除 380 之后，绝不能逃逸到公共渠道 365
	param1.MarkChannelTried(380)
	selectedCh1Retry, _, err1Retry := CacheGetRandomSatisfiedChannel(param1)
	assert.NoError(t, err1Retry)
	assert.Nil(t, selectedCh1Retry, "排除专属渠道后绝不能逃逸到公共渠道 365")

	// 3. 普通用户 999 发起请求：绝不能路由到已禁用的专属渠道 380，只能路由到公共渠道 365
	w2 := httptest.NewRecorder()
	ctx2, _ := gin.CreateTestContext(w2)
	ctx2.Set("id", 999)
	retry2 := 0
	param2 := &RetryParam{
		Ctx:         ctx2,
		TokenGroup:  "Gemini组",
		ModelName:   "gemini-2.5-flash",
		RequestPath: "/v1/chat/completions",
		Retry:       &retry2,
	}
	selectedCh2, _, err2 := CacheGetRandomSatisfiedChannel(param2)
	require.NoError(t, err2)
	require.NotNil(t, selectedCh2)
	assert.Equal(t, 365, selectedCh2.Id, "普通用户走公共渠道 365")

	// 4. 核心安全验证：启用的渠道即使配置了指定专属用户，普通用户依然可以正常访问（确保普通大客户不发生断流）
	priority20 := int64(20)
	ch428 := &model.Channel{
		Id:       428,
		Type:     constant.ChannelTypeOpenAI,
		Key:      "sk-428",
		Status:   common.ChannelStatusEnabled, // 启用状态
		Name:     "渠道428(启用的专属渠道)",
		Group:    "cc反重力按量",
		Models:   "claude-opus-4-6",
		Priority: &priority20,
		Weight:   &weight1,
	}
	ch428.SetOtherSettings(kitdto.ChannelOtherSettings{
		AllowedUserIds: []int{382}, // 指定了客户 382
	})
	require.NoError(t, db.Create(ch428).Error)
	model.InitChannelCache()

	// 普通客户 435 请求该分组该模型，绝不能命中未给自己绑定的专属渠道 428
	w3 := httptest.NewRecorder()
	ctx3, _ := gin.CreateTestContext(w3)
	ctx3.Set("id", 435)
	retry3 := 0
	param3 := &RetryParam{
		Ctx:         ctx3,
		TokenGroup:  "cc反重力按量",
		ModelName:   "claude-opus-4-6",
		RequestPath: "/v1/messages",
		Retry:       &retry3,
	}
	selectedCh3, _, err3 := CacheGetRandomSatisfiedChannel(param3)
	require.NoError(t, err3)
	assert.Nil(t, selectedCh3, "普通客户不能访问专属客户渠道 428")

	// 受限客户 382 请求时，也正常且只能走渠道 428
	w4 := httptest.NewRecorder()
	ctx4, _ := gin.CreateTestContext(w4)
	ctx4.Set("id", 382)
	retry4 := 0
	param4 := &RetryParam{
		Ctx:         ctx4,
		TokenGroup:  "cc反重力按量",
		ModelName:   "claude-opus-4-6",
		RequestPath: "/v1/messages",
		Retry:       &retry4,
	}
	selectedCh4, _, err4 := CacheGetRandomSatisfiedChannel(param4)
	require.NoError(t, err4)
	require.NotNil(t, selectedCh4)
	assert.Equal(t, 428, selectedCh4.Id, "专属客户只能走其指定的渠道 428")

	// 5. 验证双开关：
	// (a) 开启 AllowBindUsersOtherChannels=true, AllowOtherUsers=false，同时新增高优先级公共渠道 478 (prio 183)
	priority183 := int64(183)
	ch478 := &model.Channel{
		Id:       478,
		Type:     constant.ChannelTypeOpenAI,
		Key:      "sk-478",
		Status:   common.ChannelStatusEnabled,
		Name:     "高优公共渠道478",
		Group:    "cc反重力按量",
		Models:   "claude-opus-4-6",
		Priority: &priority183,
		Weight:   &weight1,
	}
	require.NoError(t, db.Create(ch478).Error)
	ch428.SetOtherSettings(kitdto.ChannelOtherSettings{
		AllowedUserIds:              []int{382},
		AllowBindUsersOtherChannels: true,
		AllowOtherUsers:             false,
	})
	require.NoError(t, db.Model(ch428).Update("settings", ch428.OtherSettings).Error)
	model.InitChannelCache()

	// 绑定客户 382 首次请求优先走高优先级公共渠道 478，排除 478 后回退到专属渠道 428
	selectedCh5First, _, err5First := CacheGetRandomSatisfiedChannel(param4)
	require.NoError(t, err5First)
	require.NotNil(t, selectedCh5First)
	assert.Equal(t, 478, selectedCh5First.Id, "开启允许绑定客户请求其他公共渠道后，优先走高优公共渠道 478")

	param4Fallback := &RetryParam{
		Ctx:         ctx4,
		TokenGroup:  "cc反重力按量",
		ModelName:   "claude-opus-4-6",
		RequestPath: "/v1/messages",
		Retry:       &retry4,
	}
	param4Fallback.MarkChannelTried(478)
	selectedCh5Fallback, _, err5Fallback := CacheGetRandomSatisfiedChannel(param4Fallback)
	require.NoError(t, err5Fallback)
	require.NotNil(t, selectedCh5Fallback)
	assert.Equal(t, 428, selectedCh5Fallback.Id, "高优公共渠道 478 失败后，绑定客户 382 自动回退到专属渠道 428")

	// 普通客户 435 排除公共渠道 478 后，因为 AllowOtherUsers=false，仍然不能走 428
	param3Fallback := &RetryParam{
		Ctx:         ctx3,
		TokenGroup:  "cc反重力按量",
		ModelName:   "claude-opus-4-6",
		RequestPath: "/v1/messages",
		Retry:       &retry3,
	}
	param3Fallback.MarkChannelTried(478)
	selectedCh3Blocked, _, err3Blocked := CacheGetRandomSatisfiedChannel(param3Fallback)
	require.NoError(t, err3Blocked)
	assert.Nil(t, selectedCh3Blocked, "AllowOtherUsers=false 时，普通客户绝不能走 428")

	// (b) 开启 AllowOtherUsers=true 后，普通客户 435 在排除 478 后也可以走 428
	ch428.SetOtherSettings(kitdto.ChannelOtherSettings{
		AllowedUserIds:              []int{382},
		AllowBindUsersOtherChannels: true,
		AllowOtherUsers:             true,
	})
	require.NoError(t, db.Model(ch428).Update("settings", ch428.OtherSettings).Error)
	model.InitChannelCache()

	selectedCh3Allowed, _, err3Allowed := CacheGetRandomSatisfiedChannel(param3Fallback)
	require.NoError(t, err3Allowed)
	require.NotNil(t, selectedCh3Allowed)
	assert.Equal(t, 428, selectedCh3Allowed.Id, "AllowOtherUsers=true 时，普通客户也可请求 428")
}

func TestSamePriorityMultiChannelAndMultiPassRetries(t *testing.T) {
	originalDB := model.DB
	originalMemoryCacheEnabled := common.MemoryCacheEnabled

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}))
	model.DB = db
	common.MemoryCacheEnabled = true

	defer func() {
		model.DB = originalDB
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
		if originalMemoryCacheEnabled && originalDB != nil &&
			originalDB.Migrator().HasTable(&model.Channel{}) && originalDB.Migrator().HasTable(&model.Ability{}) {
			model.InitChannelCache()
		}
		sqlDB, err := db.DB()
		if err == nil {
			require.NoError(t, sqlDB.Close())
		}
	}()

	prioHigh := int64(777)
	prioLow := int64(666)
	w20 := uint(20)
	w10 := uint(10)

	// Priority 777 has two channels: 501 (weight 20) and 502 (weight 10)
	// Priority 666 has one channel: 503 (weight 10)
	for _, ch := range []*model.Channel{
		{Id: 501, Type: constant.ChannelTypeOpenAI, Key: "k1", Status: common.ChannelStatusEnabled, Name: "ch-501", Group: "test-group", Models: "gemini-4-argon", Priority: &prioHigh, Weight: &w20},
		{Id: 502, Type: constant.ChannelTypeOpenAI, Key: "k2", Status: common.ChannelStatusEnabled, Name: "ch-502", Group: "test-group", Models: "gemini-4-argon", Priority: &prioHigh, Weight: &w10},
		{Id: 503, Type: constant.ChannelTypeOpenAI, Key: "k3", Status: common.ChannelStatusEnabled, Name: "ch-503", Group: "test-group", Models: "gemini-4-argon", Priority: &prioLow, Weight: &w10},
	} {
		require.NoError(t, db.Create(ch).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group: "test-group", Model: "gemini-4-argon", ChannelId: ch.Id, Enabled: true, Priority: ch.Priority, Weight: *ch.Weight,
		}).Error)
	}
	model.InitChannelCache()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	retry := 0
	param := &RetryParam{
		Ctx:            ctx,
		TokenGroup:     "test-group",
		ModelName:      "gemini-4-argon",
		RequestPath:    "/v1/chat/completions",
		Retry:          &retry,
		AllowMultiPass: false,
	}

	var sequence []int
	for attempt := 0; attempt <= 2; attempt++ {
		param.Retry = &attempt
		ch, _, err := CacheGetRandomSatisfiedChannel(param)
		require.NoError(t, err)
		require.NotNil(t, ch, "attempt %d must not return nil", attempt)
		sequence = append(sequence, ch.Id)
		param.MarkChannelTried(ch.Id)
	}

	// First 2 attempts must exhaust Priority 777 (501 and 502) without repeating:
	assert.Contains(t, []int{501, 502}, sequence[0])
	assert.Contains(t, []int{501, 502}, sequence[1])
	assert.NotEqual(t, sequence[0], sequence[1], "must switch to the other channel in the same priority")
	// 3rd attempt (index 2) drops to Priority 666 (channel 503):
	assert.Equal(t, 503, sequence[2], "after priority 777 is exhausted, must fall through to priority 666")

	// 4th attempt (index 3) must return nil since all channels have been tried once:
	attempt3 := 3
	param.Retry = &attempt3
	chAfterAll, _, err := CacheGetRandomSatisfiedChannel(param)
	require.NoError(t, err)
	assert.Nil(t, chAfterAll, "must not repeat already-tried channels")
}

func TestUserChannelModelRulesBlockRouting(t *testing.T) {
	originalDB := model.DB
	originalMemoryCacheEnabled := common.MemoryCacheEnabled

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}))
	model.DB = db
	common.MemoryCacheEnabled = true

	defer func() {
		model.DB = originalDB
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
		if originalMemoryCacheEnabled && originalDB != nil &&
			originalDB.Migrator().HasTable(&model.Channel{}) && originalDB.Migrator().HasTable(&model.Ability{}) {
			model.InitChannelCache()
		}
		sqlDB, err := db.DB()
		if err == nil {
			require.NoError(t, sqlDB.Close())
		}
	}()

	priority10 := int64(10)
	weight1 := uint(100)

	// 创建渠道 538 与 537，均支持 gemini-3.8-flash 和 gemini-3.1-flash-lite
	ch538 := &model.Channel{
		Id:       538,
		Type:     constant.ChannelTypeGemini,
		Key:      "sk-538",
		Status:   common.ChannelStatusEnabled,
		Name:     "渠道538",
		Group:    "default",
		Models:   "gemini-3.8-flash,gemini-3.1-flash-lite",
		Priority: &priority10,
		Weight:   &weight1,
	}
	ch537 := &model.Channel{
		Id:       537,
		Type:     constant.ChannelTypeGemini,
		Key:      "sk-537",
		Status:   common.ChannelStatusEnabled,
		Name:     "渠道537",
		Group:    "default",
		Models:   "gemini-3.8-flash,gemini-3.1-flash-lite",
		Priority: &priority10,
		Weight:   &weight1,
	}
	require.NoError(t, db.Create(ch538).Error)
	require.NoError(t, db.Create(ch537).Error)

	for _, m := range []string{"gemini-3.8-flash", "gemini-3.1-flash-lite"} {
		require.NoError(t, db.Create(&model.Ability{Group: "default", Model: m, ChannelId: 538, Enabled: true, Priority: &priority10, Weight: weight1}).Error)
		require.NoError(t, db.Create(&model.Ability{Group: "default", Model: m, ChannelId: 537, Enabled: true, Priority: &priority10, Weight: weight1}).Error)
	}

	model.InitChannelCache()

	gin.SetMode(gin.TestMode)

	// Case 1: 用户 436 设置了禁用渠道 538 的 gemini-3.8-flash
	w1 := httptest.NewRecorder()
	c1, _ := gin.CreateTestContext(w1)
	c1.Set("id", 436)
	c1.Set(string(constant.ContextKeyUserSetting), kitdto.UserSetting{
		UserChannelModelRules: []kitdto.UserChannelModelRule{
			{
				ChannelId: 538,
				Models:    []string{"gemini-3.8-flash"},
			},
		},
	})

	paramUser436Blocked := &RetryParam{
		Ctx:        c1,
		TokenGroup: "default",
		ModelName:  "gemini-3.8-flash",
	}

	for i := 0; i < 5; i++ {
		selectedCh, _, err := CacheGetRandomSatisfiedChannel(paramUser436Blocked)
		require.NoError(t, err)
		require.NotNil(t, selectedCh)
		assert.Equal(t, 537, selectedCh.Id, "用户436被禁用538的gemini-3.8-flash后，绝对不能选中538，只能走537")
	}

	// Case 2: 用户 436 请求 gemini-3.1-flash-lite（未被禁用），可以走 538 也可以走 537
	paramUser436AllowedModel := &RetryParam{
		Ctx:        c1,
		TokenGroup: "default",
		ModelName:  "gemini-3.1-flash-lite",
	}
	hit538 := false
	for i := 0; i < 20; i++ {
		selectedCh, _, err := CacheGetRandomSatisfiedChannel(paramUser436AllowedModel)
		require.NoError(t, err)
		if selectedCh.Id == 538 {
			hit538 = true
			break
		}
	}
	assert.True(t, hit538, "用户436请求未被禁用的模型时，渠道538正常可用")

	// Case 3: 其他未受限的用户（用户 100）请求 gemini-3.8-flash，可以走 538
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Set("id", 100)
	paramOtherUser := &RetryParam{
		Ctx:        c2,
		TokenGroup: "default",
		ModelName:  "gemini-3.8-flash",
	}
	hit538ForOther := false
	for i := 0; i < 20; i++ {
		selectedCh, _, err := CacheGetRandomSatisfiedChannel(paramOtherUser)
		require.NoError(t, err)
		if selectedCh.Id == 538 {
			hit538ForOther = true
			break
		}
	}
	assert.True(t, hit538ForOther, "其他普通用户请求gemini-3.8-flash时，渠道538正常可用")

	// Case 4: 渠道侧主动配置对用户 436 禁用 gemini-3.8-flash (ChannelOtherSettings.UserDisabledModels)
	ch538.SetOtherSettings(kitdto.ChannelOtherSettings{
		UserDisabledModels: []kitdto.ChannelUserDisabledModelRule{
			{
				UserId: 436,
				Models: []string{"gemini-3.8-flash"},
			},
		},
	})
	require.NoError(t, db.Save(ch538).Error)
	model.InitChannelCache()

	w3 := httptest.NewRecorder()
	c3, _ := gin.CreateTestContext(w3)
	c3.Set("id", 436)
	// 用户自身 setting 为空
	c3.Set(string(constant.ContextKeyUserSetting), kitdto.UserSetting{})

	paramChannelConfiguredBlocked := &RetryParam{
		Ctx:        c3,
		TokenGroup: "default",
		ModelName:  "gemini-3.8-flash",
	}

	for i := 0; i < 5; i++ {
		selectedCh, _, err := CacheGetRandomSatisfiedChannel(paramChannelConfiguredBlocked)
		require.NoError(t, err)
		require.NotNil(t, selectedCh)
		assert.Equal(t, 537, selectedCh.Id, "渠道侧配置禁用用户436的gemini-3.8-flash后，用户436绝不能选中538")
	}
}
