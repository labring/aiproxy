package openai

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	"github.com/labring/aiproxy/core/relay/utils"
	"github.com/sirupsen/logrus"
)

// MetaUseResponseServiceTier opts native Chat and Responses into billing by
// the tier actually served. An omitted tier leaves the request fallback intact.
const MetaUseResponseServiceTier = "openai_use_response_service_tier"

// metaOpenAIResponsesImageGeneration marks a request that may stream the
// images of the image generation tool of the Responses API: its events carry
// whole images as base64, so its scanner gets the buffers of a multimodal
// stream. The flag is stored by the conversion of the request.
const metaOpenAIResponsesImageGeneration = "openai_responses_image_generation"

// responsesImageGenerationTool is the type of the image generation tool of
// the Responses API.
const responsesImageGenerationTool = "image_generation"

// storeImageGenerationFlag stores metaOpenAIResponsesImageGeneration when a
// request mentions the image generation tool. The body is scanned as bytes:
// the tool carries its type as a string, so a miss names the type, and a
// hit on a name that merely mentions the tool only widens the buffers of
// the scanner. Parsing the tools of the request would load the nodes of
// every tool, whose schemas can be large.
func storeImageGenerationFlag(m *meta.Meta, req *http.Request) {
	body, err := common.GetRequestBodyReusable(req)
	if err != nil {
		return
	}

	if bytes.Contains(body, conv.StringToBytes(responsesImageGenerationTool)) {
		m.Set(metaOpenAIResponsesImageGeneration, true)
	}
}

// ConvertResponseRequest converts a response creation request
func ConvertResponseRequest(
	meta *meta.Meta,
	req *http.Request,
	callback ...func(node *ast.Node) (bool, error),
) (adaptor.ConvertResult, error) {
	storeImageGenerationFlag(meta, req)

	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	// The body leaves as it came in unless something rewrote the node: a
	// callback may touch anything, the normalization of the system roles
	// reports what it touched, and the model is rewritten only when it
	// differs. The marshal of a large request costs its size, so a request
	// that needs none of the changes skips it.
	changed := false

	for _, callback := range callback {
		if callback == nil {
			continue
		}

		callbackChanged, err := callback(&node)
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		changed = changed || callbackChanged
	}

	normalized, err := normalizeResponsesInputSystemRole(&node)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	changed = changed || normalized

	// Set the model
	if !hasModel(&node, meta.ActualModel) {
		if _, err := node.Set("model", ast.NewString(meta.ActualModel)); err != nil {
			return adaptor.ConvertResult{}, err
		}

		changed = true
	}

	if !changed {
		body, err := common.GetRequestBodyReusable(req)
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		return adaptor.ConvertResult{
			Header: http.Header{
				"Content-Type":   {"application/json"},
				"Content-Length": {strconv.Itoa(len(body))},
			},
			Body: bytes.NewReader(body),
		}, nil
	}

	jsonData, err := node.MarshalJSON()
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type":   {"application/json"},
			"Content-Length": {strconv.Itoa(len(jsonData))},
		},
		Body: bytes.NewReader(jsonData),
	}, nil
}

// ConvertResponseCompactRequest preserves compact input items, including opaque
// encrypted compaction items, while applying the channel's model mapping.
func ConvertResponseCompactRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	if !hasModel(&node, meta.ActualModel) {
		if _, err := node.Set("model", ast.NewString(meta.ActualModel)); err != nil {
			return adaptor.ConvertResult{}, err
		}

		jsonData, err := node.MarshalJSON()
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		return adaptor.ConvertResult{
			Header: http.Header{
				"Content-Type":   {"application/json"},
				"Content-Length": {strconv.Itoa(len(jsonData))},
			},
			Body: bytes.NewReader(jsonData),
		}, nil
	}

	body, err := common.GetRequestBodyReusable(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type":   {"application/json"},
			"Content-Length": {strconv.Itoa(len(body))},
		},
		Body: bytes.NewReader(body),
	}, nil
}

