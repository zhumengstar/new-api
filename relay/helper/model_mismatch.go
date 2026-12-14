package helper

import (
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// InspectAndRecordUpstreamResponseModel checks whether the upstream response's
// reported model/modelVersion matches the requested origin or mapped upstream model,
// recording mismatches on the Gin context for admin monitoring while leaving the
// client-facing response rewritten to OriginModelName.
func InspectAndRecordUpstreamResponseModel(c *gin.Context, info *relaycommon.RelayInfo, upstreamRespModel string) {
	if c == nil || info == nil {
		return
	}
	respModel := strings.TrimSpace(upstreamRespModel)
	if respModel == "" {
		return
	}
	// Record once per request (e.g. first chunk with model/modelVersion)
	if c.GetString("upstream_model_mismatch") != "" {
		return
	}

	origin := strings.TrimSpace(info.GetOriginModelName())
	expectedUp := strings.TrimSpace(info.UpstreamModelName)
	lowerResp := strings.ToLower(respModel)
	lowerOrigin := strings.ToLower(origin)
	lowerExpected := strings.ToLower(expectedUp)

	var reason string
	switch {
	case strings.Contains(lowerResp, "官逆") || strings.Contains(lowerResp, "vt逆") || strings.Contains(lowerResp, "count-[官]"):
		reason = "web_reverse_tag"
	case lowerOrigin != "" &&
		lowerResp != lowerOrigin &&
		!strings.Contains(lowerResp, lowerOrigin) &&
		(lowerExpected == "" || (lowerResp != lowerExpected && !strings.Contains(lowerResp, lowerExpected))):
		reason = "model_mismatch"
	}

	if reason == "" {
		return
	}

	c.Set("upstream_response_model", respModel)
	c.Set("upstream_model_mismatch", reason)
	logger.LogWarn(c, fmt.Sprintf("upstream response model mismatch (%s): channel=#%d origin=%q expected_upstream=%q actual_resp=%q",
		reason, info.ChannelId, origin, expectedUp, respModel))
}
