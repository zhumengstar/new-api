package controller

import (
	"errors"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRetryOnlyGenericGeminiUpstreamBadRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	err := types.NewOpenAIError(errors.New("The request was invalid."), types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest)

	gemini, _ := gin.CreateTestContext(nil)
	gemini.Set("channel_type", constant.ChannelTypeGemini)
	require.True(t, isRetryableGeminiGenericBadRequest(gemini, err))

	malformedJSON := types.NewOpenAIError(errors.New("Invalid JSON payload received. Closing quote expected in string."), types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest)
	require.False(t, isRetryableGeminiGenericBadRequest(gemini, malformedJSON))

	openAI, _ := gin.CreateTestContext(nil)
	openAI.Set("channel_type", constant.ChannelTypeOpenAI)
	require.False(t, isRetryableGeminiGenericBadRequest(openAI, err))
	require.False(t, isRetryableGeminiGenericBadRequest(gemini, nil))
}
