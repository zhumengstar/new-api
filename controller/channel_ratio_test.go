package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestValidateChannelRatio(t *testing.T) {
	tests := []struct {
		name    string
		ratio   float64
		wantErr string
	}{
		{name: "zero is preserved", ratio: 0},
		{name: "decimal ratio", ratio: 0.065},
		{name: "negative ratio", ratio: -0.01, wantErr: "channel ratio"},
		{name: "ratio above limit", ratio: maxChannelRatio + 1, wantErr: "channel ratio"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			channel := &model.Channel{ChannelRatio: &test.ratio}
			err := validateChannel(channel, false)
			if test.wantErr != "" {
				require.ErrorContains(t, err, test.wantErr)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestUpdateChannelRatioOnlyDoesNotRebuildAbilities(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	weight := uint(10)
	channel := model.Channel{
		Type:   1,
		Status: common.ChannelStatusEnabled,
		Name:   "ratio-only",
		Key:    "key",
		Models: "model-a",
		Group:  "default",
		Weight: &weight,
	}
	require.NoError(t, channel.Insert())
	require.NoError(t, model.DB.Model(&model.Ability{}).
		Where("channel_id = ?", channel.Id).
		Update("weight", 777).Error)

	callbackName := "test:channel_ratio_update_avoids_ability_rebuild"
	deleteAttempts := 0
	callbackRegistered := true
	require.NoError(t, model.DB.Callback().Delete().Before("gorm:delete").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "abilities" {
			deleteAttempts++
			tx.AddError(errors.New("channel ratio update must not rebuild abilities"))
		}
	}))
	t.Cleanup(func() {
		if callbackRegistered {
			_ = model.DB.Callback().Delete().Remove(callbackName)
		}
	})

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Set("id", 1)
	context.Set("role", common.RoleRootUser)
	context.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/channel/",
		strings.NewReader(fmt.Sprintf(`{"id":%d,"channel_ratio":0.125}`, channel.Id)),
	)
	context.Request.Header.Set("Content-Type", "application/json")
	UpdateChannel(context)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Zero(t, deleteAttempts)

	var stored model.Channel
	require.NoError(t, model.DB.First(&stored, channel.Id).Error)
	require.NotNil(t, stored.ChannelRatio)
	assert.InDelta(t, 0.125, *stored.ChannelRatio, 1e-12)

	var ability model.Ability
	require.NoError(t, model.DB.Where("channel_id = ?", channel.Id).First(&ability).Error)
	assert.Equal(t, uint(777), ability.Weight)

	require.NoError(t, model.DB.Callback().Delete().Remove(callbackName))
	callbackRegistered = false
}

func TestCopyChannelPreservesAndOverridesChannelRatio(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	ratio := 0.07
	channel := model.Channel{
		Type:         1,
		Status:       common.ChannelStatusEnabled,
		Name:         "ratio-source",
		Key:          "key-source",
		Models:       "model-a",
		Group:        "default",
		ChannelRatio: &ratio,
	}
	require.NoError(t, channel.Insert())
	_ = model.DB.Model(&model.Channel{}).Where("id = ?", channel.Id).Update("channel_ratio", ratio).Error

	gin.SetMode(gin.TestMode)

	// Case 1: Default copy retains source channel ratio
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 1)
	ctx.Set("role", common.RoleRootUser)
	ctx.Params = []gin.Param{{Key: "id", Value: fmt.Sprintf("%d", channel.Id)}}
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		fmt.Sprintf("/api/channel/copy/%d?name=clone-default", channel.Id),
		nil,
	)
	CopyChannel(ctx)
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"success":true`)

	var cloneDefault model.Channel
	require.NoError(t, model.DB.Where("name = ?", "clone-default").First(&cloneDefault).Error)
	require.NotNil(t, cloneDefault.ChannelRatio)
	assert.InDelta(t, 0.07, *cloneDefault.ChannelRatio, 1e-12)

	// Case 2: Custom channel_ratio specified in query override
	recorder2 := httptest.NewRecorder()
	ctx2, _ := gin.CreateTestContext(recorder2)
	ctx2.Set("id", 1)
	ctx2.Set("role", common.RoleRootUser)
	ctx2.Params = []gin.Param{{Key: "id", Value: fmt.Sprintf("%d", channel.Id)}}
	ctx2.Request = httptest.NewRequest(
		http.MethodPost,
		fmt.Sprintf("/api/channel/copy/%d?name=clone-custom&channel_ratio=0.35", channel.Id),
		nil,
	)
	CopyChannel(ctx2)
	require.Equal(t, http.StatusOK, recorder2.Code)
	assert.Contains(t, recorder2.Body.String(), `"success":true`)

	var cloneCustom model.Channel
	require.NoError(t, model.DB.Where("name = ?", "clone-custom").First(&cloneCustom).Error)
	require.NotNil(t, cloneCustom.ChannelRatio)
	assert.InDelta(t, 0.35, *cloneCustom.ChannelRatio, 1e-12)
}
