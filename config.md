# YAML Configuration Guide

AIProxy now supports YAML configuration files for managing channels, model configurations, and system options.

## Configuration Priority

The configuration system follows this priority order (highest to lowest):

1. **Environment Variables** (highest priority)
2. **YAML Configuration File** (medium priority)
3. **Database** (lowest priority)

This means:
- Values set via environment variables will always take precedence
- YAML configuration will override database values
- Database values are used as defaults when no other configuration is provided

## Configuration File Location

By default, AIProxy looks for `config.yaml` in the current working directory.

You can specify a custom location using the `CONFIG_FILE_PATH` environment variable:

```bash
export CONFIG_FILE_PATH=/path/to/your/config.yaml
```

## Configuration File Structure

The YAML configuration file has three main sections. The channel and modelconfig structures directly correspond to the database model types, making it easy to understand and maintain.

### 1. Channels Configuration

Define your API provider channels:

```yaml
channels:
  - name: "openai-primary"
    type_name: "openai"  # Human-readable type name (recommended)
    # OR use numeric type:
    # type: 1  # OpenAI channel type
    key: "sk-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
    base_url: "https://api.openai.com"
    models:
      - "gpt-4"
      - "gpt-3.5-turbo"
    model_mapping:
      "gpt-4": "gpt-4-0613"
    status: 1  # 1=Enabled, 2=Disabled
    priority: 0
    balance: 100.0
    balance_threshold: 10.0
    enabled_auto_balance_check: true
    sets:
      - "default"
```

#### Chat Completions Upstream Protocol

OpenAI and Azure channels support `configs.chat_upstream_protocol` for incoming
`POST /v1/chat/completions` requests:

| Value | Behavior |
| --- | --- |
| `auto` (default, also used when omitted or empty) | Keep existing model-type and model-name detection. |
| `responses` | Convert every Chat Completions request on this channel to the upstream Responses API. |
| `chat_completions` | Use the upstream Chat Completions API, overriding model-type and model-name detection. |

For example, two OpenAI channels can serve the same public model differently:

```json
[
  {
    "name": "channel-a",
    "type": 1,
    "models": ["gpt-5"],
    "configs": { "chat_upstream_protocol": "responses" }
  },
  {
    "name": "channel-b",
    "type": 1,
    "models": ["gpt-5"],
    "configs": { "chat_upstream_protocol": "chat_completions" }
  }
]
```

Add the appropriate `base_url` and `key` to each channel. Explicit channel settings
have priority over both the model configuration and the built-in model-name list,
including names produced by `model_mapping`. The choice is evaluated again for the
selected channel when a request retries on another channel.

The Responses path converts request bodies and both JSON and SSE responses, so
callers continue to receive Chat Completions responses. Existing conversion limits
still apply: `n > 1` is rejected and `store` is forced to `false`. The selected
upstream must support the chosen API; this setting does not probe or negotiate
upstream capabilities.

The option applies to every model on the channel. It does not change native
`/v1/responses`, legacy `/v1/completions`, or other incoming endpoints. Other vendor
adaptors may implement their own conversion paths; use an OpenAI channel for a
custom OpenAI-compatible upstream that needs this option.

#### Channel Type Names

You can use either `type_name` (human-readable string) or `type` (numeric code). Using `type_name` is recommended for better readability:

**Supported Type Names:**
- `openai`: OpenAI API
- `azure` / `azure2`: Azure OpenAI
- `anthropic` / `claude`: Anthropic Claude
- `gemini` / `google gemini`: Google Gemini
- `gemini-openai` / `google gemini (openai)`: Google Gemini via OpenAI API
- `zhipu`: Zhipu AI
- `ali` / `aliyun`: Alibaba Cloud
- `baidu`: Baidu Wenxin
- `baiduv2` / `baidu v2`: Baidu Wenxin v2
- `xunfei`: iFlytek Spark
- `tencent`: Tencent Hunyuan
- `moonshot`: Moonshot AI
- `deepseek`: DeepSeek
- `aws`: AWS Bedrock
- `vertexai` / `vertex`: Google Vertex AI
- `xai`: xAI Grok
- `groq`: Groq
- `mistral`: Mistral AI
- `cohere`: Cohere
- `fake`: Local fake adaptor for protocol simulation and integration testing
- `openrouter`: OpenRouter
- And many more... (see `core/model/yaml_integration.go` for the complete list)

