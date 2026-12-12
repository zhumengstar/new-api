package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMultiStageThresholdBaseRatio(t *testing.T) {
	// 基础阈值 25,000 以 0.20x 为基准
	assert.Equal(t, 25000, computeMultiStageThreshold(25000, 0.20))
	// 接入更便宜 0.10x 按量渠道时，有效阈值自动翻倍，优先走更便宜按量
	assert.Equal(t, 50000, computeMultiStageThreshold(25000, 0.10))
	// 0.20x 故障只剩 0.25x 按量渠道时，有效阈值自动下调至 20,000，更早切换按次省钱
	assert.Equal(t, 20000, computeMultiStageThreshold(25000, 0.25))
	// 0.20x/0.25x 都挂掉只剩 0.50x 时，进一步下调至 10,000
	assert.Equal(t, 10000, computeMultiStageThreshold(25000, 0.50))
	// 0x 免费自建渠道存在时，优先免费按量
	assert.Equal(t, 1<<30, computeMultiStageThreshold(25000, 0))
	// 极小结果保底 1000
	assert.Equal(t, 1000, computeMultiStageThreshold(1000, 2.0))
}
