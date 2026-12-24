package codex

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

type Adaptor struct {
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	return nil, errors.New("codex channel: endpoint not supported")
}

func (a *Adaptor) ConvertClaudeRequest(*gin.Context, *relaycommon.RelayInfo, *dto.ClaudeRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/messages endpoint not supported")
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	return nil, errors.New("codex channel: endpoint not supported")
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	return nil, errors.New("codex channel: endpoint not supported")
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/chat/completions endpoint not supported")
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/rerank endpoint not supported")
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/embeddings endpoint not supported")
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	isCompact := info != nil && info.RelayMode == relayconstant.RelayModeResponsesCompact

	if info != nil && info.ChannelSetting.SystemPrompt != "" {
		systemPrompt := info.ChannelSetting.SystemPrompt

		if len(request.Instructions) == 0 {
			if b, err := common.Marshal(systemPrompt); err == nil {
				request.Instructions = b
			} else {
				return nil, err
			}
		} else if info.ChannelSetting.SystemPromptOverride {
			var existing string
			if err := common.Unmarshal(request.Instructions, &existing); err == nil {
				existing = strings.TrimSpace(existing)
				if existing == "" {
					if b, err := common.Marshal(systemPrompt); err == nil {
						request.Instructions = b
					} else {
						return nil, err
					}
				} else {
					if b, err := common.Marshal(systemPrompt + "\n" + existing); err == nil {
						request.Instructions = b
					} else {
						return nil, err
					}
				}
			} else {
				if b, err := common.Marshal(systemPrompt); err == nil {
					request.Instructions = b
				} else {
					return nil, err
				}
			}
		}
	}
	// Codex backend requires the `instructions` field to be present.
	// Keep it consistent with Codex CLI behavior by defaulting to an empty string.
	if len(request.Instructions) == 0 {
		request.Instructions = json.RawMessage(`""`)
	}
	input, err := sanitizeCodexResponsesInputItemIDs(request.Input)
	if err != nil {
		return nil, err
	}
	request.Input = input

	if isCompact {
		return request, nil
	}
	// codex: store must be false
	request.Store = json.RawMessage("false")
	// rm max_output_tokens
	request.MaxOutputTokens = nil
	request.Temperature = nil
	request.FrequencyPenalty = nil
	request.PresencePenalty = nil
	return request, nil
}

// Codex item IDs are issued by the ChatGPT backend as a short lowercase type
// prefix followed by hex segments (a UUID for message/output items, hex for
// reasoning/tool-call items). Foreign providers and chat-to-responses
// bridges mint other shapes such as rs_cpa_chat_<hash>; forwarding those to
// Codex with store=false triggers HTTP 404 "Items are not persisted".
var codexItemIDPattern = regexp.MustCompile(`^[a-z]{2,5}_[0-9a-fA-F]+(?:[_-][0-9a-fA-F]+)*$`)

var codexItemIDPrefixes = map[string]string{
	"reasoning":               "rs_",
	"message":                 "msg_",
	"function_call":           "fc_",
	"function_call_output":    "fco_",
	"custom_tool_call":        "ctc_",
	"custom_tool_call_output": "ctco_",
	"web_search_call":         "ws_",
	"file_search_call":        "fs_",
	"tool_search_call":        "tsc_",
	"tool_search_output":      "tso_",
	"image_generation_call":   "ig_",
	"compaction":              "cmp_",
}

// sanitizeCodexResponsesInputItemIDs removes input item IDs that the Codex
// backend cannot resolve while preserving raw bytes, key order and numbers of
// every untouched item. Reasoning and item_reference items lose their entire
// state when their ID is foreign, so they are dropped; other item types only
// lose the id member because their content and call_id remain valid.
func sanitizeCodexResponsesInputItemIDs(input json.RawMessage) (json.RawMessage, error) {
	if len(input) == 0 {
		return input, nil
	}
	root := ojson.GetBytesNoCopy(input, "@this")
	if !root.IsArray() {
		return input, nil
	}
	elements := root.Array()
	items := make([]string, 0, len(elements))
	changed := false
	for _, item := range elements {
		raw, dropped, updated, err := sanitizeCodexResponsesInputItem(item)
		if err != nil {
			return nil, err
		}
		if dropped {
			changed = true
			continue
		}
		if updated {
			changed = true
			items = append(items, raw)
			continue
		}
		items = append(items, item.Raw)
	}
	if !changed {
		return input, nil
	}
	size := 2 + len(items)
	if len(items) > 0 {
		size += len(items) - 1
	}
	for _, item := range items {
		size += len(item)
	}
	result := make([]byte, 0, size)
	result = append(result, '[')
	for i, item := range items {
		if i > 0 {
			result = append(result, ',')
		}
		result = append(result, item...)
	}
	result = append(result, ']')
	return result, nil
}

