package relay

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func activeForcedResponseRule(c *gin.Context, info *relaycommon.RelayInfo) (*dto.ChannelForcedResponse, bool) {
	if c == nil || info == nil {
		return nil, false
	}
	var setting dto.ChannelSettings
	if info.ChannelMeta != nil {
		setting = info.ChannelSetting
	} else if ctxSetting, ok := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting); ok {
		setting = ctxSetting
	}
	rule := setting.ForcedResponse
	if !rule.IsActive() {
		return nil, false
	}
	userID := info.UserId
	if userID <= 0 {
		userID = common.GetContextKeyInt(c, constant.ContextKeyUserId)
	}
	tokenID := info.TokenId
	if tokenID <= 0 {
		tokenID = common.GetContextKeyInt(c, constant.ContextKeyTokenId)
	}
	if !rule.MatchesScope(userID, tokenID) {
		return nil, false
	}
	return rule, true
}

// ShouldApplyPreAttemptForcedResponse reports whether the selected channel is
// configured for unconditional ("always") forced responses matching the caller.
func ShouldApplyPreAttemptForcedResponse(c *gin.Context, info *relaycommon.RelayInfo) bool {
	rule, ok := activeForcedResponseRule(c, info)
	if !ok {
		return false
	}
	return rule.NormalizedTriggerMode() == dto.ForcedResponseTriggerAlways
}

// ShouldApplyPostAttemptForcedResponse reports whether a failed upstream
// attempt matches the channel's configured upstream status-code trigger.
func ShouldApplyPostAttemptForcedResponse(c *gin.Context, info *relaycommon.RelayInfo, apiErr *types.NewAPIError) bool {
	if apiErr == nil {
		return false
	}
	rule, ok := activeForcedResponseRule(c, info)
	if !ok {
		return false
	}
	if rule.NormalizedTriggerMode() == dto.ForcedResponseTriggerAlways {
		return true
	}
	return rule.MatchesUpstreamStatus(apiErr.StatusCode)
}

// ApplyForcedRelayResponse writes the channel's configured forced response in
// the client's API protocol and applies normal billing for 2xx responses (or
// refunds pre-consumed quota for non-2xx error responses) without affecting
// channel/key health or retries.
func ApplyForcedRelayResponse(c *gin.Context, relayFormat types.RelayFormat, info *relaycommon.RelayInfo, ws *websocket.Conn) bool {
	rule, ok := activeForcedResponseRule(c, info)
	if !ok {
		return false
	}

	statusCode := rule.NormalizedStatusCode()
	content := rule.Content
	visibleModel := "gpt-4o"
	if info.OriginModelName != "" {
		visibleModel = info.OriginModelName
	}

	usage := service.ResponseText2Usage(c, content, visibleModel, info.GetEstimatePromptTokens())
	if usage == nil {
		usage = &dto.Usage{}
	}

	if req, isOpenAI := info.Request.(*dto.GeneralOpenAIRequest); isOpenAI && req.StreamOptions != nil {
		info.ShouldIncludeUsage = req.StreamOptions.IncludeUsage
	} else {
		info.ShouldIncludeUsage = true
	}

	if relayFormat == types.RelayFormatOpenAIRealtime {
		writeForcedRealtimeResponse(c, ws, statusCode, content, "resp_"+forcedRequestID(c))
	} else if rule.RawBody {
		writeForcedRawBodyResponse(c, statusCode, content)
	} else if statusCode >= 200 && statusCode < 300 {
		writeForcedSuccessHTTPResponse(c, relayFormat, info, statusCode, content, visibleModel, usage)
	} else {
		writeForcedErrorHTTPResponse(c, relayFormat, statusCode, content)
	}

	if statusCode >= 200 && statusCode < 300 {
		if info.FirstResponseTime.IsZero() {
			info.FirstResponseTime = time.Now()
		}
		service.PostTextConsumeQuota(c, info, usage, nil)
	} else if info.Billing != nil {
		info.Billing.Refund(c)
	}
	return true
}