// ConvertAlphaSearchRequest preserves the private Alpha Search protocol while
// applying the configured upstream model mapping.
func ConvertAlphaSearchRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	if hasModel(&node, meta.ActualModel) {
		body, err := common.GetRequestBodyReusable(req)
		if err != nil {
			return adaptor.ConvertResult{}, err
		}

		return adaptor.ConvertResult{
			Header: http.Header{
				"Content-Type":   {"application/json"},
				"Content-Length": {strconv.Itoa(len(body))},
			},
			Body: bytes.NewReader(body),
		}, nil
	}

	if _, err = node.Set("model", ast.NewString(meta.ActualModel)); err != nil {
		return adaptor.ConvertResult{}, err
	}

	jsonData, err := node.MarshalJSON()
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type":   {"application/json"},
			"Content-Length": {strconv.Itoa(len(jsonData))},
		},
		Body: bytes.NewReader(jsonData),
	}, nil
}

// AlphaSearchHandler transparently forwards the private Alpha Search response.
// The result schema evolves independently from the public OpenAI API.
func AlphaSearchHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if !adaptor.IsSuccessfulResponseStatus(mode.AlphaSearch, resp.StatusCode) {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	responseBody, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"read_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	if meta.OriginModel != "" && meta.OriginModel != meta.ActualModel {
		// A response that already names the requested model passes through,
		// and the member is located in the cached bytes before the body is
		// parsed for editing.
		rewrite := true

		if modelNode, modelErr := common.GetJSONNodeNoCopy(responseBody, "model"); modelErr == nil {
			if current, currentErr := modelNode.String(); currentErr == nil &&
				current == meta.OriginModel {
				rewrite = false
			}
		}

		if rewrite {
			node, err := common.GetJSONNodeNoCopy(responseBody)
			if err != nil {
				return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
					err,
					"unmarshal_response_body_failed",
					http.StatusInternalServerError,
				)
			}

			responseBody, err = rewriteTopLevelModelNode(responseBody, &node, meta.OriginModel)
			if err != nil {
				return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
					err,
					"set_model_failed",
					http.StatusInternalServerError,
				)
			}
		}
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/json"
	}

	c.Writer.Header().Set("Content-Type", contentType)
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(responseBody)))
	_, _ = c.Writer.Write(responseBody)

	return adaptor.DoResponseResult{}, nil
}

// CompactResponseHandler forwards the standalone compact response as raw JSON.
// The output contains opaque encrypted items and must remain canonical.
func CompactResponseHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if !adaptor.IsSuccessfulResponseStatus(mode.ResponsesCompact, resp.StatusCode) {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	responseBody, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"read_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	var response struct {
		ID    string                   `json:"id"`
		Usage relaymodel.ResponseUsage `json:"usage"`
	}
	if err := sonic.UnmarshalString(conv.BytesToString(responseBody), &response); err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/json"
	}

	c.Writer.Header().Set("Content-Type", contentType)
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(responseBody)))
	_, _ = c.Writer.Write(responseBody)

	return adaptor.DoResponseResult{
		Usage:      response.Usage.ToModelUsage(),
		UpstreamID: response.ID,
	}, nil
}

func normalizeResponsesInputSystemRole(node *ast.Node) (bool, error) {
	inputNode := node.Get("input")
	if !inputNode.Exists() || inputNode.TypeSafe() != ast.V_ARRAY {
		return false, nil
	}

	inputItems, err := inputNode.ArrayUseNode()
	if err != nil {
		return false, err
	}

	changed := false

	for index, inputItem := range inputItems {
		if inputItem.TypeSafe() != ast.V_OBJECT {
			continue
		}

		roleNode := inputItem.Get("role")
		if !roleNode.Exists() || roleNode.TypeSafe() != ast.V_STRING {
			continue
		}

		role, err := roleNode.String()
		if err != nil {
			return false, err
		}

		if role != relaymodel.RoleSystem {
			continue
		}

		_, err = inputItem.Set("role", ast.NewString(relaymodel.RoleDeveloper))
		if err != nil {
			return false, err
		}

		_, err = inputNode.SetByIndex(index, inputItem)
		if err != nil {
			return false, err
		}

		changed = true
	}

	return changed, nil
}

