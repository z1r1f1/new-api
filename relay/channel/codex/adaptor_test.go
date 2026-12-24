package codex

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetRequestURLAlphaSearch(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeCodex,
			ChannelBaseUrl: "https://chatgpt.com",
		},
		RelayMode: relayconstant.RelayModeAlphaSearch,
	}

	url, err := adaptor.GetRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://chatgpt.com/backend-api/codex/alpha/search", url)
}

// The Codex backend rejects these fields, so the adaptor clears them rather
// than forwarding what the client sent.
func TestConvertOpenAIResponsesRequestDropsPenalties(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeCodex},
		RelayMode:   relayconstant.RelayModeResponses,
	}

	converted, err := adaptor.ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{
		Model:            "gpt-5-codex",
		Input:            json.RawMessage(`"hello"`),
		MaxOutputTokens:  lo.ToPtr(uint(128)),
		Temperature:      lo.ToPtr(1.0),
		FrequencyPenalty: json.RawMessage(`1.5`),
		PresencePenalty:  json.RawMessage(`1.5`),
	})
	require.NoError(t, err)

	request, ok := converted.(dto.OpenAIResponsesRequest)
	require.True(t, ok)
	assert.Nil(t, request.MaxOutputTokens)
	assert.Nil(t, request.Temperature)
	assert.Nil(t, request.FrequencyPenalty)
	assert.Nil(t, request.PresencePenalty)
}

func TestConvertOpenAIResponsesRequestSanitizesForeignInputItemIDs(t *testing.T) {
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeCodex},
		RelayMode:   relayconstant.RelayModeResponses,
	}

	t.Run("drops synthetic reasoning items and strips foreign ids", func(t *testing.T) {
		input := json.RawMessage(`[
			{"type":"reasoning","id":"rs_cpa_chat_e4bf193858e9b1eabac30d7f8f04df79","summary":[{"type":"summary_text","text":"synthetic"}]},
			{"type":"function_call","id":"chatcmpl-abc_call_0","call_id":"call_1","name":"lookup","arguments":"{\"z\":9007199254740993,\"a\":false}"},
			{"type":"function_call_output","call_id":"call_1","output":"ok"},
			{"type":"message","role":"assistant","id":"msg_cpa_chat_0123456789abcdef","content":[{"type":"output_text","text":"kept"}]},
			{"type":"reasoning","id":"rs_0f5c0a168a04ba1c016aace730afb487d1a9fcfd4a5ef8d3c6","summary":[],"encrypted_content":"opaque"},
			{"type":"item_reference","id":"rs_cpa_chat_deadbeef"}
		]`)

		converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{
			Model: "gpt-6.3-astra",
			Input: input,
		})
		require.NoError(t, err)

		request, ok := converted.(dto.OpenAIResponsesRequest)
		require.True(t, ok)
		want := `[{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{\"z\":9007199254740993,\"a\":false}"},{"type":"function_call_output","call_id":"call_1","output":"ok"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"kept"}]},{"type":"reasoning","id":"rs_0f5c0a168a04ba1c016aace730afb487d1a9fcfd4a5ef8d3c6","summary":[],"encrypted_content":"opaque"}]`
		assert.Equal(t, want, string(request.Input))
		assert.Equal(t, "false", string(request.Store))
	})

	t.Run("preserves codex input byte for byte", func(t *testing.T) {
		input := json.RawMessage(`[
  {"type":"reasoning","id":"rs_0204d210c11b4af9016ab3b4efa23087d1baf339d38f_826e52d1ac888001","summary":[],"encrypted_content":"x"},
  {"type":"message","id":"msg_01a0f5fa-93ee-7141-9999-ce5e6fba3703","role":"user","content":"9007199254740993","z_first":0,"a_second":false},
  {"type":"reasoning","id":null,"summary":[]}
]`)

		converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{
			Model: "gpt-6.3-astra",
			Input: input,
		})
		require.NoError(t, err)

		request, ok := converted.(dto.OpenAIResponsesRequest)
		require.True(t, ok)
		assert.Equal(t, string(input), string(request.Input))
	})

	t.Run("sanitizes compact requests", func(t *testing.T) {
		compactInfo := &relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeCodex},
			RelayMode:   relayconstant.RelayModeResponsesCompact,
		}
		input := json.RawMessage(`[{"type":"reasoning","id":"rs_cpa_chat_e4bf193858e9b1eabac30d7f8f04df79","summary":[]},{"role":"user","content":"hello"}]`)

		converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(nil, compactInfo, dto.OpenAIResponsesRequest{
			Model: "gpt-6.3-astra",
			Input: input,
		})
		require.NoError(t, err)

		request, ok := converted.(dto.OpenAIResponsesRequest)
		require.True(t, ok)
		assert.Equal(t, `[{"role":"user","content":"hello"}]`, string(request.Input))
	})

	t.Run("leaves non-list input unchanged", func(t *testing.T) {
		input := json.RawMessage(`"hello"`)
		converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{
			Model: "gpt-6.3-astra",
			Input: input,
		})
		require.NoError(t, err)

		request, ok := converted.(dto.OpenAIResponsesRequest)
		require.True(t, ok)
		assert.Equal(t, string(input), string(request.Input))
	})
}