func forcedRequestID(c *gin.Context) string {
	if c == nil {
		return "forced"
	}
	if id := strings.TrimSpace(c.GetString(common.RequestIdKey)); id != "" {
		return id
	}
	return "forced"
}

func isAlreadySSEStream(c *gin.Context) bool {
	return c != nil && c.Writer != nil && c.Writer.Written() &&
		strings.HasPrefix(c.Writer.Header().Get("Content-Type"), "text/event-stream")
}

func writeForcedRawBodyResponse(c *gin.Context, statusCode int, content string) {
	if isAlreadySSEStream(c) {
		_ = helper.StringData(c, content)
		return
	}
	contentType := "text/plain; charset=utf-8"
	trimmed := strings.TrimSpace(content)
	if trimmed != "" && (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && json.Valid([]byte(trimmed)) {
		contentType = "application/json; charset=utf-8"
	}
	c.Data(statusCode, contentType, []byte(content))
}

func writeForcedRealtimeResponse(c *gin.Context, ws *websocket.Conn, statusCode int, content string, respID string) {
	if ws == nil {
		return
	}
	if statusCode < 200 || statusCode >= 300 {
		helper.WssError(c, ws, types.OpenAIError{
			Message: content,
			Type:    "api_error",
			Code:    strconv.Itoa(statusCode),
		})
		return
	}
	_ = helper.WssObject(c, ws, map[string]any{
		"type":     "response.text.delta",
		"event_id": helper.GetLocalRealtimeID(c),
		"delta":    content,
	})
	_ = helper.WssObject(c, ws, map[string]any{
		"type":     "response.done",
		"event_id": helper.GetLocalRealtimeID(c),
		"response": map[string]any{
			"id":     respID,
			"object": "realtime.response",
			"status": "completed",
		},
	})
}

func writeForcedSuccessHTTPResponse(c *gin.Context, relayFormat types.RelayFormat, info *relaycommon.RelayInfo, statusCode int, content string, visibleModel string, usage *dto.Usage) {
	stream := info.IsStream || isAlreadySSEStream(c)
	reqID := forcedRequestID(c)
	now := time.Now().Unix()

	switch relayFormat {
	case types.RelayFormatClaude:
		msgID := "msg_" + reqID
		claudeUsage := &dto.ClaudeUsage{
			InputTokens:  usage.PromptTokens,
			OutputTokens: usage.CompletionTokens,
		}
		if !stream {
			c.JSON(statusCode, dto.ClaudeResponse{
				Id:         msgID,
				Type:       "message",
				Role:       "assistant",
				Model:      visibleModel,
				StopReason: "end_turn",
				Content:    []dto.ClaudeMediaMessage{{Type: dto.ContentTypeText, Text: common.GetPointer(content)}},
				Usage:      claudeUsage,
			})
			return
		}
		helper.SetEventStreamHeaders(c)
		if !c.Writer.Written() && statusCode != http.StatusOK {
			c.Status(statusCode)
		}
		_ = helper.ClaudeData(c, dto.ClaudeResponse{
			Type: "message_start",
			Message: &dto.ClaudeMediaMessage{
				Id:      msgID,
				Type:    "message",
				Role:    "assistant",
				Model:   visibleModel,
				Content: []any{},
				Usage:   &dto.ClaudeUsage{InputTokens: usage.PromptTokens},
			},
		})
		_ = helper.ClaudeData(c, dto.ClaudeResponse{
			Type:         "content_block_start",
			Index:        common.GetPointer(0),
			ContentBlock: &dto.ClaudeMediaMessage{Type: dto.ContentTypeText, Text: common.GetPointer("")},
		})
		_ = helper.ClaudeData(c, dto.ClaudeResponse{
			Type:  "content_block_delta",
			Index: common.GetPointer(0),
			Delta: &dto.ClaudeMediaMessage{Type: "text_delta", Text: common.GetPointer(content)},
		})
		_ = helper.ClaudeData(c, dto.ClaudeResponse{
			Type:  "content_block_stop",
			Index: common.GetPointer(0),
		})
		_ = helper.ClaudeData(c, dto.ClaudeResponse{
			Type:  "message_delta",
			Delta: &dto.ClaudeMediaMessage{StopReason: common.GetPointer("end_turn")},
			Usage: claudeUsage,
		})
		_ = helper.ClaudeData(c, dto.ClaudeResponse{Type: "message_stop"})

	case types.RelayFormatOpenAIResponses:
		respID := "resp_" + reqID
		itemID := "msg_" + reqID
		completedItem := dto.ResponsesOutput{
			Type:   "message",
			ID:     itemID,
			Status: "completed",
			Role:   "assistant",
			Content: []dto.ResponsesOutputContent{
				{Type: "output_text", Text: content, Annotations: []any{}},
			},
		}
		baseResp := dto.OpenAIResponsesResponse{
			ID:                 respID,
			Object:             "response",
			CreatedAt:          dto.IntValue(now),
			Status:             json.RawMessage(`"completed"`),
			Instructions:       json.RawMessage(`null`),
			Model:              visibleModel,
			Output:             []dto.ResponsesOutput{completedItem},
			ParallelToolCalls:  true,
			PreviousResponseID: json.RawMessage(`null`),
			ToolChoice:         json.RawMessage(`"auto"`),
			Truncation:         json.RawMessage(`"disabled"`),
			Usage:              usage,
			User:               json.RawMessage(`null`),
			Metadata:           json.RawMessage(`{}`),
		}
		if !stream {
			c.JSON(statusCode, baseResp)
			return
		}
		helper.SetEventStreamHeaders(c)
		if !c.Writer.Written() && statusCode != http.StatusOK {
			c.Status(statusCode)
		}
		inProgressResp := baseResp
		inProgressResp.Status = json.RawMessage(`"in_progress"`)
		inProgressResp.Output = []dto.ResponsesOutput{}
		inProgressResp.Usage = nil

		inProgressItem := completedItem
		inProgressItem.Status = "in_progress"
		inProgressItem.Content = []dto.ResponsesOutputContent{}

		emitResponsesSSE(c, dto.ResponsesStreamResponse{
			Type:           "response.created",
			Response:       &inProgressResp,
			SequenceNumber: common.GetPointer(0),
		})
		emitResponsesSSE(c, dto.ResponsesStreamResponse{
			Type:           dto.ResponsesOutputTypeItemAdded,
			OutputIndex:    common.GetPointer(0),
			Item:           &inProgressItem,
			SequenceNumber: common.GetPointer(1),
		})
		emitResponsesSSE(c, dto.ResponsesStreamResponse{
			Type:           "response.output_text.delta",
			OutputIndex:    common.GetPointer(0),
			ContentIndex:   common.GetPointer(0),
			ItemID:         itemID,
			Delta:          content,
			SequenceNumber: common.GetPointer(2),
		})
		emitResponsesSSE(c, dto.ResponsesStreamResponse{
			Type:           "response.output_text.done",
			OutputIndex:    common.GetPointer(0),
			ContentIndex:   common.GetPointer(0),
			ItemID:         itemID,
			Text:           common.GetPointer(content),
			SequenceNumber: common.GetPointer(3),
		})
		emitResponsesSSE(c, dto.ResponsesStreamResponse{
			Type:           dto.ResponsesOutputTypeItemDone,
			OutputIndex:    common.GetPointer(0),
			Item:           &completedItem,
			SequenceNumber: common.GetPointer(4),
		})
		emitResponsesSSE(c, dto.ResponsesStreamResponse{
			Type:           "response.completed",
			Response:       &baseResp,
			SequenceNumber: common.GetPointer(5),
		})

	case types.RelayFormatGemini:
		payload := dto.GeminiChatResponse{
			Candidates: []dto.GeminiChatCandidate{
				{
					Content: dto.GeminiChatContent{
						Role:  "model",
						Parts: []dto.GeminiPart{{Text: content}},
					},
					FinishReason: common.GetPointer("STOP"),
					Index:        0,
				},
			},
			UsageMetadata: dto.GeminiUsageMetadata{
				PromptTokenCount:     usage.PromptTokens,
				CandidatesTokenCount: usage.CompletionTokens,
				TotalTokenCount:      usage.TotalTokens,
			},
			HasUsageMetadata: true,
		}
		if !stream {
			c.JSON(statusCode, payload)
			return
		}
		helper.SetEventStreamHeaders(c)
		if !c.Writer.Written() && statusCode != http.StatusOK {
			c.Status(statusCode)
		}
		_ = helper.ObjectData(c, payload)

	default:
		respID := helper.GetResponseID(c)
		if !stream {
			c.JSON(statusCode, dto.TextResponse{
				Id:      respID,
				Object:  "chat.completion",
				Created: now,
				Model:   visibleModel,
				Choices: []dto.OpenAITextResponseChoice{
					{
						Index:        0,
						Message:      dto.Message{Role: "assistant", Content: content},
						FinishReason: "stop",
					},
				},
				Usage: *usage,
			})
			return
		}
		helper.SetEventStreamHeaders(c)
		if !c.Writer.Written() && statusCode != http.StatusOK {
			c.Status(statusCode)
		}
		_ = helper.ObjectData(c, helper.GenerateStartEmptyResponse(respID, now, visibleModel, nil))
		_ = helper.ObjectData(c, &dto.ChatCompletionsStreamResponse{
			Id:      respID,
			Object:  "chat.completion.chunk",
			Created: now,
			Model:   visibleModel,
			Choices: []dto.ChatCompletionsStreamResponseChoice{
				{
					Index: 0,
					Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
						Content: common.GetPointer(content),
					},
				},
			},
		})
		_ = helper.ObjectData(c, helper.GenerateStopResponse(respID, now, visibleModel, "stop"))
		if info.ShouldIncludeUsage {
			_ = helper.ObjectData(c, helper.GenerateFinalUsageResponse(respID, now, visibleModel, *usage))
		}
		helper.Done(c)
	}
}