func sanitizeCodexResponsesInputItem(item ojson.Result) (raw string, dropped bool, updated bool, err error) {
	if !item.IsObject() {
		return item.Raw, false, false, nil
	}
	itemType := item.Get("type").Str
	idCount := 0
	idInvalid := false
	item.ForEach(func(member, value ojson.Result) bool {
		if member.Str != "id" {
			return true
		}
		idCount++
		if value.Type == ojson.Null {
			return true
		}
		if value.Type != ojson.String || !isCodexItemID(itemType, value.Str) {
			idInvalid = true
		}
		return true
	})
	if idCount == 0 || (idCount == 1 && !idInvalid) {
		return item.Raw, false, false, nil
	}
	if itemType == "reasoning" || itemType == "item_reference" {
		return "", true, true, nil
	}
	doc := ojson.NewDoc([]byte(item.Raw))
	if err := relaycommon.DeleteJSONMember(doc, "id"); err != nil {
		return "", false, false, err
	}
	return string(doc.Bytes()), false, true, nil
}

func isCodexItemID(itemType, id string) bool {
	if !codexItemIDPattern.MatchString(id) {
		return false
	}
	if prefix, ok := codexItemIDPrefixes[itemType]; ok {
		return strings.HasPrefix(id, prefix)
	}
	return true
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoApiRequest(a, c, info, requestBody)
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	switch info.RelayMode {
	case relayconstant.RelayModeAlphaSearch:
		// Alpha search responses are handled by relay.AlphaSearchHelper.
		return nil, types.NewError(errors.New("codex channel: alpha search response should be handled by AlphaSearchHelper"), types.ErrorCodeInvalidRequest)
	case relayconstant.RelayModeResponsesCompact:
		return openai.OaiResponsesCompactionHandler(c, resp)
	case relayconstant.RelayModeResponses:
		if info.IsStream {
			return openai.OaiResponsesStreamHandler(c, info, resp)
		}
		return openai.OaiResponsesHandler(c, info, resp)
	default:
		return nil, types.NewError(errors.New("codex channel: endpoint not supported"), types.ErrorCodeInvalidRequest)
	}
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	var path string
	switch info.RelayMode {
	case relayconstant.RelayModeResponses:
		path = "/backend-api/codex/responses"
	case relayconstant.RelayModeResponsesCompact:
		path = "/backend-api/codex/responses/compact"
	case relayconstant.RelayModeAlphaSearch:
		path = "/backend-api/codex/alpha/search"
	default:
		return "", errors.New("codex channel: only /v1/responses, /v1/responses/compact and /v1/alpha/search are supported")
	}
	return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, path, info.ChannelType), nil
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)

	key := strings.TrimSpace(info.ApiKey)
	if !strings.HasPrefix(key, "{") {
		return errors.New("codex channel: key must be a JSON object")
	}

	oauthKey, err := ParseOAuthKey(key)
	if err != nil {
		return err
	}

	accessToken := strings.TrimSpace(oauthKey.AccessToken)
	accountID := strings.TrimSpace(oauthKey.AccountID)

	if accessToken == "" {
		return errors.New("codex channel: access_token is required")
	}
	if accountID == "" {
		return errors.New("codex channel: account_id is required")
	}

	req.Set("Authorization", "Bearer "+accessToken)
	req.Set("chatgpt-account-id", accountID)

	if req.Get("OpenAI-Beta") == "" {
		req.Set("OpenAI-Beta", "responses=experimental")
	}
	if req.Get("originator") == "" {
		req.Set("originator", "codex_cli_rs")
	}

	// chatgpt.com/backend-api/codex/responses is strict about Content-Type.
	// Clients may omit it or include parameters like `application/json; charset=utf-8`,
	// which can be rejected by the upstream. Force the exact media type.
	req.Set("Content-Type", "application/json")
	if info.IsStream {
		req.Set("Accept", "text/event-stream")
	} else if req.Get("Accept") == "" {
		req.Set("Accept", "application/json")
	}

	return nil
}