// ResponseHandler handles non-streaming response
func ResponseHandler(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if !adaptor.IsSuccessfulResponseStatus(mode.Responses, resp.StatusCode) {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	responseBody, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"read_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	// Parse the response
	var response relaymodel.Response

	err = sonic.UnmarshalString(conv.BytesToString(responseBody), &response)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	// Some channels report a failure with HTTP 200, as an error body in the
	// place of the response.
	if response.ID == "" {
		if upstreamErr := upstreamErrorFromBytes(responseBody); upstreamErr != nil {
			return adaptor.DoResponseResult{}, upstreamErr
		}
	}

	// Store the response ID if needed for later retrieval
	if response.Store && response.ID != "" {
		err = store.SaveStore(adaptor.StoreCache{
			ID:        model.ResponseStoreID(response.ID),
			GroupID:   meta.Group.ID,
			TokenID:   meta.Token.ID,
			ChannelID: meta.Channel.ID,
			Model:     meta.OriginModel,
			ExpiresAt: time.Now().Add(time.Hour * 24 * 7), // Store for 7 days
		}, meta.Channel.Scope)
		if err != nil {
			log := common.GetLogger(c)
			log.Errorf("save response store failed: %v", err)
		}
	}

	responseBody, err = rewriteTopLevelModel(responseBody, responseModelName(meta))
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"rewrite_response_model_failed",
			http.StatusInternalServerError,
		)
	}

	// Write response
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(responseBody)))
	_, _ = c.Writer.Write(responseBody)

	// Calculate usage
	usage := response.ToModelUsage()

	var usageContext model.UsageContext
	updateResponseTier(meta, &usageContext, &response)

	return adaptor.DoResponseResult{
		Usage:        usage,
		UsageContext: usageContext,
		UpstreamID:   response.ID,
		AsyncUsage:   responseNeedsAsyncUsage(&response),
	}, nil
}

// The usage event may omit the tier already reported by response.created.
func updateResponseTier(mt *meta.Meta, usage *model.UsageContext, response *relaymodel.Response) {
	if tier := response.ServiceTier; tier != nil && *tier != "" &&
		mt.GetBool(MetaUseResponseServiceTier) {
		usage.ServiceTier = *tier
	}
}

// ResponseStreamHandler handles streaming response
func ResponseStreamHandler(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	return responseStreamHandler(
		meta,
		store,
		c,
		resp,
		defaultConfig().responsesFirstEventTimeout(),
	)
}