**Numeric Channel Types:**
- `1`: OpenAI
- `3`: Azure
- `14`: Anthropic/Claude
- `24`: Google Gemini
- `53`: Fake adaptor
- See `core/model/chtype.go` for complete list

### Fake Adaptor Example

The `fake` channel type is intended for local protocol verification, end-to-end integration tests, demos, and front-end development without calling any upstream provider. It synthesizes responses for:

- OpenAI `chat/completions`
- OpenAI `completions`
- OpenAI `responses` and related sub-APIs
- Anthropic native `/messages`
- Gemini native `/models/*:generateContent`
- `embeddings`
- `images/generations`
- `rerank`

Example YAML:

```yaml
channels:
  - name: "fake-debug"
    type_name: "fake"
    key: "fake-key"
    models:
      - "fake-chat"
      - "fake-response"
      - "fake-gemini"
      - "fake-anthropic"
      - "fake-embedding"
      - "fake-image"
      - "fake-rerank"
    configs:
      static_text: "Fake adaptor says hello."
      response_prefix: "[debug] "
      response_suffix: " <eom>"
      reasoning_text: "Synthesized locally."
      stream_chunks: 4
      usage:
        input_tokens: 32
        output_tokens: 16
        cached_tokens: 4
        reasoning_tokens: 3
      embedding:
        dimensions: 12
      image:
        url: "https://fake.local/assets/fake-image.png"
        b64_json: "ZmFrZS1pbWFnZQ=="
      rerank:
        base_score: 0.98
        step: 0.07
      response:
        store: true
        status: "completed"
      anthropic:
        stop_reason: "end_turn"
      gemini:
        finish_reason: "STOP"
      metadata:
        environment: "local"
      openapi:
        spec_version: "3.1.0"
        info:
          title: "Fake Adaptor Template"
          version: "1.0.0"
```

#### Fake Adaptor Config Keys

- `static_text`: Main synthesized output text for chat/completion/responses/anthropic/gemini.
- `response_prefix` / `response_suffix`: Wrap synthesized text.
- `reasoning_text`: Summary inserted into Responses API reasoning output.
- `delay_ms`: Artificial latency in milliseconds.
- `stream_chunks` / `stream_chunk_size`: Control streaming segmentation.
- `usage.*`: Override input, output, cached, reasoning, and image token counts.
- `embedding.dimensions`: Output vector dimensions.
- `image.url` / `image.b64_json`: Fake image payload.
- `rerank.base_score` / `rerank.step`: Fake rerank score template.
- `response.store`: Whether fake Responses API objects should be pinned into the internal store for subsequent `GET /responses/{id}` style calls.
- `metadata`: Arbitrary metadata copied into fake Responses API objects.
- `openapi.*`: OpenAPI-style templating section for documenting or versioning fake channel config payloads.

### 2. Model Configurations

Define model-specific settings:

```yaml
modelconfigs:
  - model: "gpt-4"
    owner: "openai"
    type_name: "chat"  # Human-readable type name (recommended)
    # OR use numeric type:
    # type: 1  # ChatCompletions
    rpm: 3500  # Requests per minute
    tpm: 80000  # Tokens per minute
    retry_times: 3
    timeout_config:
      request_timeout: 300
      stream_request_timeout: 600
    warn_error_rate: 0.5
    max_error_rate: 0.8
    price:
      input_price: 0.03  # Price per 1000 input tokens
      output_price: 0.06  # Price per 1000 output tokens
    config:
      max_context_tokens: 8192
      max_output_tokens: 4096
      vision: false
      tool_choice: true

  - model: "text-embedding-3-small"
    owner: "openai"
    type_name: "embedding"  # Embedding model
    rpm: 3000
    tpm: 1000000
    price:
      input_price: 0.00002
      output_price: 0
```

#### Model Type Names

