package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestUpstreamSourceMigrationAndEncryption(t *testing.T) {
	setupChannelStatusTest(t)
	common.CryptoSecret = "test-crypto-secret-32-bytes-key!"
	require.NoError(t, DB.AutoMigrate(&Option{}, &UpstreamSource{}))

	legacyJSON := `{
		"https://api.terrakinc.com": {
			"base_url": "https://api.terrakinc.com",
			"dashboard_url": "https://api.terrakinc.com",
			"upstream_username": "user@example.com",
			"upstream_password": "plain-password-123",
			"upstream_user_id": "271",
			"upstream_access_token": "plain-access-token-xyz",
			"upstream_platform": "newapi",
			"cost_discount_scale": 1,
			"upstream_balance": 313.09,
			"default_cost_ratio": 0.1,
			"group_cost_ratios": {"Gemini4按量组": 0.1},
			"model_cost_rules": [{"group": "*", "models": ["gemini-3.1-flash-image-preview-c"], "mode": "per_call", "price": 0.03}]
		}
	}`
	require.NoError(t, DB.Create(&Option{Key: LegacyUpstreamSourceCostOptionKey, Value: legacyJSON}).Error)

	require.NoError(t, MigrateUpstreamSourcesFromOptionIfNeeded(DB))

	var rawRow UpstreamSource
	require.NoError(t, DB.Where("base_url = ?", "https://api.terrakinc.com").First(&rawRow).Error)
	// Stored credentials in DB must be encrypted, not plaintext
	require.NotEqual(t, "plain-password-123", rawRow.UpstreamPassword)
	require.NotEqual(t, "plain-access-token-xyz", rawRow.UpstreamAccessToken)

	profiles := LoadAllUpstreamSourceProfiles()
	prof, ok := profiles["https://api.terrakinc.com"]
	require.True(t, ok)
	require.Equal(t, "plain-password-123", prof.UpstreamPassword)
	require.Equal(t, "plain-access-token-xyz", prof.UpstreamAccessToken)
	require.Equal(t, "271", prof.UpstreamUserID)
	require.Equal(t, 0.1, prof.GroupCostRatios["Gemini4按量组"])
	require.NotNil(t, prof.UpstreamBalance)
	require.InDelta(t, 313.09, *prof.UpstreamBalance, 0.001)

	// Test single-row upsert
	newBal := 250.5
	prof.UpstreamBalance = &newBal
	prof.GroupCostRatios["Gemini4按量组"] = 0.15
	require.NoError(t, SaveUpstreamSourceProfile("https://api.terrakinc.com", prof))

	reloaded := LoadAllUpstreamSourceProfiles()["https://api.terrakinc.com"]
	require.InDelta(t, 250.5, *reloaded.UpstreamBalance, 0.001)
	require.Equal(t, 0.15, reloaded.GroupCostRatios["Gemini4按量组"])
}