func emitResponsesSSE(c *gin.Context, event dto.ResponsesStreamResponse) {
	raw, err := common.Marshal(event)
	if err != nil {
		return
	}
	_ = helper.ResponseChunkData(c, event, string(raw))
}

func writeForcedErrorHTTPResponse(c *gin.Context, relayFormat types.RelayFormat, statusCode int, content string) {
	if isAlreadySSEStream(c) {
		if relayFormat == types.RelayFormatClaude {
			_ = helper.ClaudeData(c, dto.ClaudeResponse{
				Type: "error",
				Error: types.ClaudeError{
					Type:    "api_error",
					Message: content,
				},
			})
			return
		}
		_ = helper.ObjectData(c, gin.H{
			"error": types.OpenAIError{
				Message: content,
				Type:    "api_error",
				Code:    strconv.Itoa(statusCode),
			},
		})
		return
	}

	c.Header("Content-Type", "application/json; charset=utf-8")
	switch relayFormat {
	case types.RelayFormatClaude:
		c.JSON(statusCode, gin.H{
			"type": "error",
			"error": types.ClaudeError{
				Type:    "api_error",
				Message: content,
			},
		})
	case types.RelayFormatGemini:
		statusText := "FAILED_PRECONDITION"
		switch {
		case statusCode == http.StatusTooManyRequests:
			statusText = "RESOURCE_EXHAUSTED"
		case statusCode >= 500:
			statusText = "UNAVAILABLE"
		case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
			statusText = "PERMISSION_DENIED"
		}
		c.JSON(statusCode, gin.H{
			"error": gin.H{
				"code":    statusCode,
				"message": content,
				"status":  statusText,
			},
		})
	default:
		c.JSON(statusCode, gin.H{
			"error": types.OpenAIError{
				Message: content,
				Type:    "api_error",
				Code:    strconv.Itoa(statusCode),
			},
		})
	}
}