You can use either `type_name` (human-readable string) or `type` (numeric code). Using `type_name` is recommended for better readability:

**Supported Type Names:**
- `chat` / `chatcompletions`: Chat completion models
- `completion` / `completions`: Text completion models
- `embedding` / `embeddings`: Embedding models
- `moderation` / `moderations`: Moderation models
- `image` / `imagegenerations`: Image generation models
- `imageedit` / `imageedits`: Image editing models
- `audio` / `speech` / `audiospeech`: Text-to-speech models
- `transcription` / `audiotranscription`: Audio transcription models
- `translation` / `audiotranslation`: Audio translation models
- `rerank`: Reranking models
- `pdf` / `parsepdf`: PDF parsing models
- `anthropic`: Anthropic-specific models
- And more... (see `core/model/yaml_integration.go` for the complete list)

**Numeric Model Types:**
- `1`: ChatCompletions
- `2`: Completions
- `3`: Embeddings
- `4`: Moderations
- `5`: ImagesGenerations
- See `core/relay/mode/define.go` for complete list

#### Model Config Keys

Common configuration keys:
- `max_context_tokens`: Maximum context window size
- `max_output_tokens`: Maximum output tokens
- `vision`: Whether the model supports vision/image inputs
- `tool_choice`: Whether the model supports function calling

### 3. System Options

Configure system-wide options:

```yaml
options:
  # Log retention (in hours)
  LogStorageHours: "168"  # 7 days
  RetryLogStorageHours: "72"  # 3 days
  LogDetailStorageHours: "24"  # 1 day
  GroupChannelLogStorageHours: "0"  # 0 = inherit LogStorageHours, -1 = disable
  GroupChannelLogDetailStorageHours: "0"  # 0 = inherit LogDetailStorageHours, -1 = disable

  # Log settings
  SaveAllLogDetail: "false"
  LogDetailRequestBodyMaxSize: "10000"
  LogDetailResponseBodyMaxSize: "10000"

  # IP groups check: an IP is reported once it uses the threshold number of
  # groups in an hour, and banned once it uses the ban threshold number
  IPGroupsThreshold: "100"
  IPGroupsBanThreshold: "200"
  # What a ban disables: group (default) the groups the IP uses,
  # token the API tokens of these groups
  IPGroupsBanMode: "group"
  # IP addresses and CIDR ranges the check leaves alone: no report and no
  # ban. For customers who share one address.
  IPGroupsWhitelist: '["203.0.113.7", "198.51.100.0/24"]'
  # IP addresses and CIDR ranges every model API route answers with 403
  IPBlacklist: '["192.0.2.7", "192.0.2.0/24"]'

  # Retry settings
  RetryTimes: "3"
  RetryBudget: "0"  # Seconds, maximum 180; 0 disables the time limit

  # Error rate alerts
  DefaultWarnNotifyErrorRate: "0.5"

  # Usage alerts
  UsageAlertThreshold: "100"
```

#### Available Options