func responseStreamHandler(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
	firstEventTimeout time.Duration,
) (adaptor.DoResponseResult, adaptor.Error) {
	if !adaptor.IsSuccessfulResponseStatus(mode.Responses, resp.StatusCode) {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	log := common.GetLogger(c)

	done := make(chan struct{})
	defer close(done)

	events := scanResponseStreamEvents(resp.Body, done, meta)

	errorState := newResponsesStreamErrorState(meta, OpenAIError)

	var (
		pendingEvents [][]byte
		wroteStream   bool
		failed        bool
		sequenceNum   int
		bufferTimer   *time.Timer
	)
	defer func() {
		stopResponseStreamBufferTimer(bufferTimer)
	}()

readLoop:
	for {
		var item responseStreamEventItem

		if bufferTimer == nil {
			next, ok := <-events
			if !ok {
				break
			}

			item = next
		} else {
			select {
			case next, ok := <-events:
				if !ok {
					break readLoop
				}

				item = next
			case <-bufferTimer.C:
				bufferTimer = nil

				flushDelayedResponseStreamEvents(c, &pendingEvents, &wroteStream)
				continue
			}
		}

		if item.scanErr != nil {
			log.Error("error reading response stream: " + item.scanErr.Error())

			// before any output, return the error so the relay can retry
			if !wroteStream {
				return errorState.result(), streamReadError(meta, item.scanErr)
			}

			// The upstream failed mid-stream: pass the error on instead of
			// ending the stream as a success. A response that already ended
			// is complete.
			if !errorState.responseEnded {
				_ = render.ResponsesObjectData(
					c,
					responseStreamReadErrorEvent(item.scanErr, sequenceNum),
				)
			}

			failed = true

			break
		}

		if responseStreamEventLeftOut(item, log) {
			continue
		}

		event := item.event
		data := item.data
		data = rewriteResponseStreamEventModel(data, &event, responseModelName(meta), log)

		if err := errorState.errorBeforeEvent(&event); err != nil {
			return errorState.result(), err
		}

		// Store response ID if this is the first event with a response
		if event.Response != nil && errorState.responseID == "" {
			errorState.responseID = event.Response.ID
			if event.Response.Store && errorState.responseID != "" {
				saveErr := store.SaveStore(adaptor.StoreCache{
					ID:        model.ResponseStoreID(errorState.responseID),
					GroupID:   meta.Group.ID,
					TokenID:   meta.Token.ID,
					ChannelID: meta.Channel.ID,
					Model:     meta.OriginModel,
					ExpiresAt: time.Now().Add(time.Hour * 24 * 7),
				}, meta.Channel.Scope)
				if saveErr != nil {
					log.Errorf("save response store failed: %v", saveErr)
				}
			}
		}

		// Update usage if available
		errorState.update(&event)

		if event.Type == relaymodel.EventResponseFailed || event.Type == relaymodel.EventError {
			if wroteStream {
				failed = true

				log.Error(
					"response stream failed after data was sent: " + responseStreamErrorMessage(
						&event,
					),
				)
			} else {
				err, handled := errorState.handleFailure(&event)
				if handled && err == nil {
					continue
				}

				if handled {
					return errorState.result(), err
				}
			}
		}

		if responseStreamEventCanDelay(event.Type) && !wroteStream {
			pendingEvents = append(pendingEvents, append([]byte(nil), data...))

			if bufferTimer == nil {
				bufferTimer = time.NewTimer(firstEventTimeout)
			}

			continue
		}

		stopResponseStreamBufferTimer(bufferTimer)
		bufferTimer = nil

		flushDelayedResponseStreamEvents(c, &pendingEvents, &wroteStream)

		// Forward the event
		render.ResponsesData(c, data)

		wroteStream = true
		sequenceNum = event.SequenceNumber
	}

	if errorState.pendingFailure != nil && !wroteStream {
		return errorState.result(), errorState.error(errorState.pendingFailure)
	}

	flushDelayedResponseStreamEvents(c, &pendingEvents, &wroteStream)

	// A stream without a single event is not an answer: report it as a failure
	// instead of ending an empty stream as a success.
	if !wroteStream {
		return errorState.result(), relaymodel.EmptyStreamError(meta.Mode)
	}

	logResponseStreamCut(log, errorState.responseEnded, failed)

	return errorState.result(), nil
}

// logResponseStreamCut logs a stream the upstream closed before the event that
// ends the response, as long as the upstream did not report a failure of its
// own. Nothing is sent to the client: the stream is the one of the upstream,
// so it ends the way the upstream ended it.
func logResponseStreamCut(log *logrus.Entry, responseEnded, failed bool) {
	if !responseEnded && !failed {
		log.Error("response stream ended before completion")
	}
}

// responseStreamErrorEvent is the error event of a Responses API stream. Unlike
// the other events, it carries the error at the top level.
type responseStreamErrorEvent struct {
	Type           string `json:"type"`
	Code           string `json:"code"`
	Message        string `json:"message"`
	Param          any    `json:"param"`
	SequenceNumber int    `json:"sequence_number"`
}

// responseStreamReadErrorEvent ends a Responses API stream that failed to read
// with the error event of the API.
func responseStreamReadErrorEvent(err error, sequenceNumber int) *responseStreamErrorEvent {
	return &responseStreamErrorEvent{
		Type:           relaymodel.EventError,
		Code:           relaymodel.ErrorCodeBadResponse,
		Message:        err.Error(),
		SequenceNumber: sequenceNumber + 1,
	}
}

type responseStreamEventItem struct {
	data     []byte
	event    relaymodel.ResponseStreamEvent
	parseErr error
	scanErr  error
}

// responseStreamEventLeftOut reports an event of a Responses API stream that
// cannot be forwarded: one that failed to parse, or one without a type.
// An event without a type has no meaning for a client, and writing it as it is
// would fail and end the stream.
func responseStreamEventLeftOut(item responseStreamEventItem, log *logrus.Entry) bool {
	switch {
	case item.parseErr != nil:
		log.Error("error unmarshalling response stream: " + item.parseErr.Error())
	case item.event.Type == "":
		log.Error("response stream event without a type is left out")
	default:
		return false
	}

	return true
}

func scanResponseStreamEvents(
	body io.Reader,
	done <-chan struct{},
	m *meta.Meta,
) <-chan responseStreamEventItem {
	events := make(chan responseStreamEventItem, 16)

	go func() {
		defer close(events)

		// A stream that generates images carries them as base64 in whole
		// events of its own, whatever the name of the model is.
		var scanner *bufio.Scanner
		if m.GetBool(metaOpenAIResponsesImageGeneration) {
			scanner = utils.NewMultimodalStreamScanner(body)
		} else {
			scanner = utils.NewStreamScanner(body, m.OriginModel, m.ActualModel)
		}

		for scanner.Scan() {
			data := scanner.Bytes()
			if !render.IsValidSSEData(data) {
				continue
			}

			data = append([]byte(nil), render.ExtractSSEData(data)...)

			var event relaymodel.ResponseStreamEvent

			// The extracted data is a copy of its own, so the decoded event
			// can refer to it without the copy sonic.Unmarshal would make,
			// however long the event waits in the channel.
			parseErr := sonic.UnmarshalString(conv.BytesToString(data), &event)

			item := responseStreamEventItem{
				data:     data,
				event:    event,
				parseErr: parseErr,
			}

			select {
			case events <- item:
			case <-done:
				return
			}
		}

		if err := scanner.Err(); err != nil {
			select {
			case events <- responseStreamEventItem{scanErr: err}:
			case <-done:
			}
		}
	}()

	return events
}

func stopResponseStreamBufferTimer(timer *time.Timer) {
	if timer == nil {
		return
	}

	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
}

func flushDelayedResponseStreamEvents(
	c *gin.Context,
	pendingEvents *[][]byte,
	wroteStream *bool,
) {
	if len(*pendingEvents) == 0 {
		return
	}

	for _, pendingEvent := range *pendingEvents {
		render.ResponsesData(c, pendingEvent)
	}

	*pendingEvents = nil
	*wroteStream = true
}

func rewriteResponseStreamEventModel(
	data []byte,
	event *relaymodel.ResponseStreamEvent,
	originModel string,
	log *logrus.Entry,
) []byte {
	if originModel == "" || event == nil || event.Response == nil ||
		event.Response.Model == originModel {
		return data
	}

	rewrittenData, err := rewriteNestedModel(data, originModel, "response", "model")
	if err != nil {
		log.Error("error rewriting response stream event model: " + err.Error())
		return data
	}

	return rewrittenData
}

func writeResponseObjectWithOriginModel(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (relaymodel.Response, adaptor.Error) {
	responseBody, err := common.GetResponseBody(resp)
	if err != nil {
		return relaymodel.Response{}, relaymodel.WrapperOpenAIError(
			err,
			"read_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	var response relaymodel.Response

	err = sonic.UnmarshalString(conv.BytesToString(responseBody), &response)
	if err != nil {
		return relaymodel.Response{}, relaymodel.WrapperOpenAIError(
			err,
			"unmarshal_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	responseBody, err = rewriteTopLevelModel(responseBody, responseModelName(meta))
	if err != nil {
		return response, relaymodel.WrapperOpenAIError(
			err,
			"rewrite_response_model_failed",
			http.StatusInternalServerError,
		)
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(responseBody)))
	_, _ = c.Writer.Write(responseBody)

	return response, nil
}

func rewriteTopLevelModel(data []byte, modelName string) ([]byte, error) {
	node, err := common.GetJSONNodeNoCopy(data)
	if err != nil {
		return nil, err
	}

	return rewriteTopLevelModelNode(data, &node, modelName)
}

func rewriteNestedModel(data []byte, modelName string, path ...string) ([]byte, error) {
	if modelName == "" {
		return data, nil
	}

	node, err := common.GetJSONNodeNoCopy(data)
	if err != nil {
		return nil, err
	}

	if len(path) == 0 {
		return rewriteTopLevelModelNode(data, &node, modelName)
	}

	parent := &node
	for _, key := range path[:len(path)-1] {
		next := parent.Get(key)
		if !next.Exists() {
			return data, nil
		}

		parent = next
	}

	modelKey := path[len(path)-1]

	modelNode := parent.Get(modelKey)
	if !modelNode.Exists() {
		return data, nil
	}

	if currentModel, err := modelNode.String(); err == nil && currentModel == modelName {
		return data, nil
	}

	_, err = parent.Set(modelKey, ast.NewString(modelName))
	if err != nil {
		return nil, err
	}

	return node.MarshalJSON()
}

func rewriteTopLevelModelNode(data []byte, node *ast.Node, modelName string) ([]byte, error) {
	if modelName == "" || node == nil {
		return data, nil
	}

	modelNode := node.Get("model")
	if !modelNode.Exists() {
		return data, nil
	}

	if currentModel, err := modelNode.String(); err == nil && currentModel == modelName {
		return data, nil
	}

	// The node is read lazily, so a syntax error behind the model only shows
	// up when it is rewritten, which would crash.
	if !sonic.Valid(data) {
		return nil, common.ErrInvalidJSONBody
	}

	_, err := node.Set("model", ast.NewString(modelName))
	if err != nil {
		return nil, err
	}

	return node.MarshalJSON()
}

func responseNeedsAsyncUsage(response *relaymodel.Response) bool {
	if response == nil || response.ID == "" || response.Usage != nil {
		return false
	}

	if usage := response.ToModelUsage(); usage.TotalTokens > 0 || usage.WebSearchCount > 0 {
		return false
	}

	switch response.Status {
	case relaymodel.ResponseStatusInProgress, relaymodel.ResponseStatusQueued:
		return true
	default:
		return false
	}
}

// GetResponseHandler handles GET /v1/responses/{response_id}
func GetResponseHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	response, err := writeResponseObjectWithOriginModel(meta, c, resp)
	if err != nil {
		return adaptor.DoResponseResult{}, err
	}

	return adaptor.DoResponseResult{
		UpstreamID: response.ID,
	}, nil
}

// DeleteResponseHandler handles DELETE /v1/responses/{response_id}
func DeleteResponseHandler(
	_ *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if !adaptor.IsSuccessfulResponseStatus(mode.ResponsesDelete, resp.StatusCode) {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent {
		c.Status(http.StatusNoContent)
		c.Writer.WriteHeaderNow()

		return adaptor.DoResponseResult{}, nil
	}

	if contentType := resp.Header.Get("Content-Type"); contentType != "" {
		c.Writer.Header().Set("Content-Type", contentType)
	}

	if contentLength := resp.Header.Get("Content-Length"); contentLength != "" {
		c.Writer.Header().Set("Content-Length", contentLength)
	}

	c.Status(resp.StatusCode)
	_, _ = io.Copy(c.Writer, resp.Body)

	return adaptor.DoResponseResult{}, nil
}

// CancelResponseHandler handles POST /v1/responses/{response_id}/cancel
func CancelResponseHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	response, err := writeResponseObjectWithOriginModel(meta, c, resp)
	if err != nil {
		return adaptor.DoResponseResult{}, err
	}

	return adaptor.DoResponseResult{
		Usage:      response.ToModelUsage(),
		UpstreamID: response.ID,
		AsyncUsage: responseNeedsAsyncUsage(&response),
	}, nil
}

// GetInputItemsHandler handles GET /v1/responses/{response_id}/input_items
func GetInputItemsHandler(
	_ *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	c.Writer.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	c.Writer.Header().Set("Content-Length", resp.Header.Get("Content-Length"))
	_, _ = io.Copy(c.Writer, resp.Body)

	return adaptor.DoResponseResult{}, nil
}