- `LogStorageHours`: How long to keep logs (hours)
- `RetryLogStorageHours`: How long to keep retry logs (hours)
- `LogDetailStorageHours`: How long to keep detailed logs (hours; negative disables storing details)
- `GroupChannelLogStorageHours`: How long to keep group channel logs in hours (`0` inherits `LogStorageHours`; negative disables storing group channel logs). Overridden by `GROUP_CHANNEL_LOG_STORAGE_HOURS`
- `GroupChannelLogDetailStorageHours`: How long to keep group channel detailed logs in hours (`0` inherits `LogDetailStorageHours`; negative disables storing group channel request/response details). Overridden by `GROUP_CHANNEL_LOG_DETAIL_STORAGE_HOURS`
- `CleanLogBatchSize`: Batch size for log cleanup operations
- `IPGroupsThreshold`: Number of groups an IP uses within an hour to be reported
- `IPGroupsBanThreshold`: Number of groups an IP uses within an hour to be banned, when it is at least `IPGroupsThreshold`. A ban also blocks the IP for 48 hours
- `IPGroupsBanMode`: What a ban disables: `group` (default) disables the groups the IP uses, `token` disables the API tokens of these groups and leaves the groups enabled
- `IPGroupsWhitelist`: JSON list of IP addresses and CIDR ranges the IP groups check leaves alone: no report and no ban. The `IP_GROUPS_WHITELIST` environment variable overrides it
- `IPBlacklist`: JSON list of IP addresses and CIDR ranges that every model API route (`/v1`, `/v1beta`, `/api/v1`, `/api/v3`) answers with 403. The `IP_BLACKLIST` environment variable overrides it
- `SaveAllLogDetail`: Whether to save all request/response details
- `LogDetailRequestBodyMaxSize`: Max size of request body to log
- `LogDetailResponseBodyMaxSize`: Max size of response body to log
- `DisableServe`: Disable API serving (for maintenance)
- `RetryTimes`: Number of retry attempts
- `RetryBudget`: Time budget in seconds, from 0 to 180; 0 disables the time limit. The `RETRY_BUDGET` environment variable overrides this global default and is capped at 180 seconds.
- `DefaultChannelModels`: Default models for new channels (JSON array)
- `GroupMaxTokenNum`: Max tokens per group
- `DefaultWarnNotifyErrorRate`: Default error rate warning threshold
- `UsageAlertThreshold`: Usage alert threshold
- `FuzzyTokenThreshold`: Fuzzy token matching threshold

### Retry Limits

The budget starts with the first upstream attempt and includes upstream calls and retry backoff. After it expires, no further retry starts. An in-flight call keeps its existing request or stream timeout.

Models can set `retry_budget` to override the global budget, set it to `0` to disable the budget, or omit it to inherit. Group model configs use `override_retry_budget` and `retry_budget` to override the model value, including zero. Retry counts continue to use `retry_times` and `override_retry_times`.

| Effective configuration | Behavior |
| --- | --- |
| Count only | Stop after the configured number of retries |
| Budget only | Retry until the budget expires, with no count limit |
| Count and budget | Stop when either limit is reached |
| Neither | No retries |

A model that explicitly sets a positive budget and has no positive retry count uses only that budget, without inheriting the global count. With no local budget, global count and budget defaults apply together. A group can clear an inherited model count with `override_retry_times: true` and `retry_times: 0`; when a budget is active, this enables retries for the remaining budget. Without a budget, a zero model count retains the existing global count fallback. Permission failures exclude the channel but do not increase the retry limit. A retry count excludes the initial attempt.

## Example: Complete Configuration

See `config.example.yaml` for a complete example configuration file.

## Usage

1. Create a `config.yaml` file in your project root or specify a custom location via `CONFIG_FILE_PATH`

2. Start AIProxy as usual:
   ```bash
   ./aiproxy
   ```

3. The configuration will be loaded in this order:
   - Database values (if any)
   - YAML configuration (overrides database)
   - Environment variables (overrides everything)

## Updating Configuration at Runtime

Changes to the YAML configuration file require restarting the application to take effect.

However, you can still use the web UI or API to modify configurations at runtime, which will be stored in the database.

## Migration from Database-only Configuration

You can extract your current database configuration and convert it to YAML format:

1. Export your channels via the web UI
2. Export your model configs via the web UI
3. Convert to YAML format following the structure in `config.example.yaml`

## Notes

- All values in the `options` section must be strings (they will be parsed according to their type)
- Channel and model config IDs are optional in YAML - if omitted, the system will auto-generate them
- When both YAML and database contain the same configuration, YAML takes precedence
- New configurations from YAML that don't exist in the database will be automatically added

## Troubleshooting

### Configuration not loading

- Check the log output on startup - it will show how many channels/models were loaded from YAML
- Verify the YAML syntax is correct (use a YAML validator)
- Ensure the file path is correct (check `CONFIG_FILE_PATH` environment variable)

### Environment variables not overriding YAML

Environment variables override YAML values through the `config.SetXxx()` functions which check for environment variables on every call. Make sure you're using the correct environment variable names (see `core/common/config/env.go` for the list).

### Values reverting to database values

If you modify configuration through the web UI or API, those changes will be written to the database. On next restart, YAML will override those database values again. Use YAML for persistent configuration and the web UI for temporary changes.
